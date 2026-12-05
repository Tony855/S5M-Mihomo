package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestIsInternalSettingKey(t *testing.T) {
	for _, k := range []string{"jwt_secret", "mihomo_secret_controller"} {
		if !isInternalSettingKey(k) {
			t.Errorf("%q should be internal", k)
		}
	}
	for _, k := range []string{"tun_enable", "subscribe_url", "theme"} {
		if isInternalSettingKey(k) {
			t.Errorf("%q should be public", k)
		}
	}
}

func TestBackupDownloadRequiresBearerAuthorization(t *testing.T) {
	a := &App{jwtKey: []byte("test-secret")}
	handler := a.Router(fstest.MapFS{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/backup?token=legacy-query-token", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("query-string token must not authorize backup download: got HTTP %d", rec.Code)
	}
}
