package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

// fakeIdP is a minimal SSO server. Tests change the claims it signs.
type fakeIdP struct {
	*httptest.Server
	key       *rsa.PrivateKey
	challenge string // PKCE challenge of the sign-in in progress
	id        map[string]any
	access    map[string]any
}

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	idp := &fakeIdP{key: key}
	base := &oidctest.Server{PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k", Algorithm: "RS256"}}}
	mux := http.NewServeMux()
	mux.Handle("/", base)
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		sum := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if r.FormValue("code") != "good-code" || r.FormValue("client_secret") != "s3cret" ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != idp.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token_type": "Bearer", "access_token": idp.sign(idp.access), "id_token": idp.sign(idp.id),
		})
	})
	idp.Server = httptest.NewServer(mux)
	t.Cleanup(idp.Close)
	base.SetIssuer(idp.URL)

	exp := time.Now().Add(time.Minute).Unix()
	idp.id = map[string]any{"iss": idp.URL, "aud": "xelo", "sub": "u1", "exp": exp, "preferred_username": "alice"}
	idp.access = map[string]any{"iss": idp.URL, "aud": "account", "azp": "xelo", "sub": "u1", "exp": exp,
		"realm_access": map[string]any{"roles": []string{"viewer"}}}
	return idp
}

func (p *fakeIdP) sign(claims map[string]any) string {
	raw, _ := json.Marshal(claims)
	return oidctest.SignIDToken(p.key, "k", "RS256", string(raw))
}

func (p *fakeIdP) config() OIDCConfig {
	return OIDCConfig{Issuer: p.URL, ClientID: "xelo", ClientSecret: "s3cret",
		PublicURL: "https://logs.example.com", AllowedRoles: []string{"viewer"}}
}

// signIn runs the flow; tamper may change the callback request before it is sent.
func signIn(t *testing.T, idp *fakeIdP, o *OIDC, tamper func(q url.Values, r *http.Request)) *http.Response {
	t.Helper()
	rec := httptest.NewRecorder()
	o.HandleLogin(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	loc, err := url.Parse(rec.Header().Get("Location"))
	if err != nil || !strings.HasPrefix(loc.String(), idp.URL+"/auth?") {
		t.Fatalf("login redirected to %q", loc)
	}
	q := loc.Query()
	if q.Get("redirect_uri") != "https://logs.example.com/auth/callback" || q.Get("code_challenge_method") != "S256" {
		t.Fatalf("unexpected authorization request: %v", q)
	}
	idp.challenge = q.Get("code_challenge")
	if _, fixed := idp.id["nonce"]; !fixed {
		idp.id["nonce"] = q.Get("nonce")
	}

	req := httptest.NewRequest(http.MethodGet, CallbackPath, nil)
	for _, c := range rec.Result().Cookies() {
		if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode {
			t.Fatalf("unsafe flow cookie: %+v", c)
		}
		req.AddCookie(c)
	}
	cb := url.Values{"code": {"good-code"}, "state": {q.Get("state")}}
	if tamper != nil {
		tamper(cb, req)
	}
	req.URL.RawQuery = cb.Encode()
	out := httptest.NewRecorder()
	o.HandleCallback(out, req)
	return out.Result()
}

func sessionOf(m *Manager, resp *http.Response) (*Session, *http.Request) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, c := range resp.Cookies() {
		if c.Name == CookieName {
			req.AddCookie(c)
		}
	}
	return m.Session(req), req
}

func TestOIDCSignIn(t *testing.T) {
	clientRole := map[string]any{"xelo": map[string]any{"roles": []string{"viewer"}}}
	otherClientRole := map[string]any{"other": map[string]any{"roles": []string{"viewer"}}}
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)

	for _, tc := range []struct {
		name   string
		setup  func(*fakeIdP, *OIDCConfig)
		tamper func(url.Values, *http.Request)
		want   string // redirect target
	}{
		{name: "realm role", want: "/"},
		{name: "client role", want: "/", setup: func(p *fakeIdP, _ *OIDCConfig) {
			delete(p.access, "realm_access")
			p.access["resource_access"] = clientRole
		}},
		{name: "any account", want: "/", setup: func(p *fakeIdP, c *OIDCConfig) {
			delete(p.access, "realm_access")
			c.AllowedRoles = []string{"*"}
		}},
		{name: "no role", want: "/login?error=denied", setup: func(p *fakeIdP, _ *OIDCConfig) { delete(p.access, "realm_access") }},
		{name: "role of another client", want: "/login?error=denied", setup: func(p *fakeIdP, _ *OIDCConfig) {
			delete(p.access, "realm_access")
			p.access["resource_access"] = otherClientRole
		}},
		{name: "wrong state", want: "/login?error=expired", tamper: func(q url.Values, _ *http.Request) { q.Set("state", "x") }},
		{name: "another browser", want: "/login?error=expired", tamper: func(_ url.Values, r *http.Request) { r.Header.Del("Cookie") }},
		{name: "empty state and cookie", want: "/login?error=expired", tamper: func(q url.Values, r *http.Request) {
			q.Del("state")
			r.Header.Set("Cookie", flowCookieName+"=")
		}},
		{name: "user cancelled", want: "/login?error=cancelled", tamper: func(q url.Values, _ *http.Request) { q.Set("error", "access_denied") }},
		{name: "bad code", want: "/login?error=failed", tamper: func(q url.Values, _ *http.Request) { q.Set("code", "bad") }},
		{name: "replayed ID token", want: "/login?error=failed", setup: func(p *fakeIdP, _ *OIDCConfig) { p.id["nonce"] = "old" }},
		{name: "ID token for another client", want: "/login?error=failed", setup: func(p *fakeIdP, _ *OIDCConfig) { p.id["aud"] = "other" }},
		{name: "expired ID token", want: "/login?error=failed", setup: func(p *fakeIdP, _ *OIDCConfig) { p.id["exp"] = 1 }},
		{name: "access token for another client", want: "/login?error=failed", setup: func(p *fakeIdP, _ *OIDCConfig) { p.access["azp"] = "other" }},
		{name: "access token of another user", want: "/login?error=failed", setup: func(p *fakeIdP, _ *OIDCConfig) { p.access["sub"] = "u2" }},
		{name: "forged signature", want: "/login?error=failed", setup: func(p *fakeIdP, _ *OIDCConfig) { p.key = otherKey }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			idp := newFakeIdP(t)
			cfg := idp.config()
			if tc.setup != nil {
				tc.setup(idp, &cfg)
			}
			m := NewManager("")
			o, err := NewOIDC(cfg, m)
			if err != nil {
				t.Fatal(err)
			}
			resp := signIn(t, idp, o, tc.tamper)
			if got := resp.Header.Get("Location"); got != tc.want {
				t.Fatalf("redirected to %q, want %q", got, tc.want)
			}
			sess, _ := sessionOf(m, resp)
			if ok := tc.want == "/"; (sess != nil) != ok {
				t.Fatalf("session = %v, want signed in = %v", sess, ok)
			}
			if sess != nil && (sess.User != "alice" || sess.IDToken == "") {
				t.Fatalf("unexpected session: %+v", sess)
			}
		})
	}
}

func TestOIDCServerDownThenUp(t *testing.T) {
	idp := newFakeIdP(t)
	cfg := idp.config()
	handler := idp.Config.Handler
	idp.Config.Handler = http.NotFoundHandler()

	o, err := NewOIDC(cfg, NewManager(""))
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	o.HandleLogin(rec, httptest.NewRequest(http.MethodGet, "/auth/login", nil))
	if got := rec.Header().Get("Location"); got != "/login?error=unavailable" {
		t.Fatalf("redirected to %q while the server is down", got)
	}
	idp.Config.Handler = handler
	if got := signIn(t, idp, o, nil).Header.Get("Location"); got != "/" {
		t.Fatalf("redirected to %q once the server is back", got)
	}
}

func TestOIDCConfigValidation(t *testing.T) {
	good := OIDCConfig{Issuer: "https://sso.example.com/realms/acme", ClientID: "xelo",
		PublicURL: "https://logs.example.com", AllowedRoles: []string{"viewer"}}
	if err := good.validate(); err != nil {
		t.Fatal(err)
	}
	if (OIDCConfig{PublicURL: "https://logs.example.com"}).Enabled() {
		t.Fatal("PUBLIC_URL alone must not enable SSO")
	}
	for name, change := range map[string]func(*OIDCConfig){
		"OIDC_ISSUER must be": func(c *OIDCConfig) { c.Issuer = "" },
		"must use https":      func(c *OIDCConfig) { c.Issuer = "http://sso.example.com/realms/acme" },
		"OIDC_CLIENT_ID":      func(c *OIDCConfig) { c.ClientID = "" },
		"PUBLIC_URL":          func(c *OIDCConfig) { c.PublicURL = "https://logs.example.com/app" },
		"OIDC_ALLOWED_ROLES":  func(c *OIDCConfig) { c.AllowedRoles = nil },
	} {
		c := good
		change(&c)
		if err := c.validate(); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("want an error about %q, got %v", name, err)
		}
	}
}

func TestEndSessionRevokesCookieAndStream(t *testing.T) {
	m := NewManager("pw")
	rec := httptest.NewRecorder()
	m.SetSessionCookie(rec, httptest.NewRequest(http.MethodPost, "/api/login", nil))
	sess, req := sessionOf(m, rec.Result())
	if sess == nil {
		t.Fatal("expected a session")
	}
	ctx, cancel := sess.Bind(context.Background())
	defer cancel()

	if got := m.EndSession(httptest.NewRecorder(), req); got != sess {
		t.Fatalf("EndSession returned %v", got)
	}
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("bound context outlived the session")
	}
	if m.IsAuthenticated(req) {
		t.Fatal("a copied cookie must not work after sign-out")
	}
}

func TestEmptyPasswordDisablesPasswordSignIn(t *testing.T) {
	m := NewManager("")
	if m.VerifyPassword("") || m.VerifyPassword("x") {
		t.Fatal("no password may be accepted when none is configured")
	}
}
