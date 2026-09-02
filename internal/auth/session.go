package auth

import (
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/local/ufi-tools-u60pro/internal/util"
)

const (
	sessionCookieName = "ufi_session"
	defaultSessionTTL = 24 * time.Hour
)

// Sessions stores the server-side sessions issued after a successful ZTE login.
// They are used as the API credential when the optional UFI login token is off.
type Sessions struct {
	mu      sync.Mutex
	ttl     time.Duration
	expires map[string]time.Time
}

func NewSessions() *Sessions {
	return &Sessions{
		ttl:     defaultSessionTTL,
		expires: make(map[string]time.Time),
	}
}

// Issue creates a new session and exposes it both as an HttpOnly cookie and via
// the legacy kano-cookie response header used by the existing frontend.
func (s *Sessions) Issue(w http.ResponseWriter) string {
	if s == nil {
		return ""
	}
	token := util.RandomHex(32)
	now := time.Now()

	s.mu.Lock()
	s.purgeExpiredLocked(now)
	s.expires[token] = now.Add(s.ttl)
	s.mu.Unlock()

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   int(s.ttl.Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	w.Header().Set("kano-cookie", "session_id="+token+"; Path=/")
	return token
}

func (s *Sessions) ValidRequest(r *http.Request) bool {
	if s == nil || r == nil {
		return false
	}
	return s.valid(tokenFromRequest(r))
}

func (s *Sessions) RevokeRequest(w http.ResponseWriter, r *http.Request) {
	if s != nil && r != nil {
		token := tokenFromRequest(r)
		if token != "" {
			s.mu.Lock()
			delete(s.expires, token)
			s.mu.Unlock()
		}
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
}

func (s *Sessions) valid(token string) bool {
	if token == "" {
		return false
	}
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	expiresAt, ok := s.expires[token]
	if !ok || !expiresAt.After(now) {
		delete(s.expires, token)
		return false
	}
	return true
}

func (s *Sessions) purgeExpiredLocked(now time.Time) {
	for token, expiresAt := range s.expires {
		if !expiresAt.After(now) {
			delete(s.expires, token)
		}
	}
}

func tokenFromRequest(r *http.Request) string {
	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if token := strings.TrimSpace(cookie.Value); token != "" {
			return token
		}
	}
	for _, part := range strings.Split(r.Header.Get("kano-cookie"), ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.EqualFold(key, "session_id") {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
