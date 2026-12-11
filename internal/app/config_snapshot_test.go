package app

import (
	"path/filepath"
	"testing"
)

func TestConfigInputsReturnsProxyAndSettingsSnapshot(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), "s5m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	proxy := &Proxy{
		Name: "node-a", Mode: "proxy", Type: "socks5",
		Server: "192.0.2.10", Port: 1080, SourceCIDR: "192.0.2.0/24",
		Extra: map[string]any{"udp": true}, Enabled: true,
	}
	if err := store.CreateProxy(proxy); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateSettings(map[string]string{
		"tun_enable": "true", "custom_dns_upstreams": "https://dns.example/dns-query",
	}); err != nil {
		t.Fatal(err)
	}

	proxies, settings, err := store.ConfigInputs()
	if err != nil {
		t.Fatalf("ConfigInputs: %v", err)
	}
	if len(proxies) != 1 || proxies[0].ID != proxy.ID || proxies[0].Name != "node-a" || !proxies[0].Enabled {
		t.Fatalf("unexpected proxy snapshot: %#v", proxies)
	}
	if proxies[0].Extra["udp"] != true {
		t.Fatalf("proxy extra config missing from snapshot: %#v", proxies[0].Extra)
	}
	if settings["tun_enable"] != "true" || settings["custom_dns_upstreams"] != "https://dns.example/dns-query" {
		t.Fatalf("unexpected settings snapshot: %#v", settings)
	}
}
