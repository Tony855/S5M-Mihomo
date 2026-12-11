package app

import (
	"encoding/json"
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

	if err := store.UpdateSettings(map[string]string{"tun_enable": "true", "jwt_secret": "original-jwt", "mihomo_secret_controller": "original-mihomo", "sub_token": "original-sub"}); err != nil {
		t.Fatal(err)
	}
	a := &App{store: store}

	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings",
		strings.NewReader(`{"tun_enable":"false","jwt_secret":"attacker-jwt"}`))
	rec := httptest.NewRecorder()
	a.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["tun_enable"] != "true" {
		t.Fatalf("rejected mixed request partially changed public setting: tun_enable=%q", settings["tun_enable"])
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
		strings.NewReader(`{"tun_enable":"false"}`))
	rec := httptest.NewRecorder()
	a.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["tun_enable"] != "false" {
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

func TestUpdateSettingsRejectsUnknownKeysWithoutPartialWrites(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	if err := store.UpdateSettings(map[string]string{"tun_enable": "true"}); err != nil {
		t.Fatal(err)
	}
	a := &App{store: store}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(`{"tun_enable":"false","theme":"dark"}`))
	rec := httptest.NewRecorder()
	a.handleUpdateSettings(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["tun_enable"] != "true" {
		t.Fatalf("rejected request partially wrote settings: %#v", settings)
	}
}

func TestUpdateSettingsRejectsCustomDNSOutOfRangePortWithoutPersisting(t *testing.T) {
	for _, value := range []string{
		"https://dns.example:0/dns-query",
		"https://dns.example:65536/dns-query",
		"tls://1.1.1.1:99999",
	} {
		t.Run(value, func(t *testing.T) {
			store, err := OpenStore(t.TempDir() + "/settings.db")
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()
			a := &App{store: store}
			body := strings.ReplaceAll(
				"{\"custom_dns_upstreams\":\"VALUE\"}",
				"VALUE", value,
			)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(body))
			a.handleUpdateSettings(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			settings, err := store.GetSettings()
			if err != nil {
				t.Fatal(err)
			}
			if _, exists := settings["custom_dns_upstreams"]; exists {
				t.Fatal("invalid DNS upstream must not be persisted")
			}
		})
	}
}

func TestUpdateSettingsRejectsInvalidTUNBooleanWithoutPersisting(t *testing.T) {
	for _, value := range []string{"", "yes", "1", "TRUE", "falsey"} {
		t.Run(value, func(t *testing.T) {
			store, err := OpenStore(t.TempDir() + "/settings.db")
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()
			if err := store.UpdateSettings(map[string]string{"tun_enable": "true"}); err != nil {
				t.Fatal(err)
			}
			a := &App{store: store}
			body, err := json.Marshal(map[string]string{"tun_enable": value})
			if err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/api/v1/settings", strings.NewReader(string(body)))
			a.handleUpdateSettings(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status=%d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
			}
			settings, err := store.GetSettings()
			if err != nil {
				t.Fatal(err)
			}
			if settings["tun_enable"] != "true" {
				t.Fatalf("invalid TUN value changed persisted setting: %#v", settings)
			}
		})
	}
}
