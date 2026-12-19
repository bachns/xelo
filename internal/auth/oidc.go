package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

const (
	// CallbackPath is where Keycloak sends the browser back to.
	CallbackPath = "/auth/callback"

	// SSOSessionTTL is short so that access removed in Keycloak ends within a
	// working day; signing in again is one click while the SSO session lives.
	SSOSessionTTL = 8 * time.Hour

	flowCookieName = "xelo_sso_flow"
	flowTTL        = 10 * time.Minute
)

// OIDCConfig configures single sign-on against Keycloak.
type OIDCConfig struct {
	Name         string   // shown on the login page: "Sign in with <Name>"
	Issuer       string   // realm URL, e.g. https://sso.example.com/realms/acme
	ClientID     string   //
	ClientSecret string   // empty for a public client
	PublicURL    string   // address users open XELO at, without a path
	AllowedRoles []string // realm or client roles that may sign in; "*" = any account
}

// Enabled reports whether any SSO setting is present (Name alone does not count).
func (c OIDCConfig) Enabled() bool {
	return c.Issuer != "" || c.ClientID != "" || c.ClientSecret != "" || len(c.AllowedRoles) > 0
}

func (c OIDCConfig) validate() error {
	issuer, err := url.Parse(c.Issuer)
	if err != nil || issuer.Host == "" {
		return errors.New("OIDC_ISSUER must be the realm URL, e.g. https://sso.example.com/realms/acme")
	}
	// The client secret and tokens travel over this connection.
	if issuer.Scheme != "https" && !(issuer.Scheme == "http" && isLoopback(issuer.Hostname())) {
		return errors.New("OIDC_ISSUER must use https")
	}
	if c.ClientID == "" {
		return errors.New("OIDC_CLIENT_ID is required")
	}
	public, err := url.Parse(c.PublicURL)
	if err != nil || public.Host == "" || (public.Scheme != "https" && public.Scheme != "http") ||
		public.Path != "" || public.RawQuery != "" || public.Fragment != "" {
		return errors.New("PUBLIC_URL must be the address users open XELO at, e.g. https://logs.example.com")
	}
	// Refuse to expose the logs to a whole realm by omission.
	if len(c.AllowedRoles) == 0 {
		return errors.New(`OIDC_ALLOWED_ROLES is required (use "*" to let every account of the realm in)`)
	}
	return nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// OIDC signs users in with the authorization code flow and PKCE.
type OIDC struct {
	cfg      OIDCConfig
	sessions *Manager
	client   *http.Client

	mu       sync.Mutex
	endpoint *oidcEndpoint // nil until discovery has succeeded
}

// oidcEndpoint is what discovery tells us about the realm.
type oidcEndpoint struct {
	oauth       oauth2.Config
	idToken     *oidc.IDTokenVerifier
	accessToken *oidc.IDTokenVerifier
	endSession  string
}

// NewOIDC validates cfg. It does not contact the SSO server.
func NewOIDC(cfg OIDCConfig, sessions *Manager) (*OIDC, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &OIDC{cfg: cfg, sessions: sessions, client: &http.Client{Timeout: 10 * time.Second}}, nil
}

// Check reports whether the realm can be discovered.
func (o *OIDC) Check(ctx context.Context) error {
	_, err := o.discover(ctx)
	return err
}

// discover loads the realm metadata once; a failure is retried on the next call,
// so XELO can start while the SSO server is down.
func (o *OIDC) discover(ctx context.Context) (*oidcEndpoint, error) {
	if ep := o.discovered(); ep != nil {
		return ep, nil
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, o.client), o.cfg.Issuer)
	if err != nil {
		return nil, err
	}
	var meta struct {
		EndSession string `json:"end_session_endpoint"`
	}
	if err := provider.Claims(&meta); err != nil {
		return nil, err
	}
	endpoint := provider.Endpoint()
	endpoint.AuthStyle = oauth2.AuthStyleInParams // works with and without a secret
	ep := &oidcEndpoint{
		oauth: oauth2.Config{
			ClientID:     o.cfg.ClientID,
			ClientSecret: o.cfg.ClientSecret,
			Endpoint:     endpoint,
			RedirectURL:  o.cfg.PublicURL + CallbackPath,
			Scopes:       []string{oidc.ScopeOpenID, "profile", "email"},
		},
		idToken: provider.Verifier(&oidc.Config{ClientID: o.cfg.ClientID}),
		// Keycloak access tokens name the client in "azp", not in "aud".
		accessToken: provider.Verifier(&oidc.Config{SkipClientIDCheck: true}),
		endSession:  meta.EndSession,
	}
	o.mu.Lock()
	o.endpoint = ep
	o.mu.Unlock()
	return ep, nil
}

func (o *OIDC) discovered() *oidcEndpoint {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.endpoint
}

// HandleLogin sends the browser to the SSO server. With ?switch=1 the server asks
// for credentials even if it already has a session.
func (o *OIDC) HandleLogin(w http.ResponseWriter, r *http.Request) {
	ep, err := o.discover(r.Context())
	if err != nil {
		log.Printf("sso: discovery failed: %v", err)
		o.fail(w, r, "unavailable")
		return
	}
	state, nonce, verifier := randomHex(16), randomHex(16), oauth2.GenerateVerifier()
	o.setFlowCookie(w, state+"."+nonce+"."+verifier, int(flowTTL.Seconds()))

	opts := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if r.URL.Query().Get("switch") == "1" {
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "login"))
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, ep.oauth.AuthCodeURL(state, opts...), http.StatusFound)
}

// HandleCallback finishes the sign-in and starts a XELO session.
func (o *OIDC) HandleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	query := r.URL.Query()

	var flow []string
	if c, err := r.Cookie(flowCookieName); err == nil {
		flow = strings.Split(c.Value, ".")
	}
	// The state ties this callback to a sign-in started by this same browser.
	if len(flow) != 3 || subtle.ConstantTimeCompare([]byte(flow[0]), []byte(query.Get("state"))) != 1 {
		o.fail(w, r, "expired")
		return
	}
	o.setFlowCookie(w, "", -1) // single use

	if code := query.Get("error"); code != "" {
		log.Printf("sso: server returned error %q", code)
		if code == "access_denied" {
			o.fail(w, r, "cancelled")
		} else {
			o.fail(w, r, "failed")
		}
		return
	}

	ep, err := o.discover(r.Context())
	if err != nil {
		log.Printf("sso: discovery failed: %v", err)
		o.fail(w, r, "unavailable")
		return
	}
	id, err := o.redeem(oidc.ClientContext(r.Context(), o.client), ep, query.Get("code"), flow[1], flow[2])
	if err != nil {
		log.Printf("sso: sign-in failed: %v", err)
		o.fail(w, r, "failed")
		return
	}
	if !o.allowed(id.roles) {
		log.Printf("sso: user %q has none of the allowed roles", id.user)
		o.fail(w, r, "denied")
		return
	}

	// Replace any session this browser already had.
	if old := o.sessions.Session(r); old != nil {
		old.cancel()
	}
	o.sessions.startSession(w, &Session{User: id.user, IDToken: id.idToken}, SSOSessionTTL, o.secure())
	log.Printf("sso: user %q signed in", id.user)
	http.Redirect(w, r, "/", http.StatusFound)
}

type identity struct {
	user    string
	roles   []string
	idToken string
}

// redeem exchanges the code and verifies both tokens.
func (o *OIDC) redeem(ctx context.Context, ep *oidcEndpoint, code, nonce, verifier string) (*identity, error) {
	token, err := ep.oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, fmt.Errorf("code exchange: %w", err)
	}
	rawID, _ := token.Extra("id_token").(string)
	idToken, err := ep.idToken.Verify(ctx, rawID)
	if err != nil {
		return nil, fmt.Errorf("ID token: %w", err)
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return nil, errors.New("ID token: nonce mismatch")
	}
	var profile struct {
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
	}
	if err := idToken.Claims(&profile); err != nil {
		return nil, fmt.Errorf("ID token: %w", err)
	}

	// Keycloak puts roles in the access token, not in the ID token, by default.
	access, err := ep.accessToken.Verify(ctx, token.AccessToken)
	if err != nil {
		return nil, fmt.Errorf("access token: %w", err)
	}
	type roleSet struct {
		Roles []string `json:"roles"`
	}
	var grants struct {
		AuthorizedParty string             `json:"azp"`
		Realm           roleSet            `json:"realm_access"`
		Clients         map[string]roleSet `json:"resource_access"`
	}
	if err := access.Claims(&grants); err != nil {
		return nil, fmt.Errorf("access token: %w", err)
	}
	if access.Subject != idToken.Subject || grants.AuthorizedParty != o.cfg.ClientID {
		return nil, errors.New("access token: issued for another user or client")
	}

	id := &identity{idToken: rawID, user: profile.Username}
	if id.user == "" {
		id.user = profile.Email
	}
	if id.user == "" {
		id.user = idToken.Subject
	}
	id.roles = append(id.roles, grants.Realm.Roles...)
	id.roles = append(id.roles, grants.Clients[o.cfg.ClientID].Roles...)
	return id, nil
}

func (o *OIDC) allowed(roles []string) bool {
	for _, want := range o.cfg.AllowedRoles {
		if want == "*" || slices.Contains(roles, want) {
			return true
		}
	}
	return false
}

// LogoutURL is where to send the browser to end the SSO session as well; it is
// empty if the server does not offer one.
func (o *OIDC) LogoutURL(idToken string) string {
	ep := o.discovered()
	if ep == nil || ep.endSession == "" {
		return ""
	}
	return ep.endSession + "?" + url.Values{
		"id_token_hint":            {idToken},
		"post_logout_redirect_uri": {o.cfg.PublicURL + "/login"},
	}.Encode()
}

// fail returns to the login page, which turns the code into a message.
func (o *OIDC) fail(w http.ResponseWriter, r *http.Request, code string) {
	http.Redirect(w, r, "/login?error="+code, http.StatusFound)
}

func (o *OIDC) secure() bool { return strings.HasPrefix(o.cfg.PublicURL, "https://") }

func (o *OIDC) setFlowCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     flowCookieName,
		Value:    value,
		Path:     CallbackPath,
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode, // the callback is a cross-site navigation
		Secure:   o.secure(),
	})
}
