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

const settingsFile = "settings.json"

// Path is the settings file of the current user.
func Path() string { return pathOf(settingsFile) }

func pathOf(name string) string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "acerctl", name)
}

// Load reads the settings; errors give the defaults.
func Load() Settings {
	var settings Settings
	_ = LoadFile(settingsFile, &settings)
	return settings
}

// Save writes the settings.
func Save(settings Settings) error { return SaveFile(settingsFile, settings) }

// LoadFile reads a JSON file kept beside the settings.
func LoadFile(name string, value interface{}) error {
	data, err := os.ReadFile(pathOf(name))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, value)
}

// SaveFile writes a JSON file beside the settings, atomically.
func SaveFile(name string, value interface{}) error {
	path := pathOf(name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
