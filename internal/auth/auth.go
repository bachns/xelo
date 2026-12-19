package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	CookieName = "xelo_session"
	SessionTTL = 7 * 24 * time.Hour

	// Unambiguous alphanumeric alphabet (excludes 0/O, 1/l/I).
	passwordAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghjkmnpqrstuvwxyz23456789"
)

// GeneratePassword returns a cryptographically random password of length n.
func GeneratePassword(n int) string {
	if n <= 0 {
		n = 8
	}
	max := big.NewInt(int64(len(passwordAlphabet)))
	out := make([]byte, n)
	for i := range out {
		v, err := rand.Int(rand.Reader, max)
		if err != nil {
			panic("crypto/rand failed: " + err.Error())
		}
		out[i] = passwordAlphabet[v.Int64()]
	}
	return string(out)
}

// Session is a signed-in browser. Its context ends when the session expires or
// is signed out, so long-lived responses can stop with it.
type Session struct {
	User    string // empty for password sign-ins
	IDToken string // set for SSO sign-ins; needed to sign out of the SSO server

	ctx    context.Context
	cancel context.CancelFunc
}

// Bind returns a copy of parent that is also cancelled when the session ends.
func (s *Session) Bind(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	stop := context.AfterFunc(s.ctx, cancel)
	return ctx, func() { stop(); cancel() }
}

// Manager validates passwords and issues/verifies signed session cookies.
// Sessions live in memory: a restart signs everyone out.
type Manager struct {
	password []byte // empty: password sign-in is off
	secret   []byte
	now      func() time.Time

	mu       sync.Mutex
	sessions map[string]*Session // by the cookie's nonce
}

// NewManager creates an auth manager for the given password.
func NewManager(password string) *Manager {
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return &Manager{
		password: []byte(password),
		secret:   secret,
		now:      time.Now,
		sessions: make(map[string]*Session),
	}
}

// VerifyPassword compares the candidate password in constant time.
func (m *Manager) VerifyPassword(candidate string) bool {
	if len(candidate) == 0 || len(m.password) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), m.password) == 1
}

// SetSessionCookie starts a password session.
func (m *Manager) SetSessionCookie(w http.ResponseWriter, r *http.Request) {
	m.startSession(w, &Session{}, SessionTTL, isHTTPS(r))
}

// startSession registers s and writes its signed HttpOnly cookie to w.
func (m *Manager) startSession(w http.ResponseWriter, s *Session, ttl time.Duration, secure bool) {
	nonce := randomHex(16)
	s.ctx, s.cancel = context.WithTimeout(context.Background(), ttl)

	m.mu.Lock()
	m.sessions[nonce] = s
	m.mu.Unlock()
	context.AfterFunc(s.ctx, func() {
		m.mu.Lock()
		delete(m.sessions, nonce)
		m.mu.Unlock()
	})

	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    m.signToken(m.now().Add(ttl).Unix(), nonce),
		Path:     "/",
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
	})
}

// EndSession signs the browser out: it revokes the session, expires the cookie,
// and returns the session that ended (nil if there was none).
func (m *Manager) EndSession(w http.ResponseWriter, r *http.Request) *Session {
	s := m.Session(r)
	if s != nil {
		s.cancel()
	}
	http.SetCookie(w, &http.Cookie{
		Name:     CookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	return s
}

// Session returns the request's live session, or nil.
func (m *Manager) Session(r *http.Request) *Session {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return nil
	}
	nonce, ok := m.verifyToken(c.Value)
	if !ok {
		return nil
	}
	m.mu.Lock()
	s := m.sessions[nonce]
	m.mu.Unlock()
	if s == nil || s.ctx.Err() != nil {
		return nil
	}
	return s
}

// IsAuthenticated checks whether the request belongs to a live session.
func (m *Manager) IsAuthenticated(r *http.Request) bool {
	return m.Session(r) != nil
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic("crypto/rand failed: " + err.Error())
	}
	return hex.EncodeToString(b)
}

func (m *Manager) signToken(exp int64, nonce string) string {
	payload := strconv.FormatInt(exp, 10) + "." + nonce
	sig := m.mac(payload)
	return payload + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// verifyToken returns the token's nonce if it is correctly signed and unexpired.
func (m *Manager) verifyToken(token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || m.now().Unix() > exp {
		return "", false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", false
	}
	expected := m.mac(parts[0] + "." + parts[1])
	return parts[1], hmac.Equal(sig, expected)
}

func (m *Manager) mac(payload string) []byte {
	h := hmac.New(sha256.New, m.secret)
	_, _ = h.Write([]byte(payload))
	return h.Sum(nil)
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https")
}
