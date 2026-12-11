package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestLoginHandlerRateLimitCannotBeBypassedWithUntrustedForwardedIP(t *testing.T) {
	const peerIP = "198.51.100.202"
	loginAttempts.Lock()
	delete(loginAttempts.byIP, peerIP)
	loginAttempts.Unlock()
	t.Cleanup(func() { clearLoginFailures(peerIP) })

	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	hash, err := bcrypt.GenerateFromPassword([]byte("valid-admin-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser("admin", string(hash), "admin"); err != nil {
		t.Fatal(err)
	}
	a := &App{store: store, cfg: Config{TrustedProxyCIDRs: ""}, jwtKey: []byte("test-secret")}

	for i := 0; i < 5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
			strings.NewReader(`{"username":"admin","password":"wrong-password"}`))
		req.RemoteAddr = peerIP + ":43210"
		req.Header.Set("X-Forwarded-For", "203.0.113."+string(rune('1'+i)))
		rec := httptest.NewRecorder()
		a.handleLogin(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("failed login %d status=%d, want %d; body=%s", i+1, rec.Code, http.StatusUnauthorized, rec.Body.String())
		}
	}

	loginAttempts.Lock()
	_, recordedByPeer := loginAttempts.byIP[peerIP]
	_, recordedBySpoofedIP := loginAttempts.byIP["203.0.113.1"]
	loginAttempts.Unlock()
	if !recordedByPeer || recordedBySpoofedIP {
		t.Fatal("untrusted X-Forwarded-For must not change the rate-limit identity")
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
		strings.NewReader(`{"username":"admin","password":"valid-admin-password-123"}`))
	req.RemoteAddr = peerIP + ":43210"
	req.Header.Set("X-Forwarded-For", "203.0.113.250")
	rec := httptest.NewRecorder()
	a.handleLogin(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("sixth attempt status=%d, want %d; body=%s", rec.Code, http.StatusTooManyRequests, rec.Body.String())
	}
	if got := rec.Header().Get("Retry-After"); got != "600" {
		t.Fatalf("Retry-After=%q, want 600", got)
	}
}
