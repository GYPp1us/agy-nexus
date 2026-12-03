package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/GYPp1us/agy-nexus/daemon/internal/agy"
	"github.com/GYPp1us/agy-nexus/daemon/internal/config"
	"github.com/GYPp1us/agy-nexus/daemon/internal/cred"
	"github.com/GYPp1us/agy-nexus/daemon/internal/tunnel"
)

type Server struct {
	cfgStore     *config.Store
	credMgr      *cred.Manager
	agyMgr       *agy.Manager
	tunnelClient *tunnel.Client
	proxyHandler http.Handler
	storageMu    sync.Mutex
}

func NewServer(cfgStore *config.Store, credMgr *cred.Manager, agyMgr *agy.Manager, proxyHandler http.Handler) *Server {
	return &Server{
		cfgStore:     cfgStore,
		credMgr:      credMgr,
		agyMgr:       agyMgr,
		proxyHandler: proxyHandler,
	}
}

func (s *Server) SetTunnelClient(tc *tunnel.Client) {
	s.tunnelClient = tc
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/_nexus/api/") {
		s.handleAPI(w, r)
		return
	}
	s.proxyHandler.ServeHTTP(w, r)
}

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Nexus-Token")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}

	path := strings.TrimPrefix(r.URL.Path, "/_nexus/api")
	switch {
	case path == "/health" && r.Method == http.MethodGet:
		s.handleHealth(w, r)
	case path == "/internal/register-ls" && r.Method == http.MethodPost:
		s.handleRegisterLS(w, r)
	case path == "/accounts" && r.Method == http.MethodGet:
		s.handleListAccounts(w, r)
	case path == "/accounts/capture" && r.Method == http.MethodPost:
		s.handleCaptureAccount(w, r)
	case path == "/accounts/switch" && r.Method == http.MethodPost:
		s.handleSwitchAccount(w, r)
	case strings.HasPrefix(path, "/accounts/") && (r.Method == http.MethodPut || r.Method == http.MethodDelete):
		s.handleAccountByID(w, r, strings.TrimPrefix(path, "/accounts/"))
	case path == "/agy/restart" && r.Method == http.MethodPost:
		s.handleRestartAgy(w, r)
	case path == "/config" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		s.handleConfig(w, r)
	case path == "/pairing" && r.Method == http.MethodGet:
		s.handlePairing(w, r)
	case path == "/fs/list" && r.Method == http.MethodGet:
		s.handleFSList(w, r)
	case path == "/storage" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		s.handleAppStorage(w, r)
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "unknown endpoint"})
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfgStore.Get()
	ls := s.agyMgr.GetLSInfo()
	sw := s.agyMgr.GetSwitchState()
	host, _ := os.Hostname()

	var tunnelConn bool
	var tunnelErr, tunnelSince string
	if s.tunnelClient != nil {
		tunnelConn, tunnelErr, tunnelSince = s.tunnelClient.Status()
	}

	activeName := ""
	if cfg.ActiveProfileID != "" {
		if p, err := s.credMgr.Get(cfg.ActiveProfileID); err == nil {
			activeName = p.Name
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":                true,
		"version":           config.Version,
		"hostname":          host,
		"os":                runtime.GOOS,
		"launchMode":        cfg.LaunchMode,
		"proxyAddr":         cfg.ProxyAddr,
		"proxyGuardHealthy": s.agyMgr.ProxyGuardHealthy(),
		"activeProfileId":   cfg.ActiveProfileID,
		"activeProfileName": activeName,
		"ls":                ls,
		"switchState":       sw,
		"tunnel": map[string]any{
			"relayUrl":    cfg.RelayURL,
			"publicUrl":   cfg.RelayPublicURL,
			"connected":   tunnelConn,
			"lastError":   tunnelErr,
			"connectedAt": tunnelSince,
		},
	})
}

func (s *Server) handleRegisterLS(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HTTPAddr  string `json:"httpAddr"`
		CSRFToken string `json:"csrfToken"`
		PID       int    `json:"pid"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	info := s.agyMgr.RegisterFromPlugin(body.HTTPAddr, body.CSRFToken, body.PID)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "ls": info})
}

func (s *Server) handleListAccounts(w http.ResponseWriter, _ *http.Request) {
	profiles, err := s.credMgr.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	cfg := s.cfgStore.Get()
	writeJSON(w, http.StatusOK, map[string]any{
		"activeProfileId": cfg.ActiveProfileID,
		"profiles":        profiles,
		"switchState":     s.agyMgr.GetSwitchState(),
	})
}

func (s *Server) handleCaptureAccount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
		Note  string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	if body.Email == "" {
		body.Email = s.agyMgr.GetLSInfo().AccountEmail
	}
	p, err := s.credMgr.CaptureCurrent(body.ID, body.Name, body.Email, body.Note)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	_ = s.cfgStore.Update(func(c *config.Config) {
		c.ActiveProfileID = p.ID
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": p})
}

func (s *Server) handleSwitchAccount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ProfileID string `json:"profileId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.ProfileID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "profileId is required"})
		return
	}
	if err := s.agyMgr.SwitchAccountAsync(body.ProfileID); err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok":          true,
		"switchState": s.agyMgr.GetSwitchState(),
	})
}

func (s *Server) handleAccountByID(w http.ResponseWriter, r *http.Request, id string) {
	if r.Method == http.MethodDelete {
		if err := s.credMgr.Delete(id); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		_ = s.cfgStore.Update(func(c *config.Config) {
			if c.ActiveProfileID == id {
				c.ActiveProfileID = ""
			}
		})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		return
	}

	var body struct {
		Name  string `json:"name"`
		Email string `json:"email"`
		Note  string `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	p, err := s.credMgr.UpdateMeta(id, body.Name, body.Email, body.Note)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "profile": p})
}

func (s *Server) handleRestartAgy(w http.ResponseWriter, _ *http.Request) {
	if err := s.agyMgr.RestartAntigravityAsync(); err != nil {
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "switchState": s.agyMgr.GetSwitchState()})
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		cfg := s.cfgStore.Get()
		// Mask secrets lightly in normal config view; full values available via /pairing
		writeJSON(w, http.StatusOK, map[string]any{
			"listenAddr":     cfg.ListenAddr,
			"relayUrl":       cfg.RelayURL,
			"relayPublicUrl": cfg.RelayPublicURL,
			"launchMode":     cfg.LaunchMode,
			"proxyAddr":      cfg.ProxyAddr,
			"proxyGuardDir":  cfg.ProxyGuardDir,
			"hasTunnelKey":   cfg.TunnelSecret != "",
			"hasClientToken": cfg.ClientToken != "",
		})
		return
	}

	var body struct {
		RelayURL       *string `json:"relayUrl"`
		RelayPublicURL *string `json:"relayPublicUrl"`
		TunnelSecret   *string `json:"tunnelSecret"`
		ClientToken    *string `json:"clientToken"`
		LaunchMode     *string `json:"launchMode"`
		ProxyAddr      *string `json:"proxyAddr"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	err := s.cfgStore.Update(func(c *config.Config) {
		if body.RelayURL != nil {
			c.RelayURL = strings.TrimSpace(*body.RelayURL)
		}
		if body.RelayPublicURL != nil {
			c.RelayPublicURL = strings.TrimRight(strings.TrimSpace(*body.RelayPublicURL), "/")
		}
		if body.TunnelSecret != nil && strings.TrimSpace(*body.TunnelSecret) != "" {
			c.TunnelSecret = strings.TrimSpace(*body.TunnelSecret)
		}
		if body.ClientToken != nil && strings.TrimSpace(*body.ClientToken) != "" {
			c.ClientToken = strings.TrimSpace(*body.ClientToken)
		}
		if body.LaunchMode != nil {
			m := strings.TrimSpace(*body.LaunchMode)
			if m == "codex-guard" || m == "direct-proxy" || m == "headless" {
				c.LaunchMode = m
			}
		}
		if body.ProxyAddr != nil {
			c.ProxyAddr = strings.TrimSpace(*body.ProxyAddr)
		}
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handlePairing(w http.ResponseWriter, _ *http.Request) {
	cfg := s.cfgStore.Get()
	base := strings.TrimRight(cfg.RelayPublicURL, "/")
	authURL := ""
	if base != "" && cfg.ClientToken != "" {
		authURL = base + "/_nexus/auth?token=" + cfg.ClientToken
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"serverUrl":   base,
		"clientToken": cfg.ClientToken,
		"authUrl":     authURL,
		"version":     config.Version,
	})
}

type fsEntry struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	IsDir bool   `json:"isDir"`
}

func (s *Server) handleFSList(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	dirsOnly := r.URL.Query().Get("dirsOnly") != "false"

	if reqPath == "" {
		entries := listRootLocations()
		writeJSON(w, http.StatusOK, map[string]any{
			"path":    "",
			"parent":  "",
			"entries": entries,
		})
		return
	}

	clean := filepath.Clean(reqPath)
	rawEntries, err := os.ReadDir(clean)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}

	entries := make([]fsEntry, 0, len(rawEntries))
	for _, e := range rawEntries {
		if dirsOnly && !e.IsDir() {
			continue
		}
		entries = append(entries, fsEntry{
			Name:  e.Name(),
			Path:  filepath.Join(clean, e.Name()),
			IsDir: e.IsDir(),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	parent := filepath.Dir(clean)
	if parent == clean {
		parent = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"path":    clean,
		"parent":  parent,
		"entries": entries,
	})
}

func listRootLocations() []fsEntry {
	var out []fsEntry
	home, _ := os.UserHomeDir()
	if home != "" {
		quick := []struct{ label, p string }{
			{"Scratch 宸ヤ綔鍖?, filepath.Join(home, ".gemini", "antigravity", "scratch")},
			{"鐢ㄦ埛涓荤洰褰?, home},
			{"妗岄潰 (Desktop)", filepath.Join(home, "Desktop")},
			{"鏂囨。 (Documents)", filepath.Join(home, "Documents")},
		}
		for _, q := range quick {
			if st, err := os.Stat(q.p); err == nil && st.IsDir() {
				out = append(out, fsEntry{Name: q.label, Path: q.p, IsDir: true})
			}
		}
	}
	if runtime.GOOS == "windows" {
		for ch := 'A'; ch <= 'Z'; ch++ {
			drive := string(ch) + `:\`
			if st, err := os.Stat(drive); err == nil && st.IsDir() {
				out = append(out, fsEntry{Name: drive, Path: drive, IsDir: true})
			}
		}
	} else {
		out = append(out, fsEntry{Name: "/", Path: "/", IsDir: true})
	}
	return out
}

func appStoragePath() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		home, _ := os.UserHomeDir()
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(appData, "Antigravity", "app_storage.json")
}

func (s *Server) handleAppStorage(w http.ResponseWriter, r *http.Request) {
	s.storageMu.Lock()
	defer s.storageMu.Unlock()

	p := appStoragePath()
	current := map[string]string{}
	if data, err := os.ReadFile(p); err == nil {
		_ = json.Unmarshal(data, &current)
	}

	if r.Method == http.MethodGet {
		writeJSON(w, http.StatusOK, current)
		return
	}

	var changes map[string]*string
	if err := json.NewDecoder(r.Body).Decode(&changes); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	for k, v := range changes {
		if v == nil {
			delete(current, k)
		} else {
			current[k] = *v
		}
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	data, err := json.MarshalIndent(current, "", "  ")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	tmp := p + ".nexus.tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	if err := os.Rename(tmp, p); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
