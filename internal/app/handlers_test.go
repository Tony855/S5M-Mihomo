package app

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"gopkg.in/yaml.v3"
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
