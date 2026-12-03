package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
)

const Version = "0.1.1"

type Config struct {
	ListenAddr      string `json:"listenAddr"`
	RelayURL        string `json:"relayUrl"`
	RelayPublicURL  string `json:"relayPublicUrl"`
	TunnelSecret    string `json:"tunnelSecret"`
	ClientToken     string `json:"clientToken"`
	ActiveProfileID string `json:"activeProfileId"`
	LaunchMode      string `json:"launchMode"` // "codex-guard" | "direct-proxy" | "headless"
	ProxyAddr       string `json:"proxyAddr"`
	ProxyGuardDir   string `json:"proxyGuardDir"`
	AntigravityExe  string `json:"antigravityExe"`
	LanguageSrvExe  string `json:"languageServerExe"`
	ProfilesDir     string `json:"profilesDir"`
	ConfigPath      string `json:"-"`
}

type Store struct {
	mu  sync.RWMutex
	cfg Config
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func DefaultDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".agy-nexus")
}

func DefaultConfig(baseDir string) Config {
	localAppData := os.Getenv("LOCALAPPDATA")
	if localAppData == "" {
		home, _ := os.UserHomeDir()
		localAppData = filepath.Join(home, "AppData", "Local")
	}
	return Config{
		ListenAddr:     "127.0.0.1:18490",
		RelayURL:       "wss://hz.arcol.site/_nexus/tunnel",
		RelayPublicURL: "https://hz.arcol.site",
		TunnelSecret:   randomHex(24),
		ClientToken:    randomHex(24),
		LaunchMode:     "codex-guard",
		ProxyAddr:      "http://127.0.0.1:7891",
		ProxyGuardDir:  filepath.Join(localAppData, "CodexProxyGuard"),
		AntigravityExe: filepath.Join(localAppData, "Programs", "antigravity", "Antigravity.exe"),
		LanguageSrvExe: filepath.Join(localAppData, "Programs", "antigravity", "resources", "bin", "language_server.exe"),
		ProfilesDir:    filepath.Join(baseDir, "profiles"),
		ConfigPath:     filepath.Join(baseDir, "config.json"),
	}
}

func LoadOrInit(baseDir string) (*Store, error) {
	if baseDir == "" {
		baseDir = DefaultDir()
	}
	if err := os.MkdirAll(baseDir, 0o700); err != nil {
		return nil, err
	}
	cfg := DefaultConfig(baseDir)
	if err := os.MkdirAll(cfg.ProfilesDir, 0o700); err != nil {
		return nil, err
	}

	if data, err := os.ReadFile(cfg.ConfigPath); err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = "127.0.0.1:18490"
	}
	if cfg.LaunchMode == "" {
		cfg.LaunchMode = "codex-guard"
	}
	if cfg.ProxyAddr == "" {
		cfg.ProxyAddr = "http://127.0.0.1:7891"
	}
	if cfg.ProfilesDir == "" {
		cfg.ProfilesDir = filepath.Join(baseDir, "profiles")
	}
	if cfg.TunnelSecret == "" {
		cfg.TunnelSecret = randomHex(24)
	}
	if cfg.ClientToken == "" {
		cfg.ClientToken = randomHex(24)
	}
	cfg.ConfigPath = filepath.Join(baseDir, "config.json")

	s := &Store{cfg: cfg}
	if err := s.Save(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Store) Update(fn func(*Config)) error {
	s.mu.Lock()
	fn(&s.cfg)
	cfgCopy := s.cfg
	s.mu.Unlock()
	return writeJSONAtomic(cfgCopy.ConfigPath, cfgCopy)
}

func (s *Store) Save() error {
	s.mu.RLock()
	cfgCopy := s.cfg
	s.mu.RUnlock()
	return writeJSONAtomic(cfgCopy.ConfigPath, cfgCopy)
}

func writeJSONAtomic(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
