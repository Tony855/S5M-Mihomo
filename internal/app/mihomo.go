package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (a *App) mihomoReq(method, path string, body io.Reader) (*http.Response, error) {
	url := strings.TrimRight(a.cfg.MihomoAPI, "/") + path
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	secret := strings.TrimSpace(a.cfg.MihomoSecret)
	if secret == "" {
		settings, e := a.store.GetSettings()
		if e != nil {
			return nil, e
		}
		secret = strings.TrimSpace(settings["mihomo_secret_controller"])
	}
	if secret != "" {
		req.Header.Set("Authorization", "Bearer "+secret)
	}
	return (&http.Client{Timeout: 10 * time.Second}).Do(req)
}

// checkMihomoHealth verifies that the API is responsive and returns a valid
// runtime version document, rather than treating an accepted reload request
// as proof that Mihomo successfully loaded the configuration.
func (a *App) checkMihomoHealth() error {
	resp, err := a.mihomoReq(http.MethodGet, "/version", nil)
	if err != nil {
		return fmt.Errorf("Mihomo health check request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("Mihomo health check HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var version struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&version); err != nil {
		return fmt.Errorf("Mihomo health check returned invalid version document: %w", err)
	}
	if strings.TrimSpace(version.Version) == "" {
		return fmt.Errorf("Mihomo health check returned no version")
	}
	return nil
}

func (a *App) ReloadMihomo() error {
	b := fmt.Sprintf(`{"path":%q}`, a.cfg.MihomoConfigPath)
	resp, err := a.mihomoReq(http.MethodPut, "/configs?force=true", strings.NewReader(b))
	if err != nil {
		return err
	}
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return fmt.Errorf("Mihomo reload HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	resp.Body.Close()
	if err := a.checkMihomoHealth(); err != nil {
		return fmt.Errorf("Mihomo reload accepted but runtime health check failed: %w", err)
	}
	return nil
}

func (a *App) MihomoInfo() map[string]any {
	out := map[string]any{"online": false}
	resp, err := a.mihomoReq(http.MethodGet, "/version", nil)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		out["error"] = fmt.Sprintf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		return out
	}
	var v map[string]any
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&v); err != nil {
		out["error"] = fmt.Sprintf("invalid version document: %v", err)
		return out
	}
	version, ok := v["version"].(string)
	if !ok || strings.TrimSpace(version) == "" {
		out["error"] = "version document has no valid version"
		return out
	}
	out["online"] = true
	out["version"] = v
	return out
}
