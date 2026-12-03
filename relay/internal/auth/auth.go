package auth

import (
	"crypto/subtle"
	"net/http"
	"strings"
)

const SessionCookieName = "agy_nexus_session"

type Guard struct {
	TunnelSecret string
	ClientToken  string
}

func constantEquals(a, b string) bool {
	if len(a) == 0 || len(b) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (g *Guard) CheckTunnel(r *http.Request) bool {
	if tok := extractBearer(r.Header.Get("Authorization")); constantEquals(tok, g.TunnelSecret) {
		return true
	}
	if tok := strings.TrimSpace(r.Header.Get("X-Tunnel-Secret")); constantEquals(tok, g.TunnelSecret) {
		return true
	}
	return false
}

func (g *Guard) CheckClient(r *http.Request) bool {
	if tok := extractBearer(r.Header.Get("Authorization")); constantEquals(tok, g.ClientToken) {
		return true
	}
	if tok := strings.TrimSpace(r.Header.Get("X-Nexus-Token")); constantEquals(tok, g.ClientToken) {
		return true
	}
	if c, err := r.Cookie(SessionCookieName); err == nil && constantEquals(c.Value, g.ClientToken) {
		return true
	}
	if tok := strings.TrimSpace(r.URL.Query().Get("_nexus_token")); constantEquals(tok, g.ClientToken) {
		return true
	}
	return false
}

func (g *Guard) CheckClientTokenValue(tok string) bool {
	return constantEquals(strings.TrimSpace(tok), g.ClientToken)
}

func (g *Guard) SetSessionCookie(w http.ResponseWriter, r *http.Request) {
	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    g.ClientToken,
		Path:     "/",
		MaxAge:   30 * 24 * 3600,
		HttpOnly: true,
		Secure:   isHTTPS,
		SameSite: http.SameSiteLaxMode,
	})
}

func extractBearer(h string) string {
	h = strings.TrimSpace(h)
	if len(h) > 7 && strings.EqualFold(h[:7], "Bearer ") {
		return strings.TrimSpace(h[7:])
	}
	return ""
}
