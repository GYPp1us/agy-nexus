package cred

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const TargetName = "gemini:antigravity"

type Profile struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email,omitempty"`
	Note       string `json:"note,omitempty"`
	ScopeID    string `json:"scopeId,omitempty"`
	HasBlob    bool   `json:"hasBlob"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
	LastUsedAt string `json:"lastUsedAt,omitempty"`
}

type Snapshot struct {
	Blob     []byte
	UserName string
	ScopeID  string
}

type Manager struct {
	profilesDir string
}

func NewManager(profilesDir string) *Manager {
	return &Manager{profilesDir: profilesDir}
}

func ScopeFilePath() string {
	appData := os.Getenv("APPDATA")
	if appData == "" {
		home, _ := os.UserHomeDir()
		appData = filepath.Join(home, "AppData", "Roaming")
	}
	return filepath.Join(appData, "Antigravity", "credential-user-scope")
}

func ReadCurrentSnapshot() (*Snapshot, error) {
	blob, userName, err := readOSCredential(TargetName)
	if err != nil {
		return nil, fmt.Errorf("read credential %s: %w", TargetName, err)
	}
	scopeBytes, _ := os.ReadFile(ScopeFilePath())
	return &Snapshot{
		Blob:     blob,
		UserName: userName,
		ScopeID:  strings.TrimSpace(string(scopeBytes)),
	}, nil
}

func ApplySnapshot(snap *Snapshot) error {
	if snap == nil || len(snap.Blob) == 0 {
		return errors.New("empty credential snapshot")
	}
	userName := snap.UserName
	if userName == "" {
		userName = "antigravity"
	}
	if err := writeOSCredential(TargetName, userName, snap.Blob); err != nil {
		return fmt.Errorf("write credential %s: %w", TargetName, err)
	}
	if snap.ScopeID != "" {
		scopePath := ScopeFilePath()
		if err := os.MkdirAll(filepath.Dir(scopePath), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(scopePath, []byte(snap.ScopeID), 0o600); err != nil {
			return fmt.Errorf("write credential-user-scope: %w", err)
		}
	}
	return nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "acc_" + hex.EncodeToString(b)
}

func (m *Manager) profilePath(id string) string {
	return filepath.Join(m.profilesDir, id)
}

func (m *Manager) List() ([]Profile, error) {
	if err := os.MkdirAll(m.profilesDir, 0o700); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(m.profilesDir)
	if err != nil {
		return nil, err
	}
	out := make([]Profile, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p, err := m.Get(e.Name())
		if err != nil {
			continue
		}
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt < out[j].CreatedAt
	})
	return out, nil
}

func (m *Manager) Get(id string) (*Profile, error) {
	dir := m.profilePath(id)
	data, err := os.ReadFile(filepath.Join(dir, "meta.json"))
	if err != nil {
		return nil, err
	}
	var p Profile
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if st, err := os.Stat(filepath.Join(dir, "cred_blob.bin")); err == nil && st.Size() > 0 {
		p.HasBlob = true
	}
	return &p, nil
}

func (m *Manager) CaptureCurrent(id, name, email, note string) (*Profile, error) {
	snap, err := ReadCurrentSnapshot()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC().Format(time.RFC3339)

	var p *Profile
	if id != "" {
		existing, err := m.Get(id)
		if err == nil {
			p = existing
		}
	}
	if p == nil {
		if id == "" {
			id = newID()
		}
		if strings.TrimSpace(name) == "" {
			name = "Account " + id[4:]
		}
		p = &Profile{
			ID:        id,
			Name:      strings.TrimSpace(name),
			Email:     strings.TrimSpace(email),
			Note:      strings.TrimSpace(note),
			CreatedAt: now,
		}
	} else {
		if strings.TrimSpace(name) != "" {
			p.Name = strings.TrimSpace(name)
		}
		if strings.TrimSpace(email) != "" {
			p.Email = strings.TrimSpace(email)
		}
		if note != "" {
			p.Note = strings.TrimSpace(note)
		}
	}
	p.ScopeID = snap.ScopeID
	p.HasBlob = len(snap.Blob) > 0
	p.UpdatedAt = now
	p.LastUsedAt = now

	if err := m.saveProfileData(p, snap); err != nil {
		return nil, err
	}
	return p, nil
}

func (m *Manager) RefreshSnapshot(id string) error {
	p, err := m.Get(id)
	if err != nil {
		return err
	}
	snap, err := ReadCurrentSnapshot()
	if err != nil {
		return err
	}
	p.ScopeID = snap.ScopeID
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	p.HasBlob = len(snap.Blob) > 0
	return m.saveProfileData(p, snap)
}

func (m *Manager) LoadSnapshot(id string) (*Snapshot, error) {
	dir := m.profilePath(id)
	blob, err := os.ReadFile(filepath.Join(dir, "cred_blob.bin"))
	if err != nil {
		return nil, fmt.Errorf("read profile blob: %w", err)
	}
	userBytes, _ := os.ReadFile(filepath.Join(dir, "cred_user.txt"))
	scopeBytes, _ := os.ReadFile(filepath.Join(dir, "credential-user-scope"))
	return &Snapshot{
		Blob:     blob,
		UserName: strings.TrimSpace(string(userBytes)),
		ScopeID:  strings.TrimSpace(string(scopeBytes)),
	}, nil
}

func (m *Manager) UpdateMeta(id, name, email, note string) (*Profile, error) {
	p, err := m.Get(id)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(name) != "" {
		p.Name = strings.TrimSpace(name)
	}
	p.Email = strings.TrimSpace(email)
	p.Note = strings.TrimSpace(note)
	p.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if err := m.saveMeta(p); err != nil {
		return nil, err
	}
	return p, nil
}

func (m *Manager) MarkUsed(id string) error {
	p, err := m.Get(id)
	if err != nil {
		return err
	}
	p.LastUsedAt = time.Now().UTC().Format(time.RFC3339)
	return m.saveMeta(p)
}

func (m *Manager) Delete(id string) error {
	if id == "" || strings.Contains(id, "..") || strings.ContainsAny(id, `/\`) {
		return errors.New("invalid profile id")
	}
	return os.RemoveAll(m.profilePath(id))
}

func (m *Manager) saveProfileData(p *Profile, snap *Snapshot) error {
	dir := m.profilePath(p.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "cred_blob.bin"), snap.Blob, 0o600); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "cred_user.txt"), []byte(snap.UserName), 0o600); err != nil {
		return err
	}
	if snap.ScopeID != "" {
		if err := os.WriteFile(filepath.Join(dir, "credential-user-scope"), []byte(snap.ScopeID), 0o600); err != nil {
			return err
		}
	}
	return m.saveMeta(p)
}

func (m *Manager) saveMeta(p *Profile) error {
	dir := m.profilePath(p.ID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "meta.json"), data, 0o600)
}
