package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestOverviewSurfacesMihomoMonitoringFailures(t *testing.T) {
	tests := []struct {
		name string
		code int
		body string
		want string
	}{
		{name: "upstream error", code: http.StatusServiceUnavailable, body: `{"error":"starting"}`, want: "Mihomo connections API 返回 HTTP 503"},
		{name: "invalid json", code: http.StatusOK, body: `{`, want: "Mihomo 流量监控返回无效 JSON"},
		{name: "missing counters", code: http.StatusOK, body: `{"connections":[]}`, want: "Mihomo 流量监控响应缺少必要字段"},
		{name: "trailing json", code: http.StatusOK, body: `{"downloadTotal":1,"uploadTotal":2,"connections":[]} {}`, want: "Mihomo 流量监控响应包含多余 JSON 数据"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/version" {
					_, _ = w.Write([]byte(`{"version":"test"}`))
					return
				}
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()

			store, err := OpenStore(t.TempDir() + "/store.db")
			if err != nil {
				t.Fatal(err)
			}
			defer store.db.Close()

			a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret"}, store: store}
			rec := httptest.NewRecorder()
			a.handleOverview(rec, httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
			}
			var got map[string]any
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got["monitor_error"] != tt.want {
				t.Fatalf("monitor_error = %v, want %q", got["monitor_error"], tt.want)
			}
			if got["downloadTotal"] != nil || got["uploadTotal"] != nil || got["connections"] != nil {
				t.Fatalf("failed monitoring must not fabricate counters: %#v", got)
			}
		})
	}
}

func TestOverviewReturnsValidMihomoMonitoringData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/version" {
			_, _ = w.Write([]byte(`{"version":"test"}`))
			return
		}
		_, _ = w.Write([]byte(`{"downloadTotal":100,"uploadTotal":50,"connections":[{},{}]}`))
	}))
	defer server.Close()

	store, err := OpenStore(t.TempDir() + "/store.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret"}, store: store}
	rec := httptest.NewRecorder()
	a.handleOverview(rec, httptest.NewRequest(http.MethodGet, "/api/v1/overview", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["downloadTotal"] != float64(100) || got["uploadTotal"] != float64(50) || got["monitor_error"] != "" {
		t.Fatalf("unexpected overview monitoring data: %#v", got)
	}
	connections, ok := got["connections"].([]any)
	if !ok || len(connections) != 2 {
		t.Fatalf("connections = %#v, want 2 entries", got["connections"])
	}
}
