package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildConfigIgnoresDisabledProxyCIDR(t *testing.T) {
	proxies := []Proxy{
		{
			ID: 5, Name: "S5M-23049", Mode: "proxy",
			Type: "socks5", Server: "151.242.11.70", Port: 23049,
			SourceCIDR: "192.168.1.250/32", Enabled: false,
		},
		{
			ID: 7, Name: "socks5-151.242.11.70:23049", Mode: "proxy",
			Type: "socks5", Server: "151.242.11.70", Port: 23049,
			SourceCIDR: "0.0.0.0/0", Enabled: true,
		},
		{
			ID: 8, Name: "socks5-2401:b60:e00e:7244:::23050", Mode: "proxy",
			Type: "socks5", Server: "2401:b60:e00e:7244::", Port: 23050,
			SourceCIDR: "0.0.0.0/0", Enabled: true,
		},
	}

	got, err := buildConfigFromProxies(proxies, "test-secret")
	if err != nil {
		t.Fatalf("生成配置失败：%v", err)
	}

	unwantedRule := "SRC-IP-CIDR,192.168.1.250/32,socks5-151.242.11.70:23049"
	if strings.Contains(got, unwantedRule) {
		t.Fatalf("禁用节点的 SourceCIDR 不应生成规则 %q\n生成内容：\n%s", unwantedRule, got)
	}
	if strings.Contains(got, "NETWORK,UDP,DIRECT") {
		t.Fatal("不应生成全局 UDP 直连规则")
	}
	if !strings.Contains(got, "MATCH,REJECT") {
		t.Fatal("缺少默认 MATCH,REJECT 规则")
	}
	if strings.Contains(got, "name: S5M-23049") {
		t.Fatal("禁用的 ID 5 不应被写入代理出口列表")
	}
}

func TestBuildConfigRejectsDuplicateCIDR(t *testing.T) {
	proxies := []Proxy{
		{
			Name: "proxy-a", Mode: "proxy", Type: "socks5",
			Server: "192.0.2.10", Port: 1080,
			SourceCIDR: "192.168.1.250/32", Enabled: true,
		},
		{
			Name: "proxy-b", Mode: "proxy", Type: "socks5",
			Server: "192.0.2.11", Port: 1080,
			SourceCIDR: "192.168.1.250/32", Enabled: true,
		},
	}

	if _, err := buildConfigFromProxies(proxies, "test-secret"); err == nil {
		t.Fatal("重复客户端网段应返回错误")
	}
}

func TestBuildConfigRejectsInvalidCIDR(t *testing.T) {
	proxies := []Proxy{
		{
			Name: "proxy-a", Mode: "proxy", Type: "socks5",
			Server: "192.0.2.10", Port: 1080,
			SourceCIDR: "not-a-cidr", Enabled: true,
		},
	}

	if _, err := buildConfigFromProxies(proxies, "test-secret"); err == nil {
		t.Fatal("无效 CIDR 应返回错误")
	}
}

func TestBuildConfigRejectsOverlappingCIDRs(t *testing.T) {
	proxies := []Proxy{
		{
			Name: "wide", Mode: "proxy", Type: "socks5",
			Server: "192.0.2.10", Port: 1080,
			SourceCIDR: "192.168.1.0/24", Enabled: true,
		},
		{
			Name: "narrow", Mode: "proxy", Type: "socks5",
			Server: "192.0.2.11", Port: 1080,
			SourceCIDR: "192.168.1.10/32", Enabled: true,
		},
	}
	if _, err := buildConfigFromProxies(proxies, "test-secret"); err == nil {
		t.Fatal("overlapping source CIDRs must be rejected")
	}
}

func TestWriteAtomicFileReplacesContentsAndKeepsPrivateMode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomicFile(path, []byte("new-config"), 0o600); err != nil {
		t.Fatalf("writeAtomicFile: %v", err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "new-config" {
		t.Fatalf("unexpected file contents %q", got)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("expected mode 0600, got %o", info.Mode().Perm())
	}
	temps, err := filepath.Glob(filepath.Join(dir, ".s5m-config-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(temps) != 0 {
		t.Fatalf("temporary files left behind: %#v", temps)
	}
}

func TestApplyTunSettingDefaultsToDisabled(t *testing.T) {
	config, err := buildConfigFromProxies(nil, "test-secret")
	if err != nil {
		t.Fatalf("build config: %v", err)
	}

	got := applyTunSetting(config, false)
	if !strings.Contains(got, "tun:\n    enable: false") {
		t.Fatal("TUN must be disabled unless explicitly enabled")
	}
	if strings.Contains(got, "tun:\n    enable: true") {
		t.Fatal("default config must not retain enabled TUN")
	}
	if !strings.Contains(got, "ipv6: false") {
		t.Fatal("global IPv6 must remain explicitly disabled by default")
	}
	if !strings.Contains(got, "dns:\n    enable: true\n    ipv6: false") {
		t.Fatal("DNS AAAA resolution must remain explicitly disabled by default")
	}
	if !strings.Contains(got, "default-nameserver:\n        - tls://1.1.1.1\n        - tls://1.0.0.1") {
		t.Fatal("DNS bootstrap resolvers must use encrypted DNS-over-TLS endpoints")
	}
	if strings.Contains(got, "default-nameserver:\n        - 223.5.5.5") ||
		strings.Contains(got, "default-nameserver:\n        - 119.29.29.29") {
		t.Fatal("plaintext DNS bootstrap resolvers must not be generated")
	}
}

func TestApplyTunSettingEnablesOnlyOnExplicitOptIn(t *testing.T) {
	config, err := buildConfigFromProxies(nil, "test-secret")
	if err != nil {
		t.Fatalf("build config: %v", err)
	}

	got := applyTunSetting(config, true)
	if !strings.Contains(got, "tun:\n    enable: true") {
		t.Fatal("explicit TUN opt-in must enable TUN")
	}
	if strings.Contains(got, "tun:\n    enable: false") {
		t.Fatal("explicit TUN opt-in must not leave TUN disabled")
	}
}

func TestBuildConfigPinsDoHToFailClosedProxyGroup(t *testing.T) {
	config, err := buildConfigFromProxies(nil, "test-secret")
	if err != nil {
		t.Fatalf("build config without proxies: %v", err)
	}
	for _, upstream := range []string{
		"https://dns.alidns.com/dns-query#S5M_DNS_EGRESS",
		"https://doh.pub/dns-query#S5M_DNS_EGRESS",
		"https://dns.cloudflare.com/dns-query#S5M_DNS_EGRESS",
		"https://dns.google/dns-query#S5M_DNS_EGRESS",
	} {
		if !strings.Contains(config, upstream) {
			t.Fatalf("DoH upstream is not pinned to the DNS egress group: %s", upstream)
		}
	}
	groupStart := strings.Index(config, "proxy-groups:")
	if groupStart < 0 {
		t.Fatalf("DNS egress proxy group is missing:\n%s", config)
	}
	groupEnd := strings.Index(config[groupStart:], "\nrules:")
	if groupEnd < 0 {
		t.Fatalf("rules block is missing after DNS egress group:\n%s", config)
	}
	group := config[groupStart : groupStart+groupEnd]
	if !strings.Contains(group, "name: S5M_DNS_EGRESS") ||
		!strings.Contains(group, "type: select") ||
		!strings.Contains(group, "REJECT") ||
		strings.Contains(group, "DIRECT") {
		t.Fatalf("empty proxy inventory must generate a reject-only DNS egress group:\n%s", group)
	}
	if strings.Contains(config, "https://dns.alidns.com/dns-query\n") ||
		strings.Contains(config, "https://dns.cloudflare.com/dns-query\n") {
		t.Fatal("DoH upstream must not be generated without an explicit proxy-group binding")
	}
}

func TestBuildConfigDNSGroupIncludesOnlyEnabledProxyNodes(t *testing.T) {
	proxies := []Proxy{
		{Name: "enabled-node", Mode: "proxy", Type: "socks5", Server: "192.0.2.10", Port: 1080, Enabled: true},
		{Name: "disabled-node", Mode: "proxy", Type: "socks5", Server: "192.0.2.11", Port: 1080, Enabled: false},
	}
	config, err := buildConfigFromProxies(proxies, "test-secret")
	if err != nil {
		t.Fatalf("build config: %v", err)
	}
	groupStart := strings.Index(config, "proxy-groups:")
	if groupStart < 0 {
		t.Fatalf("proxy group block not found:\n%s", config)
	}
	groupEnd := strings.Index(config[groupStart:], "\nrules:")
	if groupEnd < 0 {
		t.Fatalf("rules block not found after proxy group:\n%s", config)
	}
	group := config[groupStart : groupStart+groupEnd]
	if !strings.Contains(group, "- enabled-node") || !strings.Contains(group, "- REJECT") {
		t.Fatalf("DNS group must include enabled node and REJECT:\n%s", group)
	}
	if strings.Contains(group, "disabled-node") {
		t.Fatalf("disabled proxy must not be a DNS egress member:\n%s", group)
	}
}

func TestBuildConfigRejectsReservedDNSEgressGroupName(t *testing.T) {
	proxies := []Proxy{{
		Name: dnsProxyGroupName, Mode: "proxy", Type: "socks5",
		Server: "192.0.2.10", Port: 1080, Enabled: true,
	}}
	if _, err := buildConfigFromProxies(proxies, "test-secret"); err == nil {
		t.Fatal("proxy names colliding with the reserved DNS egress group must be rejected")
	}
}

func TestValidateMihomoCandidateUsesInjectedValidator(t *testing.T) {
	a := &App{cfg: Config{validateConfig: func(configDir, candidate string) error {
		if configDir != "/tmp/s5m-config" || candidate != "/tmp/s5m-config/candidate.yaml" {
			t.Fatalf("unexpected validator arguments: %q %q", configDir, candidate)
		}
		return nil
	}}}
	if err := a.validateMihomoCandidate("/tmp/s5m-config", "/tmp/s5m-config/candidate.yaml"); err != nil {
		t.Fatalf("injected validator should accept candidate: %v", err)
	}
}

func TestValidateMihomoCandidatePropagatesInjectedFailure(t *testing.T) {
	want := os.ErrPermission
	a := &App{cfg: Config{validateConfig: func(string, string) error { return want }}}
	if err := a.validateMihomoCandidate("/tmp", "/tmp/candidate.yaml"); err != want {
		t.Fatalf("expected injected validation error %v, got %v", want, err)
	}
}

func TestReloadPublishedConfigUsesInjectedReloader(t *testing.T) {
	called := false
	a := &App{cfg: Config{reloadConfig: func() error {
		called = true
		return nil
	}}}
	if err := a.reloadPublishedConfig(); err != nil {
		t.Fatalf("injected reload should succeed: %v", err)
	}
	if !called {
		t.Fatal("injected reload was not called")
	}
}

func TestReloadPublishedConfigPropagatesInjectedFailure(t *testing.T) {
	want := os.ErrClosed
	a := &App{cfg: Config{reloadConfig: func() error { return want }}}
	if err := a.reloadPublishedConfig(); err != want {
		t.Fatalf("expected injected reload error %v, got %v", want, err)
	}
}

func TestParseCustomDNSUpstreamsAcceptsDoHAndDoT(t *testing.T) {
	got, err := parseCustomDNSUpstreams("https://dns.example/dns-query\ntls://1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "https://dns.example/dns-query#S5M_DNS_EGRESS" ||
		got[1] != "tls://1.1.1.1#S5M_DNS_EGRESS" {
		t.Fatalf("unexpected parsed DNS upstreams: %#v", got)
	}
}

func TestParseCustomDNSUpstreamsRejectsInsecureOrMalformedServers(t *testing.T) {
	for _, input := range []string{
		"8.8.8.8",
		"udp://8.8.8.8",
		"https://user:pass@dns.example/dns-query",
		"https://dns.example/dns-query?token=x",
		"tls://dns.example/dns-query",
		"file:///etc/passwd",
	} {
		if _, err := parseCustomDNSUpstreams(input); err == nil {
			t.Errorf("expected invalid upstream %q to be rejected", input)
		}
	}
}

func TestBuildConfigUsesCustomDNSForPrimaryAndFallback(t *testing.T) {
	config, err := buildConfigFromProxiesWithDNS(nil, "test-secret",
		"https://dns.example/dns-query\ntls://1.1.1.1")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"https://dns.example/dns-query#S5M_DNS_EGRESS",
		"tls://1.1.1.1#S5M_DNS_EGRESS",
	} {
		if strings.Count(config, want) != 2 {
			t.Fatalf("custom upstream %q must be used in nameserver and fallback; config:\n%s", want, config)
		}
	}
	if strings.Contains(config, "https://dns.alidns.com/dns-query") ||
		strings.Contains(config, "https://dns.cloudflare.com/dns-query") {
		t.Fatal("custom DNS configuration must replace built-in upstreams")
	}
}

func TestParseCustomDNSUpstreamsRejectsOutOfRangePorts(t *testing.T) {
	for _, raw := range []string{
		"https://dns.example:0/dns-query",
		"https://dns.example:65536/dns-query",
		"tls://1.1.1.1:99999",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := parseCustomDNSUpstreams(raw); err == nil {
				t.Fatalf("custom DNS upstream with invalid port %q was accepted", raw)
			}
		})
	}
}

func TestParseCustomDNSUpstreamsAcceptsValidExplicitPorts(t *testing.T) {
	for _, raw := range []string{
		"https://dns.example:443/dns-query",
		"tls://1.1.1.1:853",
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := parseCustomDNSUpstreams(raw); err != nil {
				t.Fatalf("valid custom DNS upstream %q rejected: %v", raw, err)
			}
		})
	}
}
