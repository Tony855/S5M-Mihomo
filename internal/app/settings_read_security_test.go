package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGetSettingsRedactsInternalSecrets(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	public := map[string]string{"tun_enable": "false", "custom_dns_upstreams": "https://dns.example/dns-query"}
	secrets := map[string]string{
		"jwt_secret":               "jwt-value-must-not-leak",
		"mihomo_secret_controller": "mihomo-value-must-not-leak",
		"sub_token":                "subscription-value-must-not-leak",
	}
	all := make(map[string]string, len(public)+len(secrets))
	for key, value := range public {
		all[key] = value
	}
	all["theme"] = "legacy-unknown-setting"
	for key, value := range secrets {
		all[key] = value
	}
	if err := store.UpdateSettings(all); err != nil {
		t.Fatal(err)
	}

	a := &App{store: store}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil)
	rec := httptest.NewRecorder()
	a.handleGetSettings(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	for key, value := range public {
		if got[key] != value {
			t.Fatalf("public setting %q = %q, want %q", key, got[key], value)
		}
	}
	if _, exists := got["theme"]; exists {
		t.Error("unknown legacy setting must not be exposed")
	}
	for key, value := range secrets {
		if _, exists := got[key]; exists {
			t.Errorf("internal secret key %q leaked in response", key)
		}
		if strings.Contains(rec.Body.String(), value) {
			t.Errorf("internal secret value for %q leaked in response", key)
		}
	}
}
