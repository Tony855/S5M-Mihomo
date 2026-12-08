package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

func TestIsInternalSettingKey(t *testing.T) {
	for _, k := range []string{"jwt_secret", "mihomo_secret_controller", "sub_token"} {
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

func TestBuildSubscriptionConfigRoutesThroughProxyGroup(t *testing.T) {
	proxies := []Proxy{
		{Name: "node-a", Type: "socks5", Server: "192.0.2.10", Port: 1080, Enabled: true, Mode: "proxy"},
		{Name: "disabled", Type: "socks5", Server: "192.0.2.11", Port: 1080, Enabled: false, Mode: "proxy"},
	}
	raw, err := buildSubscriptionConfig(proxies)
	if err != nil {
		t.Fatalf("build subscription: %v", err)
	}
	var got struct {
		ProxyGroups []struct {
			Name    string   `yaml:"name"`
			Type    string   `yaml:"type"`
			Proxies []string `yaml:"proxies"`
		} `yaml:"proxy-groups"`
		Rules []string `yaml:"rules"`
	}
	if err := yaml.Unmarshal(raw, &got); err != nil {
		t.Fatalf("parse subscription: %v", err)
	}
	if len(got.ProxyGroups) != 1 || got.ProxyGroups[0].Name != "PROXY" || got.ProxyGroups[0].Type != "select" {
		t.Fatalf("subscription must expose an explicit selectable PROXY group: %#v", got.ProxyGroups)
	}
	if len(got.ProxyGroups[0].Proxies) != 1 || got.ProxyGroups[0].Proxies[0] != "node-a" {
		t.Fatalf("subscription group contains unexpected nodes: %#v", got.ProxyGroups[0].Proxies)
	}
	if len(got.Rules) != 1 || got.Rules[0] != "MATCH,PROXY" {
		t.Fatalf("subscription must route all traffic through PROXY: %#v", got.Rules)
	}
}

func TestBuildSubscriptionConfigRejectsAllTrafficWhenNoEnabledNodes(t *testing.T) {
	raw, err := buildSubscriptionConfig([]Proxy{
		{Name: "disabled", Type: "socks5", Server: "192.0.2.11", Port: 1080, Enabled: false, Mode: "proxy"},
	})
	if err != nil {
		t.Fatalf("build empty subscription: %v", err)
	}
	var got struct {
		ProxyGroups []map[string]any `yaml:"proxy-groups"`
		Rules       []string         `yaml:"rules"`
	}
	if err := yaml.Unmarshal(raw, &got); err != nil {
		t.Fatalf("parse empty subscription: %v", err)
	}
	if len(got.ProxyGroups) != 0 {
		t.Fatalf("empty subscription must not expose proxy groups: %#v", got.ProxyGroups)
	}
	if len(got.Rules) != 1 || got.Rules[0] != "MATCH,REJECT" {
		t.Fatalf("empty subscription must fail closed: %#v", got.Rules)
	}
}

func TestValidSubscriptionToken(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"
	if !validSubscriptionToken(token, token) {
		t.Fatal("matching subscription token should be accepted")
	}
	for _, candidate := range []string{"", "short", "0123456789abcdef0123456789abcdeg"} {
		if validSubscriptionToken(token, candidate) {
			t.Fatalf("unexpectedly accepted token %q", candidate)
		}
	}
	if validSubscriptionToken("", "") {
		t.Fatal("empty configured token must never authorize a subscription")
	}
}

func TestRotateSubscriptionTokenStoresSecretAndReturnsNewURLOnlyOnce(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()
	a := &App{store: store}

	rotate := httptest.NewRecorder()
	a.handleRotateSubscriptionToken(rotate, httptest.NewRequest(http.MethodPost, "/api/v1/subscription/token/rotate", nil))
	if rotate.Code != http.StatusOK {
		t.Fatalf("rotate status = %d, body=%s", rotate.Code, rotate.Body.String())
	}
	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	token := settings["sub_token"]
	if len(token) != 64 {
		t.Fatalf("stored token length = %d, want 64 hex characters", len(token))
	}
	if !strings.Contains(rotate.Body.String(), "/api/v1/subscribe?token="+token) {
		t.Fatal("rotation response must return the newly generated subscription path")
	}

	read := httptest.NewRecorder()
	a.handleGetSettings(read, httptest.NewRequest(http.MethodGet, "/api/v1/settings", nil))
	if strings.Contains(read.Body.String(), token) || strings.Contains(read.Body.String(), "sub_token") {
		t.Fatalf("generic settings response leaked subscription token: %s", read.Body.String())
	}

	oldToken := token
	rotateAgain := httptest.NewRecorder()
	a.handleRotateSubscriptionToken(rotateAgain, httptest.NewRequest(http.MethodPost, "/api/v1/subscription/token/rotate", nil))
	if rotateAgain.Code != http.StatusOK {
		t.Fatalf("second rotate status = %d", rotateAgain.Code)
	}
	settings, err = store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["sub_token"] == oldToken {
		t.Fatal("rotation must invalidate and replace the previous token")
	}
}

func TestPasswordChangeEnforcesInitialPasswordMinimum(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	oldHash, err := bcrypt.GenerateFromPassword([]byte("old-password-123"), bcrypt.DefaultCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreateUser("admin", string(oldHash), "admin"); err != nil {
		t.Fatal(err)
	}
	user, err := store.UserByUsername("admin")
	if err != nil {
		t.Fatal(err)
	}
	a := &App{store: store}

	request := func(newPassword string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/api/v1/auth/password",
			strings.NewReader(`{"old":"old-password-123","new":"`+newPassword+`"}`))
		req = req.WithContext(context.WithValue(req.Context(), userKey, user))
		rec := httptest.NewRecorder()
		a.handlePassword(rec, req)
		return rec
	}

	if got := request("12345678901").Code; got != http.StatusBadRequest {
		t.Fatalf("11-character password status = %d, want %d", got, http.StatusBadRequest)
	}
	if got := request("123456789012").Code; got != http.StatusOK {
		t.Fatalf("12-character password status = %d, want %d", got, http.StatusOK)
	}
}

func TestMonitorTrafficConcurrentRequestsAreRaceFree(t *testing.T) {
	mihomo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"downloadTotal":123456,"uploadTotal":654321,"connections":[]}`))
	}))
	defer mihomo.Close()

	a := &App{cfg: Config{MihomoAPI: mihomo.URL, MihomoSecret: "test-secret", trafficState: &trafficState{}}}
	const requests = 64
	var wg sync.WaitGroup
	wg.Add(requests)
	for i := 0; i < requests; i++ {
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/monitor/traffic", nil)
			rec := httptest.NewRecorder()
			a.handleMonitorTraffic(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("monitor status = %d, want %d", rec.Code, http.StatusOK)
			}
		}()
	}
	wg.Wait()
}

func TestHandleImportProxiesAcceptsFrontendStructuredPayload(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	a := &App{store: store}
	body := `{"proxies":[{"name":"node-ui","type":"socks5","server":"192.0.2.10","port":1080,"source_cidr":"0.0.0.0/0","enabled":true,"extra":{"username":"user","password":"secret"}}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/proxies/import", strings.NewReader(body))
	a.handleImportProxies(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d, body=%s", rec.Code, rec.Body.String())
	}
	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 1 || proxies[0].Name != "node-ui" || proxies[0].Port != 1080 {
		t.Fatalf("frontend structured payload was not persisted: %#v", proxies)
	}
	if proxies[0].Extra["username"] != "user" {
		t.Fatalf("proxy credentials were not preserved: %#v", proxies[0].Extra)
	}
}

func TestHandleImportProxiesAcceptsDocumentedTextAndRejectsInvalidPort(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	a := &App{store: store}
	body := `{"content":"node-text socks5 192.0.2.11 1080\nbad-port socks5 192.0.2.12 70000"}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/proxies/import", strings.NewReader(body))
	a.handleImportProxies(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d, body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"success":1`) || !strings.Contains(rec.Body.String(), `"fail":1`) {
		t.Fatalf("expected one successful and one rejected row, got %s", rec.Body.String())
	}
	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 1 || proxies[0].Name != "node-text" {
		t.Fatalf("invalid port was persisted or valid row was lost: %#v", proxies)
	}
}
 
func TestHandleSaveConfigUsesStrictBoundedJSONDecoder(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	a := &App{store: store}
	cases := []struct {
		name string
		body string
		want int
	}{
		{name: "valid draft", body: `{"config_yaml":"mixed-port: 7890"}`, want: http.StatusOK},
		{name: "unknown field", body: `{"config_yaml":"mixed-port: 7890","unexpected":true}`, want: http.StatusBadRequest},
		{name: "trailing JSON", body: `{"config_yaml":"mixed-port: 7890"} {"config_yaml":"mixed-port: 7891"}`, want: http.StatusBadRequest},
		{name: "oversized body", body: `{"config_yaml":"` + strings.Repeat("x", maxJSONRequestBody) + `"}`, want: http.StatusBadRequest},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/config/save", strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			a.handleSaveConfig(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.want, rec.Body.String())
			}
		})
	}

	settings, err := store.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if settings["config_yaml"] != "mixed-port: 7890" {
		t.Fatalf("invalid requests changed saved draft: %q", settings["config_yaml"])
	}
}
