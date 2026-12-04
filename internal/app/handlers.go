package app

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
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

func decode(r *http.Request, v any) error { return json.NewDecoder(r.Body).Decode(v) }

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	u, err := a.store.UserByUsername(in.Username)
	if err != nil || !u.Enabled || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(in.Password)) != nil {
		writeErr(w, 401, "账号或密码错误")
		return
	}
	tok, _ := a.signToken(u)
	writeJSON(w, 200, map[string]any{"token": tok, "user": u})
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
	if len(in.New) < 6 {
		writeErr(w, http.StatusBadRequest, "新密码至少 6 位")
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

func isInternalSettingKey(key string) bool { return strings.HasPrefix(key, "mihomo_secret_") || key == "jwt_secret" }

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
		if !isInternalSettingKey(key) {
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
	for key := range in {
		if isInternalSettingKey(key) {
			writeErr(w, http.StatusBadRequest, "禁止通过通用设置接口修改内部密钥字段")
			return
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

func (a *App) validateProxy(p *Proxy) string {
	if p.Name == "" {
		return "名称不能为空"
	}
	if p.Mode == "" {
		p.Mode = "proxy"
	}
	if p.Mode == "proxy" || p.Mode == "china" || p.Mode == "game" {
		if p.Type == "" || p.Server == "" || p.Port <= 0 {
			return "代理必须填写类型、服务器和端口"
		}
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
		writeErr(w, 409, err.Error())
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
	cv, err := a.Publish()
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": err.Error(), "version": cv})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "发布成功", "version": cv})
}
func (a *App) handleVersions(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListVersions(30)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取配置版本失败")
		return
	}
	writeJSON(w, http.StatusOK, list)
}
func (a *App) handleRollback(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Version int `json:"version"`
	}
	if err := decode(r, &in); err != nil || in.Version <= 0 {
		writeErr(w, 400, "无效")
		return
	}
	cv, err := a.Rollback(in.Version)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "message": err.Error(), "version": cv})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "message": "回滚成功", "version": cv})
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

	// 先获取内核状态；内核异常时仍返回仪表盘数据。
	mihomo := a.MihomoInfo()

	var downloadTotal uint64
	var uploadTotal uint64
	var connections []any

	resp, monitorErr := a.mihomoReq(http.MethodGet, "/connections", nil)
	if monitorErr == nil {
		defer resp.Body.Close()
		if resp.StatusCode < 300 {
			var data struct {
				DownloadTotal uint64 `json:"downloadTotal"`
				UploadTotal   uint64 `json:"uploadTotal"`
				Connections   []any  `json:"connections"`
			}
			if json.NewDecoder(resp.Body).Decode(&data) == nil {
				downloadTotal = data.DownloadTotal
				uploadTotal = data.UploadTotal
				connections = data.Connections
			}
		}
	}

	if connections == nil {
		connections = []any{}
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
	})
}

var lastUp, lastDown uint64
var lastTime time.Time

func (a *App) handleMonitorTraffic(w http.ResponseWriter, r *http.Request) {
	resp, err := a.mihomoReq(http.MethodGet, "/connections", nil)
	if err != nil {
		writeJSON(w, 200, map[string]any{"up": 0, "down": 0, "conns": 0})
		return
	}
	defer resp.Body.Close()
	var data struct {
		DownloadTotal uint64 `json:"downloadTotal"`
		UploadTotal   uint64 `json:"uploadTotal"`
		Connections   []any  `json:"connections"`
	}
	json.NewDecoder(resp.Body).Decode(&data)
	now := time.Now()
	upSpeed, downSpeed := uint64(0), uint64(0)
	if !lastTime.IsZero() {
		diff := now.Sub(lastTime).Seconds()
		if diff > 0 {
			if data.UploadTotal >= lastUp {
				upSpeed = uint64(float64(data.UploadTotal-lastUp) / diff)
			}
			if data.DownloadTotal >= lastDown {
				downSpeed = uint64(float64(data.DownloadTotal-lastDown) / diff)
			}
		}
	}
	lastUp, lastDown, lastTime = data.UploadTotal, data.DownloadTotal, now
	writeJSON(w, 200, map[string]any{"up": upSpeed, "down": downSpeed, "conns": len(data.Connections)})
}



func (a *App) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	cmd := exec.Command("journalctl", "-u", "s5m-next", "-n", "100", "--no-pager", "-o", "short-iso")
	output, _ := cmd.CombinedOutput()
	lines := strings.Split(string(output), "\n")
	var result []string
	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			continue
		}
		line = regexp.MustCompile(`\s+[a-zA-Z0-9.-]+\.bytevirt\.com\s+`).ReplaceAllString(line, " ")
		line = strings.ReplaceAll(line, " systemd[1]: ", " ")
		line = strings.ReplaceAll(line, "s5m-next.service:", "S5M:")
		line = regexp.MustCompile(`time=\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z?\s*`).ReplaceAllString(line, "")
		if len(line) >= 25 && line[10] == 'T' {
			line = strings.Replace(line[:19], "T", " ", 1) + " " + strings.TrimSpace(line[25:])
		}
		result = append(result, line)
	}
	writeJSON(w, 200, map[string]string{"logs": strings.Join(result, "\n")})
}

func (a *App) handleDownloadBackup(w http.ResponseWriter, r *http.Request) {
	t, err := jwt.Parse(r.URL.Query().Get("token"), func(t *jwt.Token) (any, error) { return a.jwtKey, nil }, jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !t.Valid {
		writeErr(w, 401, "登录已失效")
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename=s5m_backup.db")
	http.ServeFile(w, r, a.cfg.DBPath)
}

func (a *App) handleRestoreBackup(w http.ResponseWriter, r *http.Request) {
	file, _, err := r.FormFile("file")
	if err != nil {
		writeErr(w, 400, "上传失败")
		return
	}
	defer file.Close()
	tmp := "/tmp/restore.db"
	out, _ := os.Create(tmp)
	defer out.Close()
	io.Copy(out, file)
	a.store.db.Close()
	os.Rename(tmp, a.cfg.DBPath)
	writeJSON(w, 200, map[string]string{"message": "已覆盖，请重启面板"})
}

func (a *App) handleSubscribe(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.GetSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取订阅设置失败")
		return
	}
	if s["sub_token"] == "" || r.URL.Query().Get("token") != s["sub_token"] {
		writeErr(w, 403, "无效 token")
		return
	}
	proxies, err := a.store.ListProxies()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "读取订阅代理失败")
		return
	}
	var outs []proxyOut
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
	}
	b, _ := yaml.Marshal(map[string]any{"proxies": outs, "rules": []string{"MATCH,DIRECT"}})
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	w.Write(b)
}

func parseProxyLine(line string) (*Proxy, error) {
	p := &Proxy{Mode: "proxy", SourceCIDR: "0.0.0.0/0", Enabled: true, Extra: map[string]any{}}
	if idx := strings.Index(line, "#"); idx != -1 {
		p.Name = line[idx+1:]
		line = line[:idx]
	}
	schemeIdx := strings.Index(line, "://")
	if schemeIdx == -1 {
		return nil, fmt.Errorf("缺协议")
	}
	p.Type = line[:schemeIdx]
	line = line[schemeIdx+3:]
	var hostport string
	if atIdx := strings.LastIndex(line, "@"); atIdx != -1 {
		auth, hostp := line[:atIdx], line[atIdx+1:]
		hostport = hostp
		if auth != ":" && auth != "" {
			parts := strings.SplitN(auth, ":", 2)
			if len(parts) > 0 {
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
		if lc := strings.LastIndex(hostport, ":"); lc != -1 {
			host, portStr = hostport[:lc], hostport[lc+1:]
		} else {
			return nil, err
		}
	}
	p.Server = host
	p.Port, _ = strconv.Atoi(portStr)
	if p.Name == "" {
		p.Name = fmt.Sprintf("%s-%s:%d", p.Type, p.Server, p.Port)
	}
	if p.Type == "vless" || p.Type == "vmess" || p.Type == "trojan" || p.Type == "socks5" {
		p.Extra["udp"] = true
	}
	return p, nil
}

func (a *App) handleImportProxies(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Content string `json:"content"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	successCount := 0
	var failReasons []string
	lines := strings.Split(strings.ReplaceAll(strings.TrimSpace(in.Content), "\r\n", "\n"), "\n")
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") {
			continue
		}
		p, err := parseProxyLine(line)
		if err != nil {
			failReasons = append(failReasons, fmt.Sprintf("第 %d 行失败", i+1))
			continue
		}
		if err := a.store.CreateProxy(p); err != nil {
			p.Name = p.Name + "-" + strconv.FormatInt(time.Now().UnixNano(), 36)
			if err := a.store.CreateProxy(p); err != nil {
				failReasons = append(failReasons, fmt.Sprintf("存入失败"))
				continue
			}
		}
		successCount++
	}
	msg := "导入完成"
	if len(failReasons) > 0 {
		msg = strings.Join(failReasons, "; ")
	}
	writeJSON(w, 200, map[string]any{"success": successCount, "fail": len(failReasons), "message": msg})
}





// agentMachineFromRequest validates the per-machine JWT and confirms its dedicated token is still active.








// handleAgentHeartbeat stores authenticated per-Agent runtime telemetry.


// 删除指定的机器码


// 返回所有已注册的机器码 -> Token 映射
// 依赖 store 里 settings 表的 agent_machine_<code> 键


// agentTokenGenerateMu 防止同一进程内并发请求重复分配同一机器码。
var agentTokenGenerateMu sync.Mutex

// 为指定机器码分配专属 Token。
// 已存在的 Token 不会被覆盖；需要更换时应走单独、明确授权的轮换流程。


// 保存全局配置并下发给 Agent
func (a *App) handleSaveConfig(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ConfigYaml string `json:"config_yaml"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErr(w, 400, "参数错误")
		return
	}
	err := a.store.UpdateSettings(map[string]string{"config_yaml": in.ConfigYaml})
	if err != nil {
		writeErr(w, 500, "保存配置失败")
		return
	}
	writeJSON(w, 200, map[string]string{"message": "配置草稿已保存"})
}




