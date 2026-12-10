package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestGetSettingsRedactsInternalSecrets(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/settings.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	wantPublic := map[string]string{
		"theme": "dark",
		"tun_enable": "false",
	}
	secrets := map[string]string{
		"jwt_secret": "jwt-value-must-not-leak",
		"mihomo_secret_controller": "mihomo-value-must-not-leak",
		"sub_token": "subscription-value-must-not-leak",
	}
	all := make(map[string]string, len(wantPublic)+len(secrets))
	for k, v := range wantPublic {
		all[k] = v
	}
	for k, v := range secrets {
		all[k] = v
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
	for key, value := range wantPublic {
		if got[key] != value {
			t.Fatalf("public setting %q = %q, want %q", key, got[key], value)
		}
	}
	for key := range secrets {
		if _, exists := got[key]; exists {
			t.Fatalf("internal secret key %q leaked in response", key)
		}
	}
	for _, value := range secrets {
		if string(rec.Body.Bytes()) == value || containsString(rec.Body.String(), value) {
			t.Fatal("internal secret value leaked in response")
		}
	}
}

func containsString(haystack, needle string) bool {
	return len(needle) > 0 && len(haystack) >= len(needle) &&
		// Keep this helper local to the test without importing strings.
		func() bool {
			for i := 0; i+len(needle) <= len(haystack); i++ {
				if haystack[i:i+len(needle)] == needle {
					return true
				}
			}
			return false
		}()
}
