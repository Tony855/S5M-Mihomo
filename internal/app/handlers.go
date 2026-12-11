package app

import (
	"bytes"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
	"gopkg.in/yaml.v3"
)

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	slog.Error("API 报错", "code", code, "msg", msg)
	writeJSON(w, code, map[string]string{"error": msg})
}

const maxJSONRequestBody = 2 << 20

func decode(r *http.Request, v any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxJSONRequestBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxJSONRequestBody {
		return fmt.Errorf("请求体超过 2 MiB 限制")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		if err == nil {
			return fmt.Errorf("请求体包含多个 JSON 值")
		}
		return err
	}
	return nil
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	ip := loginIP(r, a.cfg.TrustedProxyCIDRs)
	if !loginAllowed(ip, time.Now()) {
		w.Header().Set("Retry-After", "600")
		writeErr(w, http.StatusTooManyRequests, "登录失败次数过多，请 10 分钟后重试")
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "参数错误")
		return
	}
	u, err := a.store.UserByUsername(in.Username)
	if err != nil || u == nil || !u.Enabled || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)) != nil {
		recordLoginFailure(ip, time.Now())
		writeErr(w, http.StatusUnauthorized, "账号或密码错误")
		return
	}
	if strings.ToLower(strings.TrimSpace(u.Role)) != "admin" {
		recordLoginFailure(ip, time.Now())
		writeErr(w, http.StatusUnauthorized, "账号或密码错误")
		return
	}
	clearLoginFailures(ip)
	tok, err := a.signToken(u)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "登录凭证生成失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": tok, "user": u})
}

func (a *App) handleMe(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, currentUser(r)) }

func (a *App) handlePassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Old string `json:"old"`
		New string `json:"new"`
	}

	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "参数错误")
		return
	}
	if len(in.New) < minAdminPasswordLength {
		writeErr(w, http.StatusBadRequest, "新密码至少 12 位")
		return
	}

	cu := currentUser(r)
	if cu == nil {
		writeErr(w, http.StatusUnauthorized, "未登录")
		return
	}

	u, err := a.store.UserByUsername(cu.Username)
	if err != nil || u == nil || !u.Enabled {
		writeErr(w, http.StatusUnauthorized, "账号不存在或已禁用，请重新登录")
		return
	}

	if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Old)) != nil {
		writeErr(w, http.StatusUnauthorized, "原密码错误")
		return
	}

	h, err := bcrypt.GenerateFromPassword([]byte(in.New), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "密码处理失败")
		return
	}

	if err := a.store.UpdatePassword(u.ID, string(h)); err != nil {
		writeErr(w, http.StatusInternalServerError, "密码保存失败")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"message": "密码已更新"})
}

func isInternalSettingKey(key string) bool {
	return strings.HasPrefix(key, "mihomo_secret_") || key == "jwt_secret" || key == "sub_token"
}

func isPublicSettingKey(key string) bool {
	switch key {
	case "tun_enable", "custom_dns_upstreams":
		return true
	default:
		return false
	}
}

func (a *App) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := a.store.GetSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取设置失败")
		return
	}
	// Do not return credentials, queued commands, or runtime telemetry through the
	// generic settings endpoint. The local Mihomo API secret is never exposed through this endpoint.
	publicSettings := make(map[string]string, len(settings))
	for key, value := range settings {
		if isPublicSettingKey(key) {
			publicSettings[key] = value
		}
	}
	writeJSON(w, http.StatusOK, publicSettings)
}

func (a *App) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var in map[string]string
	if err := decode(r, &in); err != nil || in == nil {
		writeErr(w, http.StatusBadRequest, "参数错误")
		return
	}
	for key, value := range in {
		if isInternalSettingKey(key) {
			writeErr(w, http.StatusBadRequest, "禁止通过通用设置接口修改内部密钥字段")
			return
		}
		if !isPublicSettingKey(key) {
			writeErr(w, http.StatusBadRequest, "不支持的设置项")
			return
		}
		if key == "tun_enable" && value != "true" && value != "false" {
			writeErr(w, http.StatusBadRequest, "tun_enable 必须是 true 或 false")
			return
		}
		if key == "custom_dns_upstreams" {
			if _, err := parseCustomDNSUpstreams(value); err != nil {
				writeErr(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	}
	if err := a.store.UpdateSettings(in); err != nil {
		writeErr(w, http.StatusInternalServerError, "设置保存失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "设置已保存"})
}

func (a *App) handleListProxies(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListProxies()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取代理列表失败")
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func isSupportedProxyType(proxyType string) bool {
	switch proxyType {
	case "socks5", "http", "ss", "vmess", "trojan":
		return true
	default:
		return false
	}
}

func (a *App) validateProxy(p *Proxy) string {
	p.Name = strings.TrimSpace(p.Name)
	p.Mode = strings.TrimSpace(p.Mode)
	p.Type = strings.TrimSpace(p.Type)
	p.Server = strings.TrimSpace(p.Server)
	if p.Name == "" {
		return "名称不能为空"
	}
	if len(p.Name) > 128 {
		return "名称不能超过 128 个字符"
	}
	if p.Mode == "" {
		p.Mode = "proxy"
	}
	switch p.Mode {
	case "proxy", "china", "game":
		if !isSupportedProxyType(p.Type) {
			return "代理类型不受支持"
		}
		if p.Server == "" || p.Port < 1 || p.Port > 65535 {
			return "代理必须填写有效服务器和 1-65535 范围内的端口"
		}
		if strings.ContainsAny(p.Server, " \t\r\n") {
			return "服务器地址不能包含空白字符"
		}
	case "direct", "reject":
	default:
		return "代理模式无效"
	}
	if p.SourceCIDR == "" {
		p.SourceCIDR = "0.0.0.0/0"
	}
	if _, _, err := net.ParseCIDR(p.SourceCIDR); err != nil {
		return "源 IP 必须是合法 CIDR"
	}
	return ""
}

func (a *App) handleCreateProxy(w http.ResponseWriter, r *http.Request) {
	var p Proxy
	if err := decode(r, &p); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	if msg := a.validateProxy(&p); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if p.Extra == nil {
		p.Extra = map[string]any{}
	}
	if err := a.store.CreateProxy(&p); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	writeJSON(w, 200, p)
}

func (a *App) handleUpdateProxy(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.PathValue("id"))
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "代理 ID 无效")
		return
	}
	var p Proxy
	if err := decode(r, &p); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	p.ID = id
	if msg := a.validateProxy(&p); msg != "" {
		writeErr(w, 400, msg)
		return
	}
	if p.Extra == nil {
		p.Extra = map[string]any{}
	}
	if err := a.store.UpdateProxy(&p); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "代理不存在")
			return
		}
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, 200, p)
}

func (a *App) handleDeleteProxy(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(r.PathValue("id"))
	id, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "代理 ID 无效")
		return
	}

	if err := a.store.DeleteProxy(id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "代理不存在")
			return
		}
		writeErr(w, http.StatusInternalServerError, "删除代理失败")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"message": "已删除"})
}

func (a *App) handlePreview(w http.ResponseWriter, r *http.Request) {
	yml, err := a.BuildConfig()
	if err != nil {
		writeErr(w, 500, "生成配置失败: "+err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"yaml": yml})
}
func (a *App) handlePublish(w http.ResponseWriter, r *http.Request) {
	if err := a.Publish(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "发布成功"})
}

func (a *App) handleOverview(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListProxies()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取代理概览失败")
		return
	}

	enabled := 0
	for _, p := range list {
		if p.Enabled {
			enabled++
		}
	}

	// Kernel status and proxy inventory remain available even when monitoring fails.
	mihomo := a.MihomoInfo()
	var downloadTotal *uint64
	var uploadTotal *uint64
	var connections *[]any
	monitorError := ""

	resp, err := a.mihomoReq(http.MethodGet, "/connections", nil)
	if err != nil {
		monitorError = "Mihomo 流量监控暂时不可用"
	} else {
		defer resp.Body.Close()
		if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
			monitorError = fmt.Sprintf("Mihomo connections API 返回 HTTP %d", resp.StatusCode)
		} else {
			raw, readErr := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
			if readErr != nil {
				monitorError = "读取 Mihomo 流量监控响应失败"
			} else if len(raw) > 1<<20 {
				monitorError = "Mihomo 流量监控响应超过 1 MiB 限制"
			} else {
				var data struct {
					DownloadTotal *uint64 `json:"downloadTotal"`
					UploadTotal   *uint64 `json:"uploadTotal"`
					Connections   *[]any  `json:"connections"`
				}
				dec := json.NewDecoder(bytes.NewReader(raw))
				if decodeErr := dec.Decode(&data); decodeErr != nil {
					monitorError = "Mihomo 流量监控返回无效 JSON"
				} else if data.DownloadTotal == nil || data.UploadTotal == nil || data.Connections == nil {
					monitorError = "Mihomo 流量监控响应缺少必要字段"
				} else if trailingErr := dec.Decode(new(any)); trailingErr != io.EOF {
					monitorError = "Mihomo 流量监控响应包含多余 JSON 数据"
				} else {
					downloadTotal = data.DownloadTotal
					uploadTotal = data.UploadTotal
					connections = data.Connections
				}
			}
		}
	}

	if connections == nil && monitorError == "" {
		empty := []any{}
		connections = &empty
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"mihomo":        mihomo,
		"total":         len(list),
		"enabled":       enabled,
		"proxy_total":   len(list),
		"proxy_enabled": enabled,
		"downloadTotal": downloadTotal,
		"uploadTotal":   uploadTotal,
		"connections":   connections,
		"monitor_error": monitorError,
	})
}

func (a *App) handleMonitorTraffic(w http.ResponseWriter, r *http.Request) {
	resp, err := a.mihomoReq(http.MethodGet, "/connections", nil)
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "Mihomo 流量监控暂时不可用")
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		writeErr(w, http.StatusBadGateway, fmt.Sprintf("Mihomo connections API 返回 HTTP %d", resp.StatusCode))
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil {
		writeErr(w, http.StatusBadGateway, "读取 Mihomo 流量监控响应失败")
		return
	}
	if len(raw) > 1<<20 {
		writeErr(w, http.StatusBadGateway, "Mihomo 流量监控响应超过 1 MiB 限制")
		return
	}
	var data struct {
		DownloadTotal *uint64 `json:"downloadTotal"`
		UploadTotal   *uint64 `json:"uploadTotal"`
		Connections   *[]any  `json:"connections"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&data); err != nil {
		writeErr(w, http.StatusBadGateway, "Mihomo 流量监控返回无效 JSON")
		return
	}
	if data.DownloadTotal == nil || data.UploadTotal == nil || data.Connections == nil {
		writeErr(w, http.StatusBadGateway, "Mihomo 流量监控响应缺少必要字段")
		return
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		writeErr(w, http.StatusBadGateway, "Mihomo 流量监控响应包含多余 JSON 数据")
		return
	}

	now := time.Now()
	state := a.cfg.trafficState
	if state == nil {
		state = &trafficState{}
		a.cfg.trafficState = state
	}
	state.mu.Lock()
	upSpeed, downSpeed := uint64(0), uint64(0)
	if !state.lastAt.IsZero() {
		diff := now.Sub(state.lastAt).Seconds()
		if diff > 0 {
			if *data.UploadTotal >= state.lastUp {
				upSpeed = uint64(float64(*data.UploadTotal-state.lastUp) / diff)
			}
			if *data.DownloadTotal >= state.lastDown {
				downSpeed = uint64(float64(*data.DownloadTotal-state.lastDown) / diff)
			}
		}
	}
	state.lastUp, state.lastDown, state.lastAt = *data.UploadTotal, *data.DownloadTotal, now
	state.mu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{"up": upSpeed, "down": downSpeed, "conns": len(*data.Connections)})
}

func (a *App) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]string{
		"source":    "s5m-process",
		"retention": "最近 100 行；内存环形缓冲区，进程重启后清空",
		"logs":      RecentLogs(100),
	})
}

func (a *App) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	snapshot, err := createSQLiteSnapshot(a.store, a.cfg.BackupDir, "download")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "创建一致性数据库备份失败")
		return
	}
	defer os.Remove(snapshot)
	w.Header().Set("Content-Disposition", "attachment; filename=s5m_backup.db")
	http.ServeFile(w, r, snapshot)
}

func (a *App) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.GetSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取订阅设置失败")
		return
	}
	w.Header().Set("Cache-Control", "no-store, no-cache, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Referrer-Policy", "no-referrer")
	providedToken := r.URL.Query().Get("token")
	if !validSubscriptionToken(s["sub_token"], providedToken) {
		writeErr(w, http.StatusForbidden, "无效 token")
		return
	}
	proxies, err := a.store.ListProxies()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取订阅代理失败")
		return
	}
	b, err := buildSubscriptionConfig(proxies)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "生成订阅配置失败")
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Write(b)
}

func (a *App) handleRotateSubscriptionToken(w http.ResponseWriter, r *http.Request) {
	token, err := randomHex(32)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "生成订阅密钥失败")
		return
	}
	if err := a.store.UpdateSettings(map[string]string{"sub_token": token}); err != nil {
		writeErr(w, http.StatusInternalServerError, "保存订阅密钥失败")
		return
	}
	// The raw token is returned only in this rotation response; generic settings
	// reads never expose it. Rotating immediately invalidates the previous URL.
	writeJSON(w, http.StatusOK, map[string]string{
		"subscription_path": "/api/v1/subscribe?token=" + token,
		"message":           "订阅密钥已轮换，旧订阅链接立即失效；请妥善保存新链接",
	})
}

func validSubscriptionToken(expected, provided string) bool {
	if expected == "" || provided == "" || len(expected) != len(provided) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(expected), []byte(provided)) == 1
}

func buildSubscriptionConfig(proxies []Proxy) ([]byte, error) {
	var outs []proxyOut
	var names []string
	for _, p := range proxies {
		if !p.Enabled || p.Mode == "direct" || p.Mode == "reject" {
			continue
		}
		ex := map[string]any{}
		for k, v := range p.Extra {
			switch k {
			case "name", "type", "server", "port":
				continue
			}
			ex[k] = v
		}
		outs = append(outs, proxyOut{Name: p.Name, Type: p.Type, Server: p.Server, Port: p.Port, Extra: ex})
		names = append(names, p.Name)
	}

	config := map[string]any{"proxies": outs}
	if len(names) == 0 {
		config["rules"] = []string{"MATCH,REJECT"}
	} else {
		config["proxy-groups"] = []map[string]any{{
			"name": "PROXY", "type": "select", "proxies": names,
		}}
		config["rules"] = []string{"MATCH,PROXY"}
	}
	return yaml.Marshal(config)
}

func parseProxyLine(line string) (*Proxy, error) {
	p := &Proxy{Mode: "proxy", SourceCIDR: "0.0.0.0/0", Enabled: true, Extra: map[string]any{}}
	if idx := strings.Index(line, "#"); idx != -1 {
		p.Name = strings.TrimSpace(line[idx+1:])
		line = strings.TrimSpace(line[:idx])
	}
	schemeIdx := strings.Index(line, "://")
	if schemeIdx == -1 {
		// Also accept the documented admin UI format: name type server port.
		parts := strings.Fields(line)
		if len(parts) != 4 {
			return nil, fmt.Errorf("格式应为 name type server port 或 protocol://server:port")
		}
		port, err := strconv.Atoi(parts[3])
		if err != nil {
			return nil, fmt.Errorf("端口无效")
		}
		p.Name, p.Type, p.Server, p.Port = parts[0], parts[1], parts[2], port
		return p, nil
	}
	p.Type = strings.TrimSpace(line[:schemeIdx])
	line = line[schemeIdx+3:]
	var hostport string
	if atIdx := strings.LastIndex(line, "@"); atIdx != -1 {
		auth, hostp := line[:atIdx], line[atIdx+1:]
		hostport = hostp
		if auth != ":" && auth != "" {
			parts := strings.SplitN(auth, ":", 2)
			if len(parts) > 0 && parts[0] != "" {
				p.Extra["username"] = parts[0]
			}
			if len(parts) > 1 {
				p.Extra["password"] = parts[1]
			}
		}
	} else {
		hostport = line
	}
	host, portStr, err := net.SplitHostPort(hostport)
	if err != nil {
		return nil, fmt.Errorf("服务器地址或端口无效: %w", err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return nil, fmt.Errorf("端口必须在 1-65535 范围内")
	}
	p.Server, p.Port = host, port
	if p.Name == "" {
		p.Name = fmt.Sprintf("%s-%s:%d", p.Type, p.Server, p.Port)
	}
	if p.Type == "vless" || p.Type == "vmess" || p.Type == "trojan" || p.Type == "socks5" {
		p.Extra["udp"] = true
	}
	return p, nil
}

// proxyImportName keeps generated names within the validation byte limit,
// truncating only at UTF-8 rune boundaries.
func proxyImportName(base string, suffix int) string {
	if suffix <= 1 {
		return base
	}
	tail := fmt.Sprintf("-%d", suffix)
	maxBaseBytes := 128 - len(tail)
	if maxBaseBytes <= 0 {
		return ""
	}
	var b strings.Builder
	for _, r := range base {
		if b.Len()+utf8.RuneLen(r) > maxBaseBytes {
			break
		}
		b.WriteRune(r)
	}
	return b.String() + tail
}

func (a *App) handleImportProxies(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var in struct {
		Content string  `json:"content"`
		Proxies []Proxy `json:"proxies"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "参数错误或导入内容超过 1 MiB")
		return
	}
	if len(in.Proxies) > 500 {
		writeErr(w, http.StatusBadRequest, "单次最多导入 500 个代理")
		return
	}

	items := in.Proxies
	if len(items) == 0 {
		if strings.TrimSpace(in.Content) == "" {
			writeErr(w, http.StatusBadRequest, "导入内容不能为空")
			return
		}
		lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(in.Content), "\r\n", "\n"), "\n")
		if len(lines) > 500 {
			writeErr(w, http.StatusBadRequest, "单次最多导入 500 个代理")
			return
		}
		for _, line := range lines {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "//") {
				continue
			}
			p, err := parseProxyLine(line)
			if err != nil {
				items = append(items, Proxy{Name: "", Mode: "invalid", Extra: map[string]any{"parse_error": err.Error()}})
				continue
			}
			items = append(items, *p)
		}
	}
	if len(items) == 0 {
		writeErr(w, http.StatusBadRequest, "没有可导入的代理记录")
		return
	}

	successCount := 0
	var failReasons []string
	for i := range items {
		p := items[i]
		if err := a.validateProxy(&p); err != "" {
			failReasons = append(failReasons, fmt.Sprintf("第 %d 条失败：%s", i+1, err))
			continue
		}
		if p.Extra == nil {
			p.Extra = map[string]any{}
		}
		baseName := p.Name
		inserted := false
		var insertErr error
		for suffix := 1; suffix <= 501; suffix++ {
			p.Name = baseName
			if suffix > 1 {
				p.Name = proxyImportName(baseName, suffix)
			}
			created, err := a.store.CreateProxyIfNameAvailable(&p)
			if err != nil {
				insertErr = err
				break
			}
			if created {
				inserted = true
				break
			}
		}
		if !inserted {
			if insertErr != nil {
				failReasons = append(failReasons, fmt.Sprintf("第 %d 条保存失败：%v", i+1, insertErr))
			} else {
				failReasons = append(failReasons, fmt.Sprintf("第 %d 条失败：无法分配不重复的代理名称", i+1))
			}
			continue
		}
		successCount++
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": successCount,
		"fail":    len(failReasons),
		"message": strings.Join(failReasons, "; "),
	})
}

// Save the local Mihomo configuration draft.
func (a *App) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConfigYaml string `json:"config_yaml"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "参数错误")
		return
	}
	err := a.store.UpdateSettings(map[string]string{"config_yaml": in.ConfigYaml})
	if err != nil {
		writeErr(w, 500, "保存配置失败")
		return
	}
	writeJSON(w, 200, map[string]string{"message": "配置草稿已保存"})
}
