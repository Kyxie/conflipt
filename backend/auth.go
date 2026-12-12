package main

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net"
	"net/http"
	"sync"
	"time"
)

const sessionCookie = "conflipt_session"
const sessionDuration = 12 * time.Hour

type adminAuth struct {
	password  [32]byte
	bearer    [32]byte
	bearerSet bool
	mu        sync.Mutex
	sessions  map[string]time.Time
	failed    map[string]loginFailure
}

type loginFailure struct {
	count int
	until time.Time
}

func newAdminAuth(password, token string) *adminAuth {
	return &adminAuth{
		password: sha256.Sum256([]byte(password)), bearer: sha256.Sum256([]byte("Bearer " + token)), bearerSet: token != "",
		sessions: make(map[string]time.Time), failed: make(map[string]loginFailure),
	}
}

func (a *adminAuth) loggedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return time.Now().Before(a.sessions[cookie.Value])
}

func (a *adminAuth) protect(handler http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		requestHash := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if (a.bearerSet && subtle.ConstantTimeCompare(requestHash[:], a.bearer[:]) == 1) || a.loggedIn(r) {
			handler(w, r)
			return
		}
		if a.bearerSet {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		writeError(w, http.StatusUnauthorized, "sign in to continue")
	}
}

func (a *adminAuth) login(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input struct{ Password string }
	if status := decodeJSON(w, r, &input); status != 0 {
		writeError(w, status, "invalid password request")
		return
	}
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip == "" {
		ip = r.RemoteAddr
	}
	value, status := a.authenticate(ip, input.Password)
	switch status {
	case http.StatusTooManyRequests:
		w.Header().Set("Retry-After", "60")
		writeError(w, status, "too many attempts, try again in a minute")
	case http.StatusUnauthorized:
		writeError(w, status, "incorrect password")
	default:
		a.clearSession(r)
		setSessionCookie(w, r, value, int(sessionDuration/time.Second))
		w.WriteHeader(http.StatusNoContent)
	}
}

func (a *adminAuth) authenticate(ip, password string) (string, int) {
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	for client, failure := range a.failed {
		if !now.Before(failure.until) {
			delete(a.failed, client)
		}
	}
	failure := a.failed[ip]
	if failure.count >= 5 || (failure.count == 0 && len(a.failed) >= 1024) {
		return "", http.StatusTooManyRequests
	}
	hash := sha256.Sum256([]byte(password))
	if subtle.ConstantTimeCompare(hash[:], a.password[:]) != 1 {
		if failure.count == 0 {
			failure.until = now.Add(time.Minute)
		}
		failure.count++
		a.failed[ip] = failure
		return "", http.StatusUnauthorized
	}
	delete(a.failed, ip)
	for value, expiration := range a.sessions {
		if !now.Before(expiration) {
			delete(a.sessions, value)
		}
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	value := hex.EncodeToString(secret)
	a.sessions[value] = now.Add(sessionDuration)
	return value, http.StatusNoContent
}

func (a *adminAuth) clearSession(r *http.Request) {
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.sessions, cookie.Value)
	}
}

func (a *adminAuth) logout(w http.ResponseWriter, r *http.Request) {
	a.clearSession(r)
	setSessionCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode,
	})
}
