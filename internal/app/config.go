package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/10166/pingo/internal/core"
)

// DefaultConfigPath returns ~/Library/Application Support/PinGo/config.json.
func DefaultConfigPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, "Library", "Application Support", "PinGo", "config.json"), nil
}

// ConfigStore persists PinGo preferences to JSON on disk.
type ConfigStore struct {
	mu   sync.RWMutex
	path string
}

// NewConfigStore creates a ConfigStore backed by the specified file path.
func NewConfigStore(path string) *ConfigStore {
	return &ConfigStore{path: path}
}

// NewDefaultConfigStore creates a ConfigStore backed by DefaultConfigPath().
func NewDefaultConfigStore() (*ConfigStore, error) {
	p, err := DefaultConfigPath()
	if err != nil {
		return nil, err
	}
	return NewConfigStore(p), nil
}

// Path returns the backing config JSON file path.
func (s *ConfigStore) Path() string {
	return s.path
}

// Load reads config.json and merges missing fields with core.DefaultConfig().
// If the config file does not exist yet, it returns core.DefaultConfig() without error.
func (s *ConfigStore) Load() (core.Config, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	cfg := core.DefaultConfig()
	if s.path == "" {
		return cfg, errors.New("config path is empty")
	}

	data, err := os.ReadFile(s.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, fmt.Errorf("read config %q: %w", s.path, err)
	}

	if len(strings.TrimSpace(string(data))) == 0 {
		return cfg, nil
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return core.DefaultConfig(), fmt.Errorf("parse config %q: %w", s.path, err)
	}

	return sanitizeConfig(cfg), nil
}

// Save atomically writes cfg to disk, creating parent directories if needed.
func (s *ConfigStore) Save(cfg core.Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.path == "" {
		return errors.New("config path is empty")
	}
	cfg = sanitizeConfig(cfg)

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir %q: %w", dir, err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, ".config-*.json.tmp")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return fmt.Errorf("atomic rename config: %w", err)
	}
	cleanup = false
	return nil
}

func sanitizeConfig(cfg core.Config) core.Config {
	def := core.DefaultConfig()
	if strings.TrimSpace(cfg.Export.SaveDir) == "" {
		cfg.Export.SaveDir = def.Export.SaveDir
	}
	if strings.TrimSpace(cfg.Export.NameTemplate) == "" {
		cfg.Export.NameTemplate = def.Export.NameTemplate
	}
	if cfg.Export.JPEGQuality < 1 || cfg.Export.JPEGQuality > 100 {
		cfg.Export.JPEGQuality = def.Export.JPEGQuality
	}
	if cfg.History.MaxEntries < 0 {
		cfg.History.MaxEntries = def.History.MaxEntries
	}
	switch cfg.Appearance {
	case core.AppearanceSystem, core.AppearanceLight, core.AppearanceDark:
	default:
		cfg.Appearance = core.AppearanceSystem
	}
	if cfg.Update.IntervalHours < 24 {
		cfg.Update.IntervalHours = 24
	} else if cfg.Update.IntervalHours > 720 {
		cfg.Update.IntervalHours = 720
	}
	return cfg
}

// ExpandFilenameTemplate expands {date}, {time}, {app}, and {timestamp} placeholders
// and sanitizes invalid filename/path characters.
func ExpandFilenameTemplate(tmpl string, now time.Time, appName string) string {
	if strings.TrimSpace(tmpl) == "" {
		tmpl = core.DefaultConfig().Export.NameTemplate
	}
	if now.IsZero() {
		now = time.Now()
	}

	safeApp := sanitizeFilenameComponent(appName)
	if safeApp == "" {
		safeApp = "Screen"
	}

	repl := strings.NewReplacer(
		"{date}", now.Format("2006-01-02"),
		"{time}", now.Format("15-04-05"),
		"{timestamp}", now.Format("20060102-150405"),
		"{app}", safeApp,
	)
	expanded := repl.Replace(tmpl)
	expanded = sanitizeFilenameComponent(expanded)
	if expanded == "" {
		return "PinGo_" + now.Format("2006-01-02_15-04-05")
	}
	return expanded
}

func sanitizeFilenameComponent(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	for strings.Contains(s, "..") {
		s = strings.ReplaceAll(s, "..", "_")
	}
	var b strings.Builder
	b.Grow(len(s))
	prevUnderscore := false
	hasContent := false
	for _, r := range s {
		if unicode.IsControl(r) || r == '/' || r == '\\' || r == ':' || r == '*' ||
			r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			if !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
			continue
		}
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			hasContent = true
		}
		b.WriteRune(r)
		prevUnderscore = r == '_'
	}
	if !hasContent {
		return ""
	}
	return strings.Trim(b.String(), " ._")
}

// ConflictKind categorizes a detected hotkey conflict.
type ConflictKind string

const (
	ConflictDuplicatePinGo ConflictKind = "duplicate_pingo"
	ConflictMacOSSystem    ConflictKind = "macos_system"
)

// HotkeyConflict describes an internal duplicate or macOS system hotkey collision.
type HotkeyConflict struct {
	ActionA    string
	ActionB    string
	Normalized string
	Kind       ConflictKind
	Message    string
}

var macOSSystemHotkeys = map[string]string{
	"Shift+Cmd+3":         "macOS Screenshot (Save Full Screen)",
	"Shift+Cmd+4":         "macOS Screenshot (Save Selected Area)",
	"Shift+Cmd+5":         "macOS Screenshot & Recording Options",
	"Control+Shift+Cmd+3": "macOS Screenshot to Clipboard (Full Screen)",
	"Control+Shift+Cmd+4": "macOS Screenshot to Clipboard (Selected Area)",
	"Cmd+Q":               "macOS Quit Application",
	"Cmd+W":               "macOS Close Window",
	"Cmd+H":               "macOS Hide Application",
	"Cmd+M":               "macOS Minimize Window",
	"Cmd+Space":           "macOS Spotlight Search",
	"Option+Cmd+Space":    "macOS Finder Search Window",
	"Cmd+Tab":             "macOS Application Switcher",
	"Shift+Cmd+Tab":       "macOS Application Switcher (Reverse)",
	"Control+Cmd+Q":       "macOS Lock Screen",
	"Cmd+C":               "macOS System Copy",
	"Cmd+V":               "macOS System Paste",
	"Cmd+X":               "macOS System Cut",
	"Cmd+Z":               "macOS System Undo",
	"Shift+Cmd+Z":         "macOS System Redo",
	"Cmd+A":               "macOS Select All",
	"Cmd+S":               "macOS Save",
}

// NormalizeHotkey canonicalizes modifier aliases, ordering, and key casing
// (e.g. "ctrl + 1" -> "Control+1", "command+shift+4" -> "Shift+Cmd+4").
func NormalizeHotkey(acc string) string {
	acc = strings.TrimSpace(acc)
	if acc == "" {
		return ""
	}
	parts := strings.Split(acc, "+")
	mods := map[string]bool{}
	var key string

	for _, raw := range parts {
		tok := strings.TrimSpace(raw)
		if tok == "" {
			continue
		}
		switch strings.ToLower(tok) {
		case "ctrl", "control", "⌃":
			mods["Control"] = true
		case "opt", "option", "alt", "⌥":
			mods["Option"] = true
		case "shift", "⇧":
			mods["Shift"] = true
		case "cmd", "command", "super", "meta", "⌘":
			mods["Cmd"] = true
		default:
			key = normalizeKeyToken(tok)
		}
	}

	var ordered []string
	for _, m := range []string{"Control", "Option", "Shift", "Cmd"} {
		if mods[m] {
			ordered = append(ordered, m)
		}
	}
	if key != "" {
		ordered = append(ordered, key)
	}
	return strings.Join(ordered, "+")
}

func normalizeKeyToken(tok string) string {
	switch strings.ToLower(tok) {
	case "space", "spacebar":
		return "Space"
	case "tab":
		return "Tab"
	case "esc", "escape":
		return "Esc"
	case "return", "enter":
		return "Return"
	case "delete", "del", "backspace":
		return "Delete"
	case "up":
		return "Up"
	case "down":
		return "Down"
	case "left":
		return "Left"
	case "right":
		return "Right"
	default:
		if len(tok) == 1 {
			return strings.ToUpper(tok)
		}
		return strings.ToUpper(tok[:1]) + strings.ToLower(tok[1:])
	}
}

// DetectHotkeyConflicts checks for duplicate PinGo shortcuts and collisions with
// reserved macOS system shortcuts.
func DetectHotkeyConflicts(hk core.HotkeyConfig) []HotkeyConflict {
	type binding struct {
		name string
		raw  string
	}
	bindings := []binding{
		{name: "Capture", raw: hk.Capture},
		{name: "PinClipboard", raw: hk.PinClipboard},
		{name: "QuickOCR", raw: hk.QuickOCR},
		{name: "ScrollCapture", raw: hk.ScrollCapture},
		{name: "TogglePins", raw: hk.TogglePins},
		{name: "ClearClickThrough", raw: hk.ClearClickThrough},
	}

	var conflicts []HotkeyConflict
	seen := make(map[string]string, len(bindings))

	for _, b := range bindings {
		norm := NormalizeHotkey(b.raw)
		if norm == "" {
			continue
		}
		if prevAction, exists := seen[norm]; exists {
			conflicts = append(conflicts, HotkeyConflict{
				ActionA:    prevAction,
				ActionB:    b.name,
				Normalized: norm,
				Kind:       ConflictDuplicatePinGo,
				Message:    fmt.Sprintf("hotkey %s is assigned to both %s and %s", norm, prevAction, b.name),
			})
		} else {
			seen[norm] = b.name
		}

		if sysDesc, isSys := macOSSystemHotkeys[norm]; isSys {
			conflicts = append(conflicts, HotkeyConflict{
				ActionA:    b.name,
				ActionB:    sysDesc,
				Normalized: norm,
				Kind:       ConflictMacOSSystem,
				Message:    fmt.Sprintf("hotkey %s for %s conflicts with %s", norm, b.name, sysDesc),
			})
		}
	}

	sort.SliceStable(conflicts, func(i, j int) bool {
		if conflicts[i].Kind != conflicts[j].Kind {
			return conflicts[i].Kind < conflicts[j].Kind
		}
		if conflicts[i].ActionA != conflicts[j].ActionA {
			return conflicts[i].ActionA < conflicts[j].ActionA
		}
		return conflicts[i].ActionB < conflicts[j].ActionB
	})

	return conflicts
}
