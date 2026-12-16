// Package state persists what does not live in the EC: the last thermal
// profile per power source, the fan setting and the lighting
// (docs/api-dbus.md §11).
package state

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/scenarios"
)

// DefaultPath is where the system daemon keeps its state.
const DefaultPath = "/var/lib/acerd/state.json"

// Fan is the remembered setting of one fan.
type Fan struct {
	Mode  string `json:"mode"`
	Speed uint32 `json:"speed,omitempty"`
}

// Data is the on-disk document.
type Data struct {
	ModeAC      string         `json:"mode_ac,omitempty"`
	ModeBattery string         `json:"mode_battery,omitempty"`
	Fans        map[string]Fan `json:"fans,omitempty"`
	// Lights is the last effect applied per lighting device: some firmware
	// forgets it at boot and on resume, and USB keyboards cannot be read.
	Lights map[string]hw.LightState `json:"lights,omitempty"`
	// Scenario is the active scenario ("" once something is changed by hand).
	Scenario string `json:"scenario,omitempty"`
	AppSync  bool   `json:"app_sync,omitempty"`
	// SenseKey is the chosen action of the Sense key ("app" or "cycle");
	// empty means the --sense-key default.
	SenseKey string `json:"sense_key,omitempty"`
	// LegacyNitroKey is SenseKey as saved before the rename (2026-10-13);
	// Load moves it over.
	LegacyNitroKey string `json:"nitro_key,omitempty"`
	// TurboKey is the chosen action of the Turbo key ("turbo" or "cycle");
	// empty means "turbo" where the firmware has Turbo. TurboKeySeen: a
	// press was recognised on this machine (nothing else tells it has the key).
	TurboKey     string `json:"turbo_key,omitempty"`
	TurboKeySeen bool   `json:"turbo_key_seen,omitempty"`
	// ModeBeforeTurbo is the last mode other than Turbo chosen on AC, where
	// the Turbo key goes back to.
	ModeBeforeTurbo string `json:"mode_before_turbo,omitempty"`
	// While App Sync holds a scenario: what to go back to and which
	// scenario it applied (if Scenario differs, the user took over).
	SyncRevert  *scenarios.Scenario `json:"app_sync_revert,omitempty"`
	SyncApplied string              `json:"app_sync_applied,omitempty"`
	// ManualRevert is the setting from before the first scenario applied
	// with Scenarios.Apply, for Scenarios.Deactivate; a manual change of a
	// setting drops it.
	ManualRevert *scenarios.Scenario `json:"scenario_revert,omitempty"`
	// Updates: the daily check (off unless the user turns it on), when it
	// last answered and the newest signed release it saw.
	UpdateAutoCheck bool   `json:"update_auto_check,omitempty"`
	UpdateChecked   int64  `json:"update_checked,omitempty"`
	UpdateLatest    string `json:"update_latest,omitempty"`
	UpdateURL       string `json:"update_url,omitempty"`
}

// Store is a Data with a file behind it.
type Store struct {
	mu   sync.Mutex
	path string
	Data Data
}

// Load reads the file if it exists; a missing file is an empty state.
func Load(path string) *Store {
	store := &Store{path: path}
	contents, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("state: cannot read", "path", path, "err", err)
		}
		return store
	}
	if err := json.Unmarshal(contents, &store.Data); err != nil {
		slog.Warn("state: ignoring corrupt file", "path", path, "err", err)
		store.Data = Data{}
	}
	if store.Data.LegacyNitroKey != "" {
		if store.Data.SenseKey == "" {
			store.Data.SenseKey = store.Data.LegacyNitroKey
		}
		store.Data.LegacyNitroKey = ""
	}
	return store
}

// Update applies change under the lock and writes the file.
func (s *Store) Update(change func(data *Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.Data)
	if s.path == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		slog.Warn("state: mkdir", "err", err)
		return
	}
	encoded, _ := json.MarshalIndent(s.Data, "", "  ")
	tempPath := s.path + ".tmp"
	if err := os.WriteFile(tempPath, encoded, 0o644); err != nil {
		slog.Warn("state: write", "err", err)
		return
	}
	if err := os.Rename(tempPath, s.path); err != nil {
		slog.Warn("state: rename", "err", err)
	}
}

// ModeFor returns the remembered profile for a power source.
func (s *Store) ModeFor(source string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if source == "battery" {
		return s.Data.ModeBattery
	}
	return s.Data.ModeAC
}

// FansSnapshot returns a copy of the remembered fan settings.
func (s *Store) FansSnapshot() map[string]Fan {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]Fan, len(s.Data.Fans))
	for id, fan := range s.Data.Fans {
		out[id] = fan
	}
	return out
}

// LightsSnapshot returns a copy of the remembered lighting.
func (s *Store) LightsSnapshot() map[string]hw.LightState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]hw.LightState, len(s.Data.Lights))
	for id, light := range s.Data.Lights {
		out[id] = light
	}
	return out
}

// View runs read on a copy of the data under the lock.
func (s *Store) View(read func(data Data)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	read(s.Data)
}
