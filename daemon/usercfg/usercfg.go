// Package usercfg is the per-user settings file shared by the GUI and the
// session agent (acer-tray): ~/.config/acerctl/settings.json. System-wide
// choices (the Sense key action) live in the daemon instead.
package usercfg

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// Settings are the user's preferences; a missing file means the defaults.
type Settings struct {
	// TrayHidden hides the tray icon (shown by default).
	TrayHidden bool `json:"tray_hidden,omitempty"`
	// Lang is the language chosen in the GUI for the GUI and the tray: "pt" or
	// "en"; empty follows the system locale.
	Lang string `json:"lang,omitempty"`
	// UpdateNotified is the newest release the tray already announced.
	UpdateNotified string `json:"update_notified,omitempty"`
}

// Path is the settings file of the current user.
func Path() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "acerctl", "settings.json")
}

// Load reads the settings; errors give the defaults.
func Load() Settings {
	var settings Settings
	if data, err := os.ReadFile(Path()); err == nil {
		_ = json.Unmarshal(data, &settings)
	}
	return settings
}

// Save writes the settings atomically.
func Save(settings Settings) error {
	path := Path()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(settings, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
