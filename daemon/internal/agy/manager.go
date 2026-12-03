package agy

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/GemiNeko/agy-nexus/daemon/internal/config"
	"github.com/GemiNeko/agy-nexus/daemon/internal/cred"
)

type LSInfo struct {
	HTTPAddr      string `json:"httpAddr"`
	HTTPSPort     int    `json:"httpsPort"`
	CSRFToken     string `json:"-"`
	HasCSRFToken  bool   `json:"hasCsrfToken"`
	PID           int    `json:"pid"`
	Source        string `json:"source"` // "plugin" | "headless" | "discovered"
	UpdatedAt     string `json:"updatedAt"`
	AccountEmail  string `json:"accountEmail,omitempty"`
	AccountPlan   string `json:"accountPlan,omitempty"`
	AccountStatus string `json:"accountStatus,omitempty"`
}

type SwitchState struct {
	InProgress bool   `json:"inProgress"`
	TargetID   string `json:"targetId,omitempty"`
	Stage      string `json:"stage,omitempty"`
	Error      string `json:"error,omitempty"`
	UpdatedAt  string `json:"updatedAt,omitempty"`
}

type Manager struct {
	cfgStore *config.Store
	credMgr  *cred.Manager

	mu          sync.RWMutex
	ls          LSInfo
	headlessCmd *exec.Cmd
	switchState SwitchState
	opMu        sync.Mutex

	httpClient *http.Client
}

func NewManager(cfgStore *config.Store, credMgr *cred.Manager) *Manager {
	return &Manager{
		cfgStore: cfgStore,
		credMgr:  credMgr,
		httpClient: &http.Client{
			Timeout: 3 * time.Second,
			Transport: &http.Transport{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			},
		},
	}
}

func (m *Manager) StartBackgroundDiscovery(ctx context.Context) {
	go func() {
		m.DiscoverOnce()
		ticker := time.NewTicker(8 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.DiscoverOnce()
			}
		}
	}()
}

func (m *Manager) GetLSInfo() LSInfo {
	m.mu.RLock()
	defer m.mu.RUnlock()
	info := m.ls
	info.HasCSRFToken = info.CSRFToken != ""
	return info
}

func (m *Manager) GetSwitchState() SwitchState {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.switchState
}

func (m *Manager) setSwitchState(s SwitchState) {
	s.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Lock()
	m.switchState = s
	m.mu.Unlock()
}

// RegisterFromPlugin receives live LS address & CSRF token reported by the AGY sidebar plugin.
func (m *Manager) RegisterFromPlugin(httpAddr, csrfToken string, pid int) LSInfo {
	m.mu.Lock()
	changed := m.ls.HTTPAddr != httpAddr || m.ls.CSRFToken != csrfToken || m.ls.HTTPSPort == 0
	if httpAddr != "" {
		m.ls.HTTPAddr = httpAddr
	}
	if csrfToken != "" {
		m.ls.CSRFToken = csrfToken
	}
	if pid > 0 {
		m.ls.PID = pid
	}
	m.ls.Source = "plugin"
	m.ls.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	m.mu.Unlock()

	if changed {
		m.DiscoverOnce()
	}
	return m.GetLSInfo()
}

func (m *Manager) DiscoverOnce() {
	if runtime.GOOS != "windows" {
		return
	}
	// Check if current HTTPSPort is still alive
	cur := m.GetLSInfo()
	if cur.HTTPSPort > 0 && m.probeHTTPSHub(cur.HTTPSPort) {
		if cur.CSRFToken != "" {
			m.refreshUserStatus(cur.HTTPSPort, cur.CSRFToken)
		}
		return
	}

	// Find running language_server.exe PIDs and listening ports
	pids := findWindowsProcessPIDs("language_server.exe")
	if len(pids) == 0 {
		m.mu.Lock()
		m.ls.HTTPSPort = 0
		m.ls.PID = 0
		m.mu.Unlock()
		return
	}

	ports := findListeningPortsForPIDs(pids)
	for _, port := range ports {
		if m.probeHTTPSHub(port) {
			m.mu.Lock()
			m.ls.HTTPSPort = port
			if m.ls.PID == 0 {
				m.ls.PID = pids[0]
			}
			if m.ls.Source == "" {
				m.ls.Source = "discovered"
			}
			m.ls.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
			tok := m.ls.CSRFToken
			m.mu.Unlock()
			log.Printf("[agy] discovered language_server HTTPS hub on 127.0.0.1:%d", port)
			if tok != "" {
				m.refreshUserStatus(port, tok)
			}
			return
		}
	}
}

func (m *Manager) probeHTTPSHub(port int) bool {
	if port <= 0 {
		return false
	}
	url := fmt.Sprintf("https://127.0.0.1:%d/", port)
	resp, err := m.httpClient.Get(url)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	buf := make([]byte, 1024)
	n, _ := io.ReadFull(resp.Body, buf)
	body := string(buf[:n])
	return strings.Contains(body, "Antigravity") || strings.Contains(body, "__APP_CONFIG__")
}

func (m *Manager) refreshUserStatus(port int, csrf string) {
	url := fmt.Sprintf("https://127.0.0.1:%d/exa.language_server_pb.LanguageServerService/GetUserStatus", port)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader([]byte("{}")))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-codeium-csrf-token", csrf)
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	if err != nil {
		return
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return
	}
	email := extractNestedString(parsed, "userStatus", "email")
	plan := extractNestedString(parsed, "userStatus", "planStatus", "planInfo", "planName")
	if plan == "" {
		plan = extractNestedString(parsed, "userStatus", "userTier", "name")
	}
	m.mu.Lock()
	if email != "" {
		m.ls.AccountEmail = email
	}
	if plan != "" {
		m.ls.AccountPlan = plan
	}
	m.ls.AccountStatus = "authenticated"
	m.mu.Unlock()
}

func extractNestedString(m map[string]any, keys ...string) string {
	var cur any = m
	for _, k := range keys {
		mm, ok := cur.(map[string]any)
		if !ok {
			return ""
		}
		cur, ok = mm[k]
		if !ok {
			return ""
		}
	}
	s, _ := cur.(string)
	return s
}

func (m *Manager) ProxyGuardHealthy() bool {
	cfg := m.cfgStore.Get()
	addr := strings.TrimPrefix(strings.TrimPrefix(cfg.ProxyAddr, "http://"), "https://")
	if addr == "" {
		addr = "127.0.0.1:7891"
	}
	conn, err := net.DialTimeout("tcp", addr, 800*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (m *Manager) SwitchAccountAsync(targetID string) error {
	if _, err := m.credMgr.Get(targetID); err != nil {
		return fmt.Errorf("profile not found: %w", err)
	}
	if !m.opMu.TryLock() {
		return errors.New("another switch or restart operation is already in progress")
	}
	m.setSwitchState(SwitchState{
		InProgress: true,
		TargetID:   targetID,
		Stage:      "saving-current-snapshot",
	})

	go func() {
		defer m.opMu.Unlock()
		if err := m.executeSwitch(targetID); err != nil {
			log.Printf("[agy] switch account failed: %v", err)
			m.setSwitchState(SwitchState{
				InProgress: false,
				TargetID:   targetID,
				Stage:      "failed",
				Error:      err.Error(),
			})
			return
		}
		m.setSwitchState(SwitchState{
			InProgress: false,
			TargetID:   targetID,
			Stage:      "ready",
		})
	}()
	return nil
}

func (m *Manager) executeSwitch(targetID string) error {
	cfg := m.cfgStore.Get()

	// 1. Refresh current active profile snapshot before switching away
	if cfg.ActiveProfileID != "" && cfg.ActiveProfileID != targetID {
		if err := m.credMgr.RefreshSnapshot(cfg.ActiveProfileID); err != nil {
			log.Printf("[agy] warning: failed to refresh current profile %s: %v", cfg.ActiveProfileID, err)
		}
	}

	// 2. Load target snapshot first to fail fast
	snap, err := m.credMgr.LoadSnapshot(targetID)
	if err != nil {
		return fmt.Errorf("load target profile: %w", err)
	}

	// 3. Stop Antigravity & language_server
	m.setSwitchState(SwitchState{InProgress: true, TargetID: targetID, Stage: "stopping-antigravity"})
	m.stopAntigravityProcesses()
	time.Sleep(1500 * time.Millisecond)

	// 4. Write target credential blob + credential-user-scope
	m.setSwitchState(SwitchState{InProgress: true, TargetID: targetID, Stage: "applying-credentials"})
	if err := cred.ApplySnapshot(snap); err != nil {
		return fmt.Errorf("apply credentials: %w", err)
	}
	_ = m.credMgr.MarkUsed(targetID)
	_ = m.cfgStore.Update(func(c *config.Config) {
		c.ActiveProfileID = targetID
	})

	// Clear stale LS state
	m.mu.Lock()
	m.ls = LSInfo{}
	m.mu.Unlock()

	// 5. Relaunch Antigravity via CodexProxyGuard / configured mode
	m.setSwitchState(SwitchState{InProgress: true, TargetID: targetID, Stage: "relaunching-antigravity"})
	if err := m.LaunchAntigravity(); err != nil {
		return fmt.Errorf("relaunch antigravity: %w", err)
	}

	// 6. Wait for language_server HTTPS port to come back online (up to 45s)
	m.setSwitchState(SwitchState{InProgress: true, TargetID: targetID, Stage: "waiting-for-ls"})
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		m.DiscoverOnce()
		info := m.GetLSInfo()
		if info.HTTPSPort > 0 {
			log.Printf("[agy] switch to %s complete, LS ready on port %d", targetID, info.HTTPSPort)
			return nil
		}
		time.Sleep(1200 * time.Millisecond)
	}
	return errors.New("timed out waiting for language_server to become ready after switch")
}

func (m *Manager) RestartAntigravityAsync() error {
	if !m.opMu.TryLock() {
		return errors.New("another operation is already in progress")
	}
	m.setSwitchState(SwitchState{InProgress: true, Stage: "restarting-antigravity"})
	go func() {
		defer m.opMu.Unlock()
		m.stopAntigravityProcesses()
		time.Sleep(1200 * time.Millisecond)
		m.mu.Lock()
		m.ls = LSInfo{}
		m.mu.Unlock()
		if err := m.LaunchAntigravity(); err != nil {
			m.setSwitchState(SwitchState{InProgress: false, Stage: "failed", Error: err.Error()})
			return
		}
		deadline := time.Now().Add(45 * time.Second)
		for time.Now().Before(deadline) {
			m.DiscoverOnce()
			if m.GetLSInfo().HTTPSPort > 0 {
				m.setSwitchState(SwitchState{InProgress: false, Stage: "ready"})
				return
			}
			time.Sleep(1200 * time.Millisecond)
		}
		m.setSwitchState(SwitchState{InProgress: false, Stage: "failed", Error: "timeout waiting for language_server"})
	}()
	return nil
}

func (m *Manager) stopAntigravityProcesses() {
	m.mu.Lock()
	if m.headlessCmd != nil && m.headlessCmd.Process != nil {
		_ = m.headlessCmd.Process.Kill()
		m.headlessCmd = nil
	}
	m.mu.Unlock()

	if runtime.GOOS != "windows" {
		return
	}
	// Graceful close first, then force terminate
	_ = exec.Command("taskkill", "/IM", "Antigravity.exe", "/T").Run()
	time.Sleep(1200 * time.Millisecond)
	_ = exec.Command("taskkill", "/F", "/IM", "Antigravity.exe", "/T").Run()
	_ = exec.Command("taskkill", "/F", "/IM", "language_server.exe", "/T").Run()
}

func (m *Manager) LaunchAntigravity() error {
	cfg := m.cfgStore.Get()
	switch cfg.LaunchMode {
	case "headless":
		return m.launchHeadlessLS(cfg)
	case "direct-proxy":
		return m.launchDirectProxiedApp(cfg)
	default:
		// "codex-guard": prefer CodexProxyGuard run-guard.vbs start-antigravity-app
		if runtime.GOOS == "windows" && cfg.ProxyGuardDir != "" {
			vbs := filepath.Join(cfg.ProxyGuardDir, "run-guard.vbs")
			if _, err := os.Stat(vbs); err == nil {
				cmd := exec.Command("wscript.exe", vbs, "start-antigravity-app")
				cmd.Env = cleanElectronEnv(os.Environ())
				if err := cmd.Start(); err != nil {
					return err
				}
				log.Printf("[agy] launched Antigravity via CodexProxyGuard (%s)", vbs)
				return nil
			}
			ps1 := filepath.Join(cfg.ProxyGuardDir, "guard.ps1")
			if _, err := os.Stat(ps1); err == nil {
				cmd := exec.Command("powershell.exe", "-NoProfile", "-WindowStyle", "Hidden", "-ExecutionPolicy", "Bypass", "-File", ps1, "-start-antigravity-app")
				cmd.Env = cleanElectronEnv(os.Environ())
				if err := cmd.Start(); err != nil {
					return err
				}
				log.Printf("[agy] launched Antigravity via CodexProxyGuard (%s)", ps1)
				return nil
			}
		}
		return m.launchDirectProxiedApp(cfg)
	}
}

func (m *Manager) launchDirectProxiedApp(cfg config.Config) error {
	if cfg.AntigravityExe == "" {
		return errors.New("antigravityExe is not configured")
	}
	args := []string{}
	env := cleanElectronEnv(os.Environ())
	if cfg.ProxyAddr != "" {
		args = append(args,
			"--proxy-server="+cfg.ProxyAddr,
			"--proxy-bypass-list=localhost;127.0.0.1;[::1]",
		)
		env = append(env,
			"HTTP_PROXY="+cfg.ProxyAddr,
			"HTTPS_PROXY="+cfg.ProxyAddr,
			"ALL_PROXY="+cfg.ProxyAddr,
			"NO_PROXY=localhost,127.0.0.1,::1",
		)
	}
	cmd := exec.Command(cfg.AntigravityExe, args...)
	cmd.Dir = filepath.Dir(cfg.AntigravityExe)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	log.Printf("[agy] launched Antigravity directly with proxy %s", cfg.ProxyAddr)
	return nil
}

func (m *Manager) launchHeadlessLS(cfg config.Config) error {
	if cfg.LanguageSrvExe == "" {
		return errors.New("languageServerExe is not configured")
	}
	csrf := newUUIDv4()
	args := []string{
		"--standalone",
		"--override_ide_name", "antigravity",
		"--subclient_type", "hub",
		"--override_user_agent_name", "antigravity",
		"--https_server_port", "0",
		"--app_data_dir", "antigravity",
		"--api_server_url", "https://generativelanguage.googleapis.com",
		"--cloud_code_endpoint", "https://daily-cloudcode-pa.googleapis.com",
		"--enable_sidecars",
	}
	env := cleanElectronEnv(os.Environ())
	env = append(env, "ANTIGRAVITY_SERVER_CSRF_TOKEN="+csrf)
	if cfg.ProxyAddr != "" {
		env = append(env,
			"HTTP_PROXY="+cfg.ProxyAddr,
			"HTTPS_PROXY="+cfg.ProxyAddr,
			"ALL_PROXY="+cfg.ProxyAddr,
			"NO_PROXY=localhost,127.0.0.1,::1",
		)
	}
	cmd := exec.Command(cfg.LanguageSrvExe, args...)
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		return err
	}
	m.mu.Lock()
	m.headlessCmd = cmd
	m.ls = LSInfo{
		CSRFToken: csrf,
		PID:       cmd.Process.Pid,
		Source:    "headless",
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	m.mu.Unlock()
	log.Printf("[agy] launched headless language_server pid=%d with proxy %s", cmd.Process.Pid, cfg.ProxyAddr)
	return nil
}

func cleanElectronEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		upper := strings.ToUpper(kv)
		if strings.HasPrefix(upper, "ELECTRON_RUN_AS_NODE=") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func newUUIDv4() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func findWindowsProcessPIDs(imageName string) []int {
	out, err := exec.Command("tasklist", "/FI", "IMAGENAME eq "+imageName, "/FO", "CSV", "/NH").Output()
	if err != nil {
		return nil
	}
	var pids []int
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "INFO:") {
			continue
		}
		parts := strings.Split(line, ",")
		if len(parts) >= 2 {
			pidStr := strings.Trim(parts[1], "\" ")
			if pid, err := strconv.Atoi(pidStr); err == nil && pid > 0 {
				pids = append(pids, pid)
			}
		}
	}
	return pids
}

var netstatLineRe = regexp.MustCompile(`^\s*TCP\s+127\.0\.0\.1:(\d+)\s+\S+\s+LISTENING\s+(\d+)\s*$`)

func findListeningPortsForPIDs(pids []int) []int {
	pidSet := make(map[int]bool, len(pids))
	for _, p := range pids {
		pidSet[p] = true
	}
	out, err := exec.Command("netstat", "-ano", "-p", "tcp").Output()
	if err != nil {
		return nil
	}
	seen := map[int]bool{}
	var ports []int
	for _, line := range strings.Split(string(out), "\n") {
		m := netstatLineRe.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 3 {
			continue
		}
		port, _ := strconv.Atoi(m[1])
		pid, _ := strconv.Atoi(m[2])
		if pidSet[pid] && port > 0 && !seen[port] {
			seen[port] = true
			ports = append(ports, port)
		}
	}
	return ports
}
