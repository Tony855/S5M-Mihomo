package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMonitorTrafficReportsMihomoFailures(t *testing.T) {
	tests := []struct {
		name string
		code int
		body string
		want int
	}{
		{name: "upstream error", code: http.StatusServiceUnavailable, body: `{"error":"starting"}`, want: http.StatusBadGateway},
		{name: "invalid json", code: http.StatusOK, body: `{`, want: http.StatusBadGateway},
		{name: "missing counters", code: http.StatusOK, body: `{"connections":[]}`, want: http.StatusBadGateway},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			state := &trafficState{lastUp: 12, lastDown: 34, lastAt: time.Now()}
			a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret", trafficState: state}}
			rec := httptest.NewRecorder()
			a.handleMonitorTraffic(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitor/traffic", nil))
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tt.want, rec.Body.String())
			}
			state.mu.Lock()
			defer state.mu.Unlock()
			if state.lastUp != 12 || state.lastDown != 34 {
				t.Fatalf("failed response mutated traffic baseline: up=%d down=%d", state.lastUp, state.lastDown)
			}
		})
	}
}

func TestMonitorTrafficReturnsCountersAndConnectionCount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"downloadTotal":100,"uploadTotal":50,"connections":[{},{}]}`))
	}))
	defer server.Close()
	a := &App{cfg: Config{MihomoAPI: server.URL, MihomoSecret: "test-secret", trafficState: &trafficState{}}}
	rec := httptest.NewRecorder()
	a.handleMonitorTraffic(rec, httptest.NewRequest(http.MethodGet, "/api/v1/monitor/traffic", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
	if got := rec.Body.String(); got != "{\"conns\":2,\"down\":0,\"up\":0}\n" {
		t.Fatalf("response = %s, want counters with two connections", got)
	}
}
