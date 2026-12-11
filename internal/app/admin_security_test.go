package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
)

func TestPasswordChangeInvalidatesExistingJWT(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/admin.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	hash, err := bcrypt.GenerateFromPassword([]byte("old-password-123"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser("admin", string(hash), "admin"); err != nil {
		t.Fatal(err)
	}
	user, err := store.UserByUsername("admin")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: store, jwtKey: []byte("test-secret")}
	token, err := a.signToken(user)
	if err != nil {
		t.Fatal(err)
	}

	newHash, err := bcrypt.GenerateFromPassword([]byte("new-password-456"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdatePassword(user.ID, string(newHash)); err != nil {
		t.Fatal(err)
	}

	called := false
	handler := a.auth(func(http.ResponseWriter, *http.Request) { called = true })
	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler(rec, req)

	if rec.Code != http.StatusUnauthorized || called {
		t.Fatalf("old token must be rejected after password change: status=%d called=%v body=%s", rec.Code, called, rec.Body.String())
	}
}

func TestAuthRejectsNonAdminRole(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/admin.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	hash, err := bcrypt.GenerateFromPassword([]byte("operator-password"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser("operator", string(hash), "operator"); err != nil {
		t.Fatal(err)
	}
	user, err := store.UserByUsername("operator")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: store, jwtKey: []byte("test-secret")}
	token, err := a.signToken(user)
	if err != nil {
		t.Fatal(err)
	}

	called := false
	handler := a.auth(func(http.ResponseWriter, *http.Request) { called = true })
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusForbidden || called {
		t.Fatalf("non-admin must be denied: status=%d called=%v", rec.Code, called)
	}
}

func TestLoginRateLimitBlocksSixthAttempt(t *testing.T) {
	ip := "198.51.100.77"
	loginAttempts.Lock()
	delete(loginAttempts.byIP, ip)
	loginAttempts.Unlock()
	now := time.Now()
	for i := 0; i < 5; i++ {
		recordLoginFailure(ip, now)
	}
	if loginAllowed(ip, now) {
		t.Fatal("login should be blocked after five failed attempts")
	}
	if loginAllowed(ip, now.Add(9*time.Minute)) {
		t.Fatal("login should remain blocked during the cooldown")
	}
	if !loginAllowed(ip, now.Add(11*time.Minute)) {
		t.Fatal("login should be allowed after the cooldown and failure window")
	}
	clearLoginFailures(ip)
}

func TestDecodeRejectsUnknownTrailingAndOversizedJSON(t *testing.T) {
	for name, body := range map[string]string{
		"unknown field":  `{"name":"x","unexpected":true}`,
		"trailing value": `{"name":"x"} {"name":"y"}`,
		"oversized":      `{"value":"` + strings.Repeat("x", maxJSONRequestBody) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
			var target struct {
				Name string `json:"name"`
			}
			if err := decode(req, &target); err == nil {
				t.Fatal("decode unexpectedly accepted invalid request body")
			}
		})
	}
}

func TestLoginIPIgnoresForwardedHeadersFromUntrustedPeer(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/login", nil)
	req.RemoteAddr = "198.51.100.20:44321"
	req.Header.Set("X-Forwarded-For", "203.0.113.99")
	if got := loginIP(req, ""); got != "198.51.100.20" {
		t.Fatalf("untrusted peer must not control login IP: got %q", got)
	}
}

func TestLoginIPUsesForwardedChainOnlyFromTrustedProxy(t *testing.T) {
	trusted := "10.0.0.0/8"
	req := httptest.NewRequest(http.MethodPost, "/login", nil)
	req.RemoteAddr = "10.0.0.2:44321"
	req.Header.Set("X-Forwarded-For", "203.0.113.250, 198.51.100.8, 10.0.0.1")
	if got := loginIP(req, trusted); got != "198.51.100.8" {
		t.Fatalf("expected first untrusted hop from right, got %q", got)
	}
}

func TestLoginIPMalformedForwardedChainFallsBackToPeer(t *testing.T) {
	trusted := "10.0.0.0/8"
	req := httptest.NewRequest(http.MethodPost, "/login", nil)
	req.RemoteAddr = "10.0.0.2:44321"
	req.Header.Set("X-Forwarded-For", "198.51.100.8, not-an-ip")
	if got := loginIP(req, trusted); got != "10.0.0.2" {
		t.Fatalf("malformed forwarded chain must fall back to peer, got %q", got)
	}
}

func TestParseTrustedProxyCIDRs(t *testing.T) {
	got, err := parseTrustedProxyCIDRs(" 10.0.0.0/8, 192.0.2.10/32 ")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].String() != "10.0.0.0/8" || got[1].String() != "192.0.2.10/32" {
		t.Fatalf("unexpected trusted proxy CIDRs: %#v", got)
	}
	if err := ValidateTrustedProxyCIDRs("10.0.0.0/not-a-prefix"); err == nil {
		t.Fatal("invalid trusted proxy CIDR must fail startup validation")
	}
}


func TestAuthImmediatelyEnforcesCurrentAccountState(t *testing.T) {
	for _, tc := range []struct {
		name       string
		updateSQL  string
		wantStatus int
	}{
		{name: "disabled account", updateSQL: "UPDATE users SET enabled = 0 WHERE username = 'admin'", wantStatus: http.StatusUnauthorized},
		{name: "demoted account", updateSQL: "UPDATE users SET role = 'operator' WHERE username = 'admin'", wantStatus: http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, err := OpenStore(t.TempDir() + "/admin.db")
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()

			hash, err := bcrypt.GenerateFromPassword([]byte("valid-admin-password"), bcrypt.MinCost)
			if err != nil {
				t.Fatal(err)
			}
			if err := store.CreateUser("admin", string(hash), "admin"); err != nil {
				t.Fatal(err)
			}
			user, err := store.UserByUsername("admin")
			if err != nil {
				t.Fatal(err)
			}
			a := &App{store: store, jwtKey: []byte("test-secret")}
			token, err := a.signToken(user)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.db.Exec(tc.updateSQL); err != nil {
				t.Fatal(err)
			}

			called := false
			handler := a.auth(func(http.ResponseWriter, *http.Request) { called = true })
			req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			handler(rec, req)

			if rec.Code != tc.wantStatus || called {
				t.Fatalf("stale admin token status=%d called=%v, want status=%d; body=%s", rec.Code, called, tc.wantStatus, rec.Body.String())
			}
		})
	}
}
