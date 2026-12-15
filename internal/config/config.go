package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// CustomPresetConfig stores custom scrcpy mirror flags selected by the user.
type CustomPresetConfig struct {
	ScreenOff     bool   `json:"screenOff"`
	StayAwake     bool   `json:"stayAwake"`
	NoAudio       bool   `json:"noAudio"`
	Fullscreen    bool   `json:"fullscreen"`
	NewDisplay    string `json:"newDisplay"`
	KeepVDContent bool   `json:"keepVdContent"`
	GamepadUHID   bool   `json:"gamepadUhid"`
	AudioSource   string `json:"audioSource"`
	VideoCodec    string `json:"videoCodec"`
	StartApp      string `json:"startApp"`
	MaxFPS        int    `json:"maxFps"`
	MaxSize       int    `json:"maxSize"`
	BitrateMbps   int    `json:"bitrateMbps"`
}

// QuickNote represents a locally saved URL or text snippet sent to/from the phone.
type QuickNote struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	Kind      string `json:"kind"` // "url" or "text"
	CreatedAt string `json:"createdAt"`
}

// Config holds persisted desktop preferences and quick notes.
type Config struct {
	ToolsDir          string             `json:"toolsDir"`
	PullDir           string             `json:"pullDir"`
	Theme             string             `json:"theme"`
	AutoStopGnirehtet bool               `json:"autoStopGnirehtet"`
	ActivePreset      string             `json:"activePreset"`
	CustomPreset      CustomPresetConfig `json:"customPreset"`
	QuickNotes        []QuickNote        `json:"quickNotes"`
}

// Store provides thread-safe atomic persistence for RelayDeck Config.
type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

// DefaultPullDir returns the default download destination on desktop.
func DefaultPullDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "RelayDeckDownloads"
	}
	return filepath.Join(home, "Downloads", "RelayDeck")
}

// DefaultConfigPath returns the config file location under user config dir.
func DefaultConfigPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return "", errors.New("gagal menentukan folder konfigurasi")
	}
	return filepath.Join(dir, "RelayDeck", "config.json"), nil
}

func defaultConfig() Config {
	return Config{
		PullDir:           DefaultPullDir(),
		Theme:             "dark",
		AutoStopGnirehtet: true,
		ActivePreset:      "adem",
		CustomPreset: CustomPresetConfig{
			ScreenOff:   true,
			StayAwake:   true,
			NoAudio:     true,
			MaxFPS:      30,
			MaxSize:     1280,
			BitrateMbps: 4,
		},
		QuickNotes: []QuickNote{},
	}
}

// Open loads config from path (creating defaults on first run).
func Open(path string) (*Store, error) {
	s := &Store{
		path: path,
		cfg:  defaultConfig(),
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return nil, err
	}
	var loaded Config
	if err := json.Unmarshal(data, &loaded); err == nil {
		s.cfg = normalize(loaded)
	}
	return s, nil
}

func normalize(c Config) Config {
	def := defaultConfig()
	if c.PullDir == "" {
		c.PullDir = def.PullDir
	}
	if c.Theme != "light" && c.Theme != "dark" {
		c.Theme = def.Theme
	}
	switch c.ActivePreset {
	case "adem", "seimbang", "normal", "gaming", "desktop", "custom":
	default:
		c.ActivePreset = def.ActivePreset
	}
	if c.CustomPreset.MaxFPS <= 0 {
		c.CustomPreset.MaxFPS = def.CustomPreset.MaxFPS
	}
	if c.CustomPreset.MaxSize < 0 {
		c.CustomPreset.MaxSize = def.CustomPreset.MaxSize
	}
	if c.CustomPreset.BitrateMbps <= 0 {
		c.CustomPreset.BitrateMbps = def.CustomPreset.BitrateMbps
	}
	if c.QuickNotes == nil {
		c.QuickNotes = []QuickNote{}
	}
	return c
}

// Get returns a defensive copy of the current configuration.
func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.cfg
	out.QuickNotes = append([]QuickNote(nil), s.cfg.QuickNotes...)
	return out
}

// Update mutates configuration via fn and saves atomically to disk.
func (s *Store) Update(fn func(*Config)) (Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cfg
	next.QuickNotes = append([]QuickNote(nil), s.cfg.QuickNotes...)
	fn(&next)
	next = normalize(next)
	if err := s.saveLocked(next); err != nil {
		return s.cfg, err
	}
	s.cfg = next
	out := next
	out.QuickNotes = append([]QuickNote(nil), next.QuickNotes...)
	return out, nil
}

// AddQuickNote prepends a note/URL and trims history to 50 entries.
func (s *Store) AddQuickNote(text, kind string) (QuickNote, Config, error) {
	if kind != "url" {
		kind = "text"
	}
	note := QuickNote{
		ID:        newID(),
		Text:      text,
		Kind:      kind,
		CreatedAt: time.Now().Format("15:04 · 02 Jan"),
	}
	cfg, err := s.Update(func(c *Config) {
		filtered := make([]QuickNote, 0, len(c.QuickNotes)+1)
		filtered = append(filtered, note)
		for _, existing := range c.QuickNotes {
			if existing.Text == text && existing.Kind == kind {
				continue
			}
			filtered = append(filtered, existing)
			if len(filtered) >= 50 {
				break
			}
		}
		c.QuickNotes = filtered
	})
	return note, cfg, err
}

// DeleteQuickNote removes a note by ID.
func (s *Store) DeleteQuickNote(id string) (Config, error) {
	return s.Update(func(c *Config) {
		kept := make([]QuickNote, 0, len(c.QuickNotes))
		for _, n := range c.QuickNotes {
			if n.ID != id {
				kept = append(kept, n)
			}
		}
		c.QuickNotes = kept
	})
}

func (s *Store) saveLocked(c Config) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
