package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const baseTemplate = `mode: rule
mixed-port: 7890
log-level: info
external-controller: 127.0.0.1:9090
secret: "__S5M_MIHOMO_SECRET__"
allow-lan: true
find-process-mode: "off"
tcp-concurrent: true
ipv6: false
unified-delay: true
tcp-fast-open: true

sniffer:
    enable: true
    sniff:
        HTTP:
            ports: [80]
            override-destination: true
        TLS:
            ports: [443]
        QUIC:
            ports: [443]
            override-destination: true
tun:
    enable: false
    tcp-concurrent: true
    bind-address: '*'
    stack: mixed
    dns-hijack:
        - 'any:53'
        - 'tcp://any:53'
    auto-detect-interface: true
    auto-route: true
    strict-route: true
dns:
    enable: true
    ipv6: false
    listen: 0.0.0.0:5353
    enhanced-mode: fake-ip
    fake-ip-range: 198.18.0.1/16
    fake-ip-filter:
        - '*.lan'
        - '*.local'
        - '*.msftconnecttest.com'
        - '*.msftncsi.com'
    # Bootstrap resolvers use DNS-over-TLS by IP, avoiding plaintext DNS
    # when resolving the hostnames of the DoH upstreams below.
    default-nameserver:
        - tls://1.1.1.1
        - tls://1.0.0.1
    proxy-server-nameserver:
        - tls://1.1.1.1
        - tls://1.0.0.1
    nameserver:__DNS_NAMESERVERS__
    fallback:__DNS_FALLBACK__
    fallback-filter:
        geoip: true
        geoip-code: CN
        ipcidr:
            - 240.0.0.0/4

proxies:__PROXIES__
proxy-groups:__PROXY_GROUPS__
rules:__RULES__
`

const dnsProxyGroupName = "S5M_DNS_EGRESS"

type proxyGroupOut struct {
	Name    string   `yaml:"name"`
	Type    string   `yaml:"type"`
	Proxies []string `yaml:"proxies"`
}

type proxyOut struct {
	Name   string         `yaml:"name"`
	Type   string         `yaml:"type"`
	Server string         `yaml:"server"`
	Port   int            `yaml:"port"`
	Extra  map[string]any `yaml:",inline"`
}

func indent(s, prefix string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i, l := range lines {
		lines[i] = prefix + l
	}
	return strings.Join(lines, "\n") + "\n"
}

func (a *App) BuildConfig() (string, error) {
	proxies, err := a.store.ListProxies()
	if err != nil {
		return "", err
	}
	secret, err := a.getOrCreateMihomoSecret("mihomo_secret_controller")
	if err != nil {
		return "", err
	}
	settings, err := a.store.GetSettings()
	if err != nil {
		return "", fmt.Errorf("读取运行设置失败: %w", err)
	}
	yml, err := buildConfigFromProxiesWithDNS(proxies, secret, settings["custom_dns_upstreams"])
	if err != nil {
		return "", err
	}
	yml = applyTunSetting(yml, settings["tun_enable"] == "true")
	return yml, nil
}

// applyTunSetting keeps TUN disabled unless the administrator explicitly enables it.
func applyTunSetting(config string, enabled bool) string {
	if enabled {
		return strings.Replace(config, "tun:\n    enable: false", "tun:\n    enable: true", 1)
	}
	return strings.Replace(config, "tun:\n    enable: true", "tun:\n    enable: false", 1)
}

// getOrCreateMihomoSecret creates a cryptographically random API secret for the local Mihomo instance.
func (a *App) getOrCreateMihomoSecret(key string) (string, error) {
	settings, err := a.store.GetSettings()
	if err != nil {
		return "", fmt.Errorf("读取 Mihomo 密钥失败: %w", err)
	}
	if secret := strings.TrimSpace(settings[key]); secret != "" {
		return secret, nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成 Mihomo 随机密钥失败: %w", err)
	}
	secret := hex.EncodeToString(buf)
	created, err := a.store.CreateSettingIfAbsent(key, secret)
	if err != nil {
		return "", fmt.Errorf("保存 Mihomo 密钥失败: %w", err)
	}
	if created {
		return secret, nil
	}
	settings, err = a.store.GetSettings()
	if err != nil {
		return "", fmt.Errorf("回读 Mihomo 密钥失败: %w", err)
	}
	if secret = strings.TrimSpace(settings[key]); secret == "" {
		return "", fmt.Errorf("Mihomo 密钥保存后仍不存在")
	}
	return secret, nil
}

func buildConfigFromProxies(proxies []Proxy, secret string) (string, error) {
	return buildConfigFromProxiesWithDNS(proxies, secret, "")
}

func parseCustomDNSUpstreams(raw string) ([]string, error) {
	var servers []string
	seen := make(map[string]bool)
	for _, line := range strings.FieldsFunc(raw, func(r rune) bool {
		return r == '\n' || r == ',' || r == ';'
	}) {
		server := strings.TrimSpace(line)
		if server == "" {
			continue
		}
		if len(servers) >= 8 {
			return nil, fmt.Errorf("自定义上游 DNS 最多允许 8 个")
		}
		u, err := url.Parse(server)
		if err != nil || (u.Scheme != "https" && u.Scheme != "tls") || u.Hostname() == "" ||
			u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return nil, fmt.Errorf("上游 DNS %q 无效：仅支持 https://DoH 或 tls://DoT 地址", server)
		}
		if u.Scheme == "tls" && u.Path != "" {
			return nil, fmt.Errorf("DoT 地址不能包含路径：%q", server)
		}
		if u.Scheme == "https" && u.Path == "" {
			u.Path = "/dns-query"
			server = u.String()
		}
		server += "#S5M_DNS_EGRESS"
		if !seen[server] {
			seen[server] = true
			servers = append(servers, server)
		}
	}
	return servers, nil
}

func buildConfigFromProxiesWithDNS(proxies []Proxy, secret, customDNS string) (string, error) {
	eligible := func(p Proxy) bool {
		return p.Enabled && p.Mode != "direct" && p.Mode != "reject"
	}
	endpointKey := func(p Proxy) string {
		return strings.ToLower(strings.TrimSpace(p.Type)) + "|" +
			strings.Trim(strings.TrimSpace(p.Server), "[]") + "|" +
			fmt.Sprint(p.Port)
	}

	var outs []proxyOut
	emittedNames := map[string]bool{}
	activeByEndpoint := map[string][]Proxy{}

	for _, p := range proxies {
		if !eligible(p) {
			continue
		}
		if emittedNames[p.Name] {
			return "", fmt.Errorf("代理名称重复：%q", p.Name)
		}
		emittedNames[p.Name] = true
		key := endpointKey(p)
		activeByEndpoint[key] = append(activeByEndpoint[key], p)

		ex := map[string]any{}
		for k, v := range p.Extra {
			switch k {
			case "name", "type", "server", "port":
				continue
			}
			ex[k] = v
		}
		outs = append(outs, proxyOut{
			Name: p.Name, Type: p.Type, Server: p.Server,
			Port: p.Port, Extra: ex,
		})
	}

	proxiesYAML := " []"
	if len(outs) > 0 {
		b, err := yaml.Marshal(outs)
		if err != nil {
			return "", err
		}
		proxiesYAML = "\n" + indent(string(b), "    ")
	}

	// Pin all DoH transports to a dedicated group. REJECT is always present
	// as a fail-closed choice; DIRECT is never included as a DNS fallback.
	dnsMembers := make([]string, 0, len(outs)+1)
	for _, p := range outs {
		if p.Name == dnsProxyGroupName {
			return "", fmt.Errorf("代理名称 %q 与保留的 DNS 出口组名称冲突", dnsProxyGroupName)
		}
		dnsMembers = append(dnsMembers, p.Name)
	}
	dnsMembers = append(dnsMembers, "REJECT")
	groupYAML, err := yaml.Marshal([]proxyGroupOut{{
		Name:    dnsProxyGroupName,
		Type:    "select",
		Proxies: dnsMembers,
	}})
	if err != nil {
		return "", err
	}
	proxyGroupsYAML := "\n" + indent(string(groupYAML), "    ")

	rules := []string{
		"DOMAIN-KEYWORD,221111cdn,REJECT",
		"DOMAIN-SUFFIX,221111cdn,REJECT",
		"DOMAIN-REGEX,^abc.*2222com,REJECT",
	}
	seenCIDR := map[string]string{}
	seenNetworks := make([]*net.IPNet, 0, len(proxies))

	for _, p := range proxies {
		if p.Mode == "direct" || p.Mode == "reject" {
			continue
		}

		target := ""
		if eligible(p) {
			target = p.Name
		} else if !p.Enabled {
			// 禁用记录只能作为映射元数据，不能成为实际出口。
			candidates := activeByEndpoint[endpointKey(p)]
			if len(candidates) == 1 {
				target = candidates[0].Name
			} else {
				continue
			}
		} else {
			continue
		}

		cidr := strings.TrimSpace(p.SourceCIDR)
		if cidr == "" {
			continue
		}

		_, network, parseErr := net.ParseCIDR(cidr)
		if parseErr != nil {
			return "", fmt.Errorf("代理 %q 的 SourceCIDR 无效 %q: %w", p.Name, cidr, parseErr)
		}
		ones, bits := network.Mask.Size()
		if ones == 0 && (bits == 32 || bits == 128) {
			continue
		}

		for _, previous := range seenNetworks {
			if previous.Contains(network.IP) || network.Contains(previous.IP) {
				return "", fmt.Errorf("客户端网段 %q 与 %q 重叠", network.String(), previous.String())
			}
		}
		seenNetworks = append(seenNetworks, network)
		canonical := network.String()
		if previous, exists := seenCIDR[canonical]; exists {
			return "", fmt.Errorf("客户端网段 %q 重复映射到 %q 和 %q", canonical, previous, target)
		}
		if !emittedNames[target] {
			return "", fmt.Errorf("客户端网段 %q 的目标代理 %q 未生成", canonical, target)
		}

		seenCIDR[canonical] = target
		rules = append(rules, fmt.Sprintf("SRC-IP-CIDR,%s,%s", canonical, target))
	}

	rules = append(rules, "MATCH,REJECT")
	rb, err := yaml.Marshal(rules)
	if err != nil {
		return "", err
	}
	rulesYAML := "\n" + indent(string(rb), "    ")

	if strings.TrimSpace(secret) == "" {
		return "", fmt.Errorf("Mihomo API 密钥不能为空")
	}
	dnsServers, err := parseCustomDNSUpstreams(customDNS)
	if err != nil {
		return "", err
	}
	if len(dnsServers) == 0 {
		dnsServers = []string{
			"https://dns.alidns.com/dns-query#S5M_DNS_EGRESS",
			"https://doh.pub/dns-query#S5M_DNS_EGRESS",
		}
	}
	fallbackServers := []string{
		"https://dns.cloudflare.com/dns-query#S5M_DNS_EGRESS",
		"https://dns.google/dns-query#S5M_DNS_EGRESS",
	}
	if len(dnsServers) > 0 && strings.TrimSpace(customDNS) != "" {
		fallbackServers = append([]string(nil), dnsServers...)
	}
	dnsYAML, err := yaml.Marshal(dnsServers)
	if err != nil {
		return "", err
	}
	fallbackYAML, err := yaml.Marshal(fallbackServers)
	if err != nil {
		return "", err
	}
	out := strings.Replace(baseTemplate, "__S5M_MIHOMO_SECRET__", secret, 1)
	out = strings.Replace(out, "__DNS_NAMESERVERS__", "\n"+indent(string(dnsYAML), "        "), 1)
	out = strings.Replace(out, "__DNS_FALLBACK__", "\n"+indent(string(fallbackYAML), "        "), 1)
	out = strings.Replace(out, "__PROXIES__", proxiesYAML, 1)
	out = strings.Replace(out, "__PROXY_GROUPS__", proxyGroupsYAML, 1)
	out = strings.Replace(out, "__RULES__", rulesYAML, 1)
	return out, nil
}

// writeAtomicFile replaces path only after the complete file has been written and synced.
func writeAtomicFile(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".s5m-config-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}

func (a *App) validateMihomoCandidate(configDir, candidate string) error {
	if a.cfg.validateConfig != nil {
		return a.cfg.validateConfig(configDir, candidate)
	}
	check := exec.Command("/opt/mihomo/mihomo", "-t", "-d", configDir, "-f", candidate)
	if output, err := check.CombinedOutput(); err != nil {
		return fmt.Errorf("Mihomo 配置校验失败: %w; 输出: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (a *App) reloadPublishedConfig() error {
	if a.cfg.reloadConfig != nil {
		return a.cfg.reloadConfig()
	}
	return a.ReloadMihomo()
}

func (a *App) recordVersionFailure(cv *ConfigVersion, status string, cause error) error {
	cv.Status = status
	if err := a.store.UpdateVersionStatus(cv.Version, status); err != nil {
		return fmt.Errorf("%w; additionally failed to persist config version status %q: %v", cause, status, err)
	}
	return cause
}

func (a *App) Publish() (*ConfigVersion, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	yml, err := a.BuildConfig()
	if err != nil {
		return nil, err
	}

	var chk any
	if err := yaml.Unmarshal([]byte(yml), &chk); err != nil {
		return nil, fmt.Errorf("YAML 语法错误: %w", err)
	}

	configDir := filepath.Dir(a.cfg.ConfigPath)
	if err := os.MkdirAll(a.cfg.BackupDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建备份目录失败: %w", err)
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建配置目录失败: %w", err)
	}

	candidateFile, err := os.CreateTemp(configDir, ".s5m-publish-candidate-*")
	if err != nil {
		return nil, fmt.Errorf("创建候选配置失败: %w", err)
	}
	candidate := candidateFile.Name()
	defer os.Remove(candidate)
	if err := candidateFile.Chmod(0o600); err != nil {
		_ = candidateFile.Close()
		return nil, fmt.Errorf("设置候选配置权限失败: %w", err)
	}
	if _, err := candidateFile.Write([]byte(yml)); err != nil {
		_ = candidateFile.Close()
		return nil, fmt.Errorf("写入候选配置失败: %w", err)
	}
	if err := candidateFile.Sync(); err != nil {
		_ = candidateFile.Close()
		return nil, fmt.Errorf("同步候选配置失败: %w", err)
	}
	if err := candidateFile.Close(); err != nil {
		return nil, fmt.Errorf("关闭候选配置失败: %w", err)
	}

	if err := a.validateMihomoCandidate(configDir, candidate); err != nil {
		return nil, fmt.Errorf("Mihomo 候选配置校验失败: %w", err)
	}

	v, err := a.store.NextVersion()
	if err != nil {
		return nil, fmt.Errorf("获取配置版本失败: %w", err)
	}

	oldConfig, readErr := os.ReadFile(a.cfg.ConfigPath)
	if readErr != nil && !os.IsNotExist(readErr) {
		return nil, fmt.Errorf("读取当前配置失败: %w", readErr)
	}
	hadOld := readErr == nil

	if hadOld {
		backupPath := filepath.Join(a.cfg.BackupDir, time.Now().Format("20060102-150405.000000")+".yaml")
		if err := writeAtomicFile(backupPath, oldConfig, 0o600); err != nil {
			return nil, fmt.Errorf("备份当前配置失败，未发布: %w", err)
		}
	}

	sum := sha256.Sum256([]byte(yml))
	sha := hex.EncodeToString(sum[:])

	restoreOld := func() error {
		if !hadOld {
			return os.Remove(a.cfg.ConfigPath)
		}
		return writeAtomicFile(a.cfg.ConfigPath, oldConfig, 0o600)
	}

	if err := os.Rename(candidate, a.cfg.ConfigPath); err != nil {
		return nil, fmt.Errorf("替换配置文件失败: %w", err)
	}

	if err := a.store.InsertVersion(v, sha, yml, "published"); err != nil {
		if restoreErr := restoreOld(); restoreErr != nil {
			return nil, fmt.Errorf("记录版本失败: %v；恢复旧配置也失败: %w", err, restoreErr)
		}
		return nil, fmt.Errorf("记录配置版本失败，已恢复旧配置: %w", err)
	}

	cv := &ConfigVersion{Version: v, SHA256: sha, Status: "published"}
	if err := a.reloadPublishedConfig(); err != nil {
		if restoreErr := restoreOld(); restoreErr != nil {
			return cv, a.recordVersionFailure(cv, "published_reload_failed_restore_failed",
				fmt.Errorf("新配置重载失败: %v；恢复旧配置失败: %w", err, restoreErr))
		}
		if hadOld {
			if reloadOldErr := a.reloadPublishedConfig(); reloadOldErr != nil {
				return cv, a.recordVersionFailure(cv, "published_reload_failed_old_reload_failed",
					fmt.Errorf("新配置重载失败: %v；旧配置已恢复文件，但重载旧配置也失败: %w", err, reloadOldErr))
			}
		}
		return cv, a.recordVersionFailure(cv, "published_reload_failed_rolled_back",
			fmt.Errorf("新配置重载失败，已恢复旧配置: %w", err))
	}

	return cv, nil
}

func (a *App) Rollback(version int) (*ConfigVersion, error) {
	a.configMu.Lock()
	defer a.configMu.Unlock()
	yml, err := a.store.VersionYAML(version)
	if err != nil {
		return nil, fmt.Errorf("版本不存在: %w", err)
	}

	var chk any
	if err := yaml.Unmarshal([]byte(yml), &chk); err != nil {
		return nil, fmt.Errorf("历史 YAML 损坏: %w", err)
	}

	configDir := filepath.Dir(a.cfg.ConfigPath)
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建配置目录失败: %w", err)
	}
	if err := os.MkdirAll(a.cfg.BackupDir, 0o700); err != nil {
		return nil, fmt.Errorf("创建备份目录失败，未回滚: %w", err)
	}

	candidateFile, err := os.CreateTemp(configDir, ".s5m-rollback-candidate-*")
	if err != nil {
		return nil, fmt.Errorf("创建回滚候选配置失败，未回滚: %w", err)
	}
	candidate := candidateFile.Name()
	defer os.Remove(candidate)
	if err := candidateFile.Chmod(0o600); err != nil {
		_ = candidateFile.Close()
		return nil, fmt.Errorf("设置回滚候选权限失败: %w", err)
	}
	if _, err := candidateFile.Write([]byte(yml)); err != nil {
		_ = candidateFile.Close()
		return nil, fmt.Errorf("写入回滚候选配置失败: %w", err)
	}
	if err := candidateFile.Sync(); err != nil {
		_ = candidateFile.Close()
		return nil, fmt.Errorf("同步回滚候选配置失败: %w", err)
	}
	if err := candidateFile.Close(); err != nil {
		return nil, fmt.Errorf("关闭回滚候选配置失败: %w", err)
	}

	if err := a.validateMihomoCandidate(configDir, candidate); err != nil {
		return nil, fmt.Errorf("历史配置未通过 Mihomo 校验，未回滚: %w", err)
	}

	oldConfig, readErr := os.ReadFile(a.cfg.ConfigPath)
	if readErr != nil && !os.IsNotExist(readErr) {
		return nil, fmt.Errorf("读取当前配置失败，未回滚: %w", readErr)
	}
	hadOld := readErr == nil

	if hadOld {
		backupPath := filepath.Join(a.cfg.BackupDir,
			"before-rollback-"+time.Now().Format("20060102-150405.000000")+".yaml")
		if err := writeAtomicFile(backupPath, oldConfig, 0o600); err != nil {
			return nil, fmt.Errorf("备份当前配置失败，未回滚: %w", err)
		}
	}

	sum := sha256.Sum256([]byte(yml))
	cv := &ConfigVersion{
		Version: version,
		SHA256:  hex.EncodeToString(sum[:]),
		Status:  "rollback_failed",
	}

	if err := writeAtomicFile(a.cfg.ConfigPath, []byte(yml), 0o600); err != nil {
		return cv, fmt.Errorf("原子替换配置失败: %w", err)
	}

	if err := a.reloadPublishedConfig(); err != nil {
		if !hadOld {
			_ = os.Remove(a.cfg.ConfigPath)
			return cv, a.recordVersionFailure(cv, "rollback_failed_no_previous_config",
				fmt.Errorf("历史配置重载失败，原先不存在配置文件，已移除回滚文件: %w", err))
		}

		if restoreErr := writeAtomicFile(a.cfg.ConfigPath, oldConfig, 0o600); restoreErr != nil {
			return cv, a.recordVersionFailure(cv, "rollback_failed_restore_failed",
				fmt.Errorf("历史配置重载失败: %v；恢复原配置失败: %w", err, restoreErr))
		}

		if reloadErr := a.reloadPublishedConfig(); reloadErr != nil {
			return cv, a.recordVersionFailure(cv, "rollback_failed_old_reload_failed",
				fmt.Errorf("历史配置重载失败: %v；原配置文件已恢复，但重新加载也失败: %w", err, reloadErr))
		}

		return cv, a.recordVersionFailure(cv, "rollback_failed_restored",
			fmt.Errorf("回滚失败，已恢复原配置并重新加载: %w", err))
	}

	cv.Status = "rolled_back"
	if err := a.store.UpdateVersionStatus(version, cv.Status); err != nil {
		return cv, fmt.Errorf("回滚已完成，但记录版本状态失败: %w", err)
	}
	return cv, nil
}
