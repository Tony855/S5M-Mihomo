package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateProxyModesAndDefaults(t *testing.T) {
	tests := []struct {
		name      string
		proxy     Proxy
		wantError bool
		wantMode  string
	}{
		{
			name: "default mode is proxy",
			proxy: Proxy{
				Name: "default-node", Type: "socks5", Server: "192.0.2.10", Port: 1080,
			},
			wantMode: "proxy",
		},
		{
			name: "china node",
			proxy: Proxy{
				Name: "china-node", Mode: "china", Type: "socks5", Server: "192.0.2.11", Port: 1080,
			},
			wantMode: "china",
		},
		{
			name: "game node",
			proxy: Proxy{
				Name: "game-node", Mode: "game", Type: "socks5", Server: "192.0.2.12", Port: 1080,
			},
			wantMode: "game",
		},
		{
			name:     "direct node",
			proxy:    Proxy{Name: "direct-node", Mode: "direct"},
			wantMode: "direct",
		},
		{
			name:     "reject node",
			proxy:    Proxy{Name: "reject-node", Mode: "reject"},
			wantMode: "reject",
		},
		{
			name: "invalid node mode",
			proxy: Proxy{
				Name: "invalid-node", Mode: "global", Type: "socks5", Server: "192.0.2.13", Port: 1080,
			},
			wantError: true,
		},
		{
			name: "invalid port",
			proxy: Proxy{
				Name: "invalid-port", Type: "socks5", Server: "192.0.2.14", Port: 70000,
			},
			wantError: true,
		},
		{
			name: "invalid source cidr",
			proxy: Proxy{
				Name: "invalid-cidr", Type: "socks5", Server: "192.0.2.15", Port: 1080, SourceCIDR: "192.0.2.0/99",
			},
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			a := &App{}
			p := tc.proxy
			got := a.validateProxy(&p)
			if (got != "") != tc.wantError {
				t.Fatalf("validateProxy() error = %q, wantError %v", got, tc.wantError)
			}
			if !tc.wantError {
				if p.Mode != tc.wantMode {
					t.Fatalf("mode = %q, want %q", p.Mode, tc.wantMode)
				}
				if p.SourceCIDR != "0.0.0.0/0" {
					t.Fatalf("default source CIDR = %q, want 0.0.0.0/0", p.SourceCIDR)
				}
			}
		})
	}
}

func TestProxyHandlersCreateUpdateDelete(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	a := &App{store: store}
	createBody := `{"name":"node-api","type":"socks5","server":"192.0.2.20","port":1080,"source_cidr":"192.0.2.0/24","enabled":true,"extra":{"username":"alice"}}`
	createRec := httptest.NewRecorder()
	a.handleCreateProxy(createRec, httptest.NewRequest(http.MethodPost, "/api/v1/proxies", strings.NewReader(createBody)))
	if createRec.Code != http.StatusOK {
		t.Fatalf("create status = %d, body=%s", createRec.Code, createRec.Body.String())
	}

	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 1 || proxies[0].Name != "node-api" || proxies[0].Mode != "proxy" || proxies[0].SourceCIDR != "192.0.2.0/24" {
		t.Fatalf("created proxy not persisted as expected: %#v", proxies)
	}
	if proxies[0].Extra["username"] != "alice" {
		t.Fatalf("created proxy extra fields not persisted: %#v", proxies[0].Extra)
	}

	updateBody := `{"name":"node-api-updated","mode":"game","type":"socks5","server":"192.0.2.21","port":1081,"source_cidr":"198.51.100.0/24","enabled":false,"extra":{"username":"bob"}}`
	updateReq := httptest.NewRequest(http.MethodPut, "/api/v1/proxies/1", strings.NewReader(updateBody))
	updateReq.SetPathValue("id", "1")
	updateRec := httptest.NewRecorder()
	a.handleUpdateProxy(updateRec, updateReq)
	if updateRec.Code != http.StatusOK {
		t.Fatalf("update status = %d, body=%s", updateRec.Code, updateRec.Body.String())
	}

	proxies, err = store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 1 || proxies[0].Name != "node-api-updated" || proxies[0].Mode != "game" ||
		proxies[0].Server != "192.0.2.21" || proxies[0].Port != 1081 || proxies[0].Enabled ||
		proxies[0].Extra["username"] != "bob" {
		t.Fatalf("updated proxy not persisted as expected: %#v", proxies)
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/v1/proxies/1", nil)
	deleteReq.SetPathValue("id", "1")
	deleteRec := httptest.NewRecorder()
	a.handleDeleteProxy(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusOK {
		t.Fatalf("delete status = %d, body=%s", deleteRec.Code, deleteRec.Body.String())
	}
	proxies, err = store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 0 {
		t.Fatalf("deleted proxy remains in storage: %#v", proxies)
	}
}

func TestCreateProxyRejectsInvalidInputWithoutPersistence(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	a := &App{store: store}
	body := `{"name":"bad-node","type":"socks5","server":"192.0.2.30","port":70000,"enabled":true}`
	rec := httptest.NewRecorder()
	a.handleCreateProxy(rec, httptest.NewRequest(http.MethodPost, "/api/v1/proxies", strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid create status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}

	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 0 {
		t.Fatalf("invalid proxy was persisted: %#v", proxies)
	}
}

func TestProxyHandlersReturnNotFoundForMissingRows(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	a := &App{store: store}
	updateBody := `{"name":"missing","mode":"proxy","type":"socks5","server":"192.0.2.40","port":1080,"source_cidr":"0.0.0.0/0","enabled":true}`
	updateReq := httptest.NewRequest(http.MethodPut, "/api/v1/proxies/999", strings.NewReader(updateBody))
	updateReq.SetPathValue("id", "999")
	updateRec := httptest.NewRecorder()
	a.handleUpdateProxy(updateRec, updateReq)
	if updateRec.Code != http.StatusNotFound {
		t.Fatalf("missing update status = %d, want %d; body=%s", updateRec.Code, http.StatusNotFound, updateRec.Body.String())
	}

	deleteReq := httptest.NewRequest(http.MethodDelete, "/api/v1/proxies/999", nil)
	deleteReq.SetPathValue("id", "999")
	deleteRec := httptest.NewRecorder()
	a.handleDeleteProxy(deleteRec, deleteReq)
	if deleteRec.Code != http.StatusNotFound {
		t.Fatalf("missing delete status = %d, want %d; body=%s", deleteRec.Code, http.StatusNotFound, deleteRec.Body.String())
	}
}

func TestValidateProxyRejectsUnsupportedTypes(t *testing.T) {
	for _, proxyType := range []string{"", "unknown", "hysteria2", "SOCKS5"} {
		t.Run(proxyType, func(t *testing.T) {
			p := Proxy{Name: "invalid-type", Type: proxyType, Server: "192.0.2.50", Port: 1080}
			if got := (&App{}).validateProxy(&p); got == "" {
				t.Fatalf("unsupported proxy type %q was accepted", proxyType)
			}
		})
	}
}

func TestCreateProxyRejectsUnsupportedTypeWithoutPersistence(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	body := `{"name":"bad-type","type":"hysteria2","server":"192.0.2.51","port":443,"enabled":true}`
	rec := httptest.NewRecorder()
	(&App{store: store}).handleCreateProxy(rec, httptest.NewRequest(http.MethodPost, "/api/v1/proxies", strings.NewReader(body)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("unsupported type status = %d, want %d; body=%s", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 0 {
		t.Fatalf("unsupported proxy type was persisted: %#v", proxies)
	}
}

func TestImportProxiesAllocatesUniqueNamesWhenSuffixesAlreadyExist(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	for _, name := range []string{"node", "node-2"} {
		p := &Proxy{Name: name, Type: "socks5", Server: "192.0.2.60", Port: 1080, SourceCIDR: "0.0.0.0/0", Enabled: true, Extra: map[string]any{}}
		if err := store.CreateProxy(p); err != nil {
			t.Fatal(err)
		}
	}

	body := `{"proxies":[
		{"name":"node","type":"socks5","server":"192.0.2.61","port":1080,"enabled":true},
		{"name":"node","type":"socks5","server":"192.0.2.62","port":1080,"enabled":true}
	]}`
	rec := httptest.NewRecorder()
	(&App{store: store}).handleImportProxies(rec, httptest.NewRequest(http.MethodPost, "/api/v1/proxies/import", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d, body=%s", rec.Code, rec.Body.String())
	}
	var result struct {
		Success int `json:"success"`
		Fail    int `json:"fail"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Success != 2 || result.Fail != 0 {
		t.Fatalf("import result = %+v, want 2 successes and 0 failures", result)
	}
	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range proxies {
		got[p.Name] = true
	}
	for _, name := range []string{"node", "node-2", "node-3", "node-4"} {
		if !got[name] {
			t.Fatalf("missing imported unique name %q; got=%v", name, got)
		}
	}
}


func TestImportProxiesGeneratedNamesRespectNameLengthLimit(t *testing.T) {
	store, err := OpenStore(t.TempDir() + "/s5m.db")
	if err != nil {
		t.Fatal(err)
	}
	defer store.db.Close()

	baseName := strings.Repeat("n", 128)
	existing := &Proxy{Name: baseName, Type: "socks5", Server: "192.0.2.70", Port: 1080, SourceCIDR: "0.0.0.0/0", Enabled: true, Extra: map[string]any{}}
	if err := store.CreateProxy(existing); err != nil {
		t.Fatal(err)
	}
	body := `{"proxies":[{"name":"` + baseName + `","type":"socks5","server":"192.0.2.71","port":1080,"enabled":true}]}`
	rec := httptest.NewRecorder()
	(&App{store: store}).handleImportProxies(rec, httptest.NewRequest(http.MethodPost, "/api/v1/proxies/import", strings.NewReader(body)))
	if rec.Code != http.StatusOK {
		t.Fatalf("import status = %d, body=%s", rec.Code, rec.Body.String())
	}
	proxies, err := store.ListProxies()
	if err != nil {
		t.Fatal(err)
	}
	if len(proxies) != 2 {
		t.Fatalf("proxy count = %d, want 2", len(proxies))
	}
	for _, p := range proxies {
		if len(p.Name) > 128 {
			t.Fatalf("generated name exceeds validation limit: %d bytes", len(p.Name))
		}
		if msg := (&App{}).validateProxy(&p); msg != "" {
			t.Fatalf("persisted imported proxy %q fails validation: %s", p.Name, msg)
		}
	}
}

func TestProxyImportNamePreservesUTF8Boundaries(t *testing.T) {
	baseName := strings.Repeat("界", 42)
	got := proxyImportName(baseName, 2)
	if len(got) > 128 || !strings.HasSuffix(got, "-2") {
		t.Fatalf("generated UTF-8 name = %q (%d bytes), invalid length or suffix", got, len(got))
	}
	if strings.ToValidUTF8(got, "") != got {
		t.Fatal("generated name is not valid UTF-8")
	}
}
