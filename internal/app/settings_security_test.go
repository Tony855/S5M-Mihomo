package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpdateSettingsRejectsInternalSecretsWithoutPartialWrites(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	if err := store.UpdateSettings(map[string]string{"theme": "dark", "jwt_secret": "original-jwt", "mihomo_secret_controller": "original-mihomo", "sub_token": "original-sub"}); err != nil {
		t.Fatal(err)
	}
	a := &App{store: store}

	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"theme":"light","jwt_secret":"attacker-jwt"}`))
	rec := httptest.NewRecorder()
	a.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["theme"] != "dark" {
		t.Fatalf("rejected mixed request partially changed public setting: theme=%q", settings["theme"])
	}
	if settings["jwt_secret"] != "original-jwt" || settings["mihomo_secret_controller"] != "original-mihomo" || settings["sub_token"] != "original-sub" {
		t.Fatalf("rejected request changed internal secrets: %#v", settings)
	}
}

func TestUpdateSettingsAcceptsPublicSettings(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	a := &App{store: store}

	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"theme":"dark","tun_enable":"false"}`))
	rec := httptest.NewRecorder()
	a.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["theme"] != "dark" || settings["tun_enable"] != "false" {
		t.Fatalf("public settings were not persisted: %#v", settings)
	}
}


func TestUpdateSettingsValidatesCustomDNSBeforePersisting(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	a := &App{store: store}

	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader("{\"custom_dns_upstreams\":\"8.8.8.8\"}"))
	rec := httptest.NewRecorder()
	a.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := settings["custom_dns_upstreams"]; exists {
		t.Fatal("invalid custom DNS value must not be persisted")
	}

	req = httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader("{\"custom_dns_upstreams\":\"https://dns.example/dns-query\\ntls://1.1.1.1\"}"))
	rec = httptest.NewRecorder()
	a.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("valid encrypted DNS settings rejected: status=%d body=%s", rec.Code, rec.Body.String())
	}
}
