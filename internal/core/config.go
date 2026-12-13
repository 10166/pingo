package core

import (
	"runtime"
	"time"
)

// HotkeyConfig holds user-configurable global accelerator strings.
type HotkeyConfig struct {
	Capture           string `json:"capture"`
	PinClipboard      string `json:"pin_clipboard"`
	QuickOCR          string `json:"quick_ocr"`
	ScrollCapture     string `json:"scroll_capture"`
	TogglePins        string `json:"toggle_pins"`
	ClearClickThrough string `json:"clear_click_through"`
}

// ExportConfig controls image saving and Retina scaling defaults.
type ExportConfig struct {
	SaveDir      string       `json:"save_dir"`
	NameTemplate string       `json:"name_template"`
	Format       ExportFormat `json:"format"`
	JPEGQuality  int          `json:"jpeg_quality"` // 1..100
	RetinaScale  bool         `json:"retina_scale"` // true = 2x native pixels, false = 1x logical
}

// HistoryConfig controls the low-memory LRU disk history store.
type HistoryConfig struct {
	Enabled    bool `json:"enabled"`
	MaxEntries int  `json:"max_entries"`
}

// AppearanceMode controls the UI appearance for windows that support light/dark themes.
type AppearanceMode string

const (
	AppearanceSystem AppearanceMode = "system"
	AppearanceLight  AppearanceMode = "light"
	AppearanceDark   AppearanceMode = "dark"
)

// UpdateConfig controls automatic GitHub Releases update checking and throttling.
type UpdateConfig struct {
	AutoCheck     bool      `json:"auto_check"`
	IntervalHours int       `json:"interval_hours"` // >= 24 (24 = daily, 72 = 3 days, 168 = weekly)
	LastCheckedAt time.Time `json:"last_checked_at,omitempty"`
	SkippedTag    string    `json:"skipped_tag,omitempty"`
}

// Config is the persistent user configuration stored locally.
type Config struct {
	Hotkeys             HotkeyConfig   `json:"hotkeys"`
	Export              ExportConfig   `json:"export"`
	History             HistoryConfig  `json:"history"`
	Appearance          AppearanceMode `json:"appearance"`
	Update              UpdateConfig   `json:"update"`
	LaunchAtLogin       bool           `json:"launch_at_login"`
	AutoCopyOnDone      bool           `json:"auto_copy_on_done"`
	PermissionGuideSeen bool           `json:"permission_guide_seen,omitempty"`
}

// DefaultConfig returns the PRD v1.2 default preferences.
func DefaultConfig() Config { return DefaultConfigFor(runtime.GOOS) }

// DefaultConfigFor keeps existing saved bindings independent of platform defaults.
func DefaultConfigFor(goos string) Config {
	mod := "Control"
	if goos == "windows" {
		mod = "Alt"
	}
	return Config{
		Hotkeys: HotkeyConfig{
			Capture:           mod + "+1",
			PinClipboard:      mod + "+2",
			QuickOCR:          mod + "+3",
			ScrollCapture:     mod + "+4",
			TogglePins:        mod + "+Shift+H",
			ClearClickThrough: mod + "+Shift+P",
		},
		Export: ExportConfig{
			SaveDir:      "~/Pictures/PinGo",
			NameTemplate: "PinGo_{date}_{time}",
			Format:       FormatPNG,
			JPEGQuality:  90,
			RetinaScale:  true,
		},
		History: HistoryConfig{
			Enabled:    true,
			MaxEntries: 30,
		},
		Appearance: AppearanceSystem,
		Update: UpdateConfig{
			AutoCheck:     true,
			IntervalHours: 24,
		},
		LaunchAtLogin:  false,
		AutoCopyOnDone: true,
	}
}

// HistoryEntry stores metadata for a disk-persisted screenshot item.
type HistoryEntry struct {
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"created_at"`
	Width     int       `json:"width"`
	Height    int       `json:"height"`
	FilePath  string    `json:"file_path"`
	ThumbPath string    `json:"thumb_path"`
	ByteSize  int64     `json:"byte_size"`
	AppName   string    `json:"app_name"`
}

// PermissionStatus reports macOS TCC permissions required by PinGo.
type PermissionStatus struct {
	ScreenRecording bool
	Accessibility   bool
}
