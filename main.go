package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"xelo/internal/auth"
	"xelo/internal/config"
	"xelo/internal/stream"
	"xelo/web"
)

func main() {
	cfg := config.Load()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	authMgr := auth.NewManager(cfg.AuthPassword)
	switch {
	case cfg.AuthPasswordGenerated:
		log.Printf("AUTH_PASSWORD not set; generated random password: %s", cfg.AuthPassword)
	case cfg.AuthPassword != "":
		log.Println("password sign-in enabled (using AUTH_PASSWORD)")
	}

	var sso *auth.OIDC // nil when SSO is not configured
	ssoName := ""
	if cfg.OIDC.Enabled() {
		var err error
		if sso, err = auth.NewOIDC(cfg.OIDC, authMgr); err != nil {
			log.Fatalf("invalid SSO configuration: %v", err)
		}
		ssoName = cfg.OIDC.Name
		log.Printf("SSO sign-in enabled (issuer=%s, client=%s, roles=%s)",
			cfg.OIDC.Issuer, cfg.OIDC.ClientID, strings.Join(cfg.OIDC.AllowedRoles, ","))
		// Only a warning: the SSO server is contacted again at each sign-in.
		go func() {
			if err := sso.Check(ctx); err != nil {
				log.Printf("SSO server is not reachable yet: %v", err)
			}
		}()
	}
	loginPage := web.LoginPage(cfg.AuthPassword != "", ssoName)

	hub := stream.NewHub(ctx, cfg.Brokers, cfg.DemoMode)
	hub.DemoRate = cfg.DemoRate

	mux := http.NewServeMux()
	assetServer := http.FileServer(http.FS(web.AssetsFS))
	mux.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=86400")
		assetServer.ServeHTTP(w, r)
	})
	// Browsers request /favicon.ico on their own (even on the login page), so it
	// is served from the embedded brand assets and needs no session.
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		data, err := web.AssetsFS.ReadFile("assets/brand/favicon.ico")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/x-icon")
		w.Header().Set("Cache-Control", "public, max-age=86400")
		_, _ = w.Write(data)
	})
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})

	mux.HandleFunc("GET /login", func(w http.ResponseWriter, r *http.Request) {
		if authMgr.IsAuthenticated(r) {
			http.Redirect(w, r, "/", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(loginPage)
	})

	mux.HandleFunc("POST /api/login", func(w http.ResponseWriter, r *http.Request) {
		var password string
		ct := r.Header.Get("Content-Type")
		if strings.HasPrefix(ct, "application/json") {
			var body struct {
				Password string `json:"password"`
			}
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"invalid request"}`))
				return
			}
			password = body.Password
		} else {
			password = r.FormValue("password")
		}

		if !authMgr.VerifyPassword(password) {
			time.Sleep(250 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"Invalid password"}`))
			return
		}

		authMgr.SetSessionCookie(w, r)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	mux.HandleFunc("POST /api/logout", func(w http.ResponseWriter, r *http.Request) {
		sess := authMgr.EndSession(w, r)
		resp := map[string]any{"ok": true}
		if sso != nil && sess != nil && sess.IDToken != "" {
			if u := sso.LogoutURL(sess.IDToken); u != "" {
				resp["redirect"] = u
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})

	if sso != nil {
		mux.HandleFunc("GET /auth/login", sso.HandleLogin)
		mux.HandleFunc("GET "+auth.CallbackPath, sso.HandleCallback)
	}

	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		if !authMgr.IsAuthenticated(r) {
			http.Redirect(w, r, "/login", http.StatusFound)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(web.IndexHTML)
	})

	mux.HandleFunc("GET /api/topics", func(w http.ResponseWriter, r *http.Request) {
		if !authMgr.IsAuthenticated(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		topics := resolveTopics(r.Context(), cfg, hub)
		defaultTopic := cfg.DefaultTopic
		if len(topics) > 0 && !containsString(topics, defaultTopic) {
			defaultTopic = topics[0]
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"topics":        topics,
			"default_topic": defaultTopic,
			"default_rate":  cfg.DefaultRate,
			"demo_mode":     cfg.DemoMode,
		})
	})

	mux.HandleFunc("GET /api/stream", func(w http.ResponseWriter, r *http.Request) {
		sess := authMgr.Session(r)
		if sess == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized"}`))
			return
		}
		// End the stream with the session, not only with the connection.
		streamCtx, cancel := sess.Bind(r.Context())
		defer cancel()
		handleStream(w, r.WithContext(streamCtx), cfg, hub)
	})

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("xelo listening on %s (default_topic=%s, demo=%v)", cfg.ListenAddr, cfg.DefaultTopic, cfg.DemoMode)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	<-ctx.Done()
	log.Println("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func handleStream(w http.ResponseWriter, r *http.Request, cfg config.Config, hub *stream.Hub) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	requested := parseRequestedTopics(r.URL.Query().Get("topics"), cfg)
	if len(requested) == 0 {
		http.Error(w, "no allowed topics requested", http.StatusBadRequest)
		return
	}

	rate := cfg.DefaultRate
	if rateStr := strings.TrimSpace(r.URL.Query().Get("rate")); rateStr != "" {
		if parsed, err := strconv.Atoi(rateStr); err == nil && parsed >= 0 {
			rate = parsed
		}
	}
	filter := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("q")))

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	// Send initial banner event.
	writeSSE(w, "info", fmt.Sprintf(`{"topics":%s,"rate":%d}`, mustJSON(requested), rate))
	flusher.Flush()

	sub := hub.Subscribe(requested)
	defer sub.Close()

	// Smooth 100ms token bucket so high-volume streams scroll evenly.
	const ticksPerSec = 10
	tick := time.NewTicker(time.Second / ticksPerSec)
	defer tick.Stop()

	statsTick := time.NewTicker(1 * time.Second)
	defer statsTick.Stop()

	budget := calcTickBudget(rate, ticksPerSec)
	var rawPerSec, shownPerSec int

	// emit applies the filter and rate limit to ev and, if it passes, writes its
	// (shared, pre-encoded) frame. It reports whether anything was written.
	emit := func(ev stream.Event) bool {
		rawPerSec++
		if filter != "" && !strings.Contains(ev.Plain(), filter) {
			return false
		}
		if rate > 0 {
			if budget <= 0 {
				return false
			}
			budget--
		}
		shownPerSec++
		_, _ = w.Write(ev.Frame())
		return true
	}

	for {
		select {
		case <-r.Context().Done():
			return

		case <-tick.C:
			budget = calcTickBudget(rate, ticksPerSec)

		case <-statsTick.C:
			writeSSE(w, "stats", fmt.Sprintf(`{"raw_rate":%d,"shown_rate":%d}`, rawPerSec, shownPerSec))
			flusher.Flush()
			rawPerSec = 0
			shownPerSec = 0

		case ev := <-sub.Ch:
			wrote := emit(ev)
			// Drain whatever is already queued so a burst costs one Flush (one
			// syscall + one chunk) instead of one per line. Bounded so the stats
			// and rate ticks are never starved.
		drain:
			for i := 0; i < maxBatch; i++ {
				select {
				case next := <-sub.Ch:
					wrote = emit(next) || wrote
				default:
					break drain
				}
			}
			if wrote {
				flusher.Flush()
			}
		}
	}
}

// maxBatch bounds how many queued events are written before the next Flush.
const maxBatch = 256

func calcTickBudget(ratePerSec, ticksPerSec int) int {
	if ratePerSec <= 0 {
		return 1 << 30
	}
	b := ratePerSec / ticksPerSec
	if b < 1 {
		b = 1
	}
	return b
}

func parseRequestedTopics(raw string, cfg config.Config) []string {
	if strings.TrimSpace(raw) == "" {
		return []string{cfg.DefaultTopic}
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || !cfg.IsTopicAllowed(p) {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	return out
}

func resolveTopics(ctx context.Context, cfg config.Config, hub *stream.Hub) []string {
	if cfg.HasWildcardTopics() && !cfg.DemoMode {
		discovered, err := hub.ListTopics(ctx)
		if err != nil {
			log.Printf("failed to list Redpanda topics: %v", err)
		} else {
			out := make([]string, 0, len(discovered))
			for _, t := range discovered {
				if cfg.IsTopicAllowed(t) {
					out = append(out, t)
				}
			}
			if len(out) > 0 {
				return out
			}
		}
		if cfg.DefaultTopic != "" && cfg.IsTopicAllowed(cfg.DefaultTopic) {
			return []string{cfg.DefaultTopic}
		}
		return []string{}
	}

	if cfg.HasWildcardTopics() && cfg.DemoMode {
		if cfg.DefaultTopic != "" {
			return []string{cfg.DefaultTopic}
		}
		return []string{}
	}

	out := make([]string, 0, len(cfg.AllowedTopics))
	for _, t := range cfg.AllowedTopics {
		if cfg.IsTopicAllowed(t) {
			out = append(out, t)
		}
	}
	return out
}

func containsString(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func writeSSE(w http.ResponseWriter, event, data string) {
	_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, data)
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
