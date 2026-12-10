package app

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReloadMihomoChecksRuntimeHealth(t *testing.T) {
	var reloadCalls, healthCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/configs":
			reloadCalls++
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/version":
			healthCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"version":"v1.19.31"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret", MihomoConfigPath: "/data/config.yaml"}}
	if err := a.ReloadMihomo(); err != nil {
		t.Fatalf("reload should pass when runtime is healthy: %v", err)
	}
	if reloadCalls != 1 || healthCalls != 1 {
		t.Fatalf("reload calls=%d health calls=%d, want 1 each", reloadCalls, healthCalls)
	}
}

func TestReloadMihomoFailsWhenRuntimeHealthCheckFails(t *testing.T) {
	tests := []struct {
		name string
		code int
		body string
		want string
	}{
		{name: "http error", code: http.StatusServiceUnavailable, body: "starting", want: "HTTP 503"},
		{name: "invalid json", code: http.StatusOK, body: "{", want: "invalid version document"},
		{name: "missing version", code: http.StatusOK, body: "{}", want: "no version"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					w.WriteHeader(http.StatusNoContent)
					return
				}
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret", MihomoConfigPath: "/data/config.yaml"}}
			err := a.ReloadMihomo()
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("ReloadMihomo() error = %v, want substring %q", err, tt.want)
			}
		})
	}
}

func TestReloadMihomoFailsWhenReloadRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte("invalid config"))
	}))
	defer server.Close()
	a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret", MihomoConfigPath: "/data/config.yaml"}}
	err := a.ReloadMihomo()
	if err == nil || !strings.Contains(err.Error(), "HTTP 400") {
		t.Fatalf("ReloadMihomo() error = %v, want HTTP 400", err)
	}
}

func TestMihomoInfoRequiresNonEmptyStringVersion(t *testing.T) {
	for _, body := range []string{`{}`, `{"version":null}`, `{"version":12}`, `{"version":""}`} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret"}}
		info := a.MihomoInfo()
		server.Close()
		if info["online"] != false {
			t.Fatalf("MihomoInfo unexpectedly considered %s online: %#v", body, info)
		}
	}
}

func TestMihomoInfoSurfacesRuntimeErrors(t *testing.T) {
	tests := []struct {
		name string
		code int
		body string
		want string
	}{
		{name: "http error", code: http.StatusServiceUnavailable, body: "warming up", want: "HTTP 503"},
		{name: "invalid json", code: http.StatusOK, body: "{", want: "invalid version document"},
		{name: "missing version", code: http.StatusOK, body: "{}", want: "no valid version"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret"}}
			info := a.MihomoInfo()
			if info["online"] != false {
				t.Fatalf("MihomoInfo unexpectedly reported online: %#v", info)
			}
			errText, _ := info["error"].(string)
			if !strings.Contains(errText, tt.want) {
				t.Fatalf("error=%q, want substring %q", errText, tt.want)
			}
		})
	}
}
