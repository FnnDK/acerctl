// Package scenarios keeps the saved scenarios (docs/api-dbus.md §9): a
// thermal profile per power source, the fans, the keyboard timeout and the
// executables that trigger the scenario through App Sync.
package scenarios

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
)

// Fan is the setting of one fan inside a scenario.
type Fan struct {
	Mode  string `json:"mode"`
	Speed uint32 `json:"speed,omitempty"`
}

// Scenario is one saved scenario; every field but Name is optional.
type Scenario struct {
	Name        string         `json:"name"`
	ModeAC      string         `json:"mode_ac,omitempty"`
	ModeBattery string         `json:"mode_battery,omitempty"`
	Fans        map[string]Fan `json:"fans,omitempty"`
	KbdTimeout  *uint32        `json:"kbd_timeout_s,omitempty"`
	Apps        []string       `json:"apps,omitempty"`
}

// Limits is what the hardware accepts, used to validate a scenario.
type Limits struct {
	Profiles    []string
	FanIDs      []string
	FanRange    func(id string) (min, max uint32)
	KbdTimeouts []uint32
}

// Validate checks a scenario against the hardware and normalises Apps to
// lower-case basenames.
func (s *Scenario) Validate(limits Limits) error {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return errors.New("name is required")
	}
	for _, profile := range []string{s.ModeAC, s.ModeBattery} {
		if profile != "" && !contains(limits.Profiles, profile) {
			return fmt.Errorf("profile %q not in %v", profile, limits.Profiles)
		}
	}
	for id, fan := range s.Fans {
		if !contains(limits.FanIDs, id) {
			return fmt.Errorf("unknown fan %q (ids: %v)", id, limits.FanIDs)
		}
		switch fan.Mode {
		case "auto", "max":
			fan.Speed = 0
			s.Fans[id] = fan
		case "manual":
			if min, max := limits.FanRange(id); fan.Speed < min || fan.Speed > max {
				return fmt.Errorf("%d%% is outside the %s range %d-%d", fan.Speed, id, min, max)
			}
		default:
			return fmt.Errorf("unknown fan mode %q (auto, max, manual)", fan.Mode)
		}
	}
	if s.KbdTimeout != nil {
		isAllowed := false
		for _, timeout := range limits.KbdTimeouts {
			isAllowed = isAllowed || timeout == *s.KbdTimeout
		}
		if !isAllowed {
			return fmt.Errorf("keyboard timeout %d not in %v", *s.KbdTimeout, limits.KbdTimeouts)
		}
	}
	apps := []string{}
	for _, app := range s.Apps {
		if app = NormalizeApp(app); app != "" && !contains(apps, app) {
			apps = append(apps, app)
		}
	}
	s.Apps = apps
	return nil
}

// NormalizeApp turns "C:\Games\Foo.exe" or "/usr/bin/foo" into "foo.exe"/"foo".
func NormalizeApp(app string) string {
	app = strings.TrimSpace(app)
	if i := strings.LastIndexAny(app, `/\`); i >= 0 {
		app = app[i+1:]
	}
	return strings.ToLower(app)
}

// Store is the list of scenarios with a file behind it.
type Store struct {
	mu   sync.Mutex
	path string
	list []Scenario
	apps []appEntry // index for ForApp, rebuilt on every change
}

type appEntry struct{ app, scenario string }

// Load reads the file if it exists; a missing file is an empty list.
func Load(path string) *Store {
	store := &Store{path: path}
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("scenarios: cannot read", "path", path, "err", err)
		}
		return store
	}
	if err := json.Unmarshal(data, &store.list); err != nil {
		slog.Warn("scenarios: ignoring corrupt file", "path", path, "err", err)
		store.list = nil
	}
	store.index()
	return store
}

// index lists every app with its scenario, scenarios in name order.
func (s *Store) index() {
	sorted := append([]Scenario(nil), s.list...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	s.apps = s.apps[:0]
	for _, scenario := range sorted {
		for _, app := range scenario.Apps {
			s.apps = append(s.apps, appEntry{app, scenario.Name})
		}
	}
}

// List returns a copy sorted by name.
func (s *Store) List() []Scenario {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]Scenario(nil), s.list...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Get finds a scenario by name.
func (s *Store) Get(name string) (Scenario, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, scenario := range s.list {
		if scenario.Name == name {
			return scenario, true
		}
	}
	return Scenario{}, false
}

// Put creates or replaces a scenario by name.
func (s *Store) Put(scenario Scenario) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].Name == scenario.Name {
			s.list[i] = scenario
			return s.write()
		}
	}
	s.list = append(s.list, scenario)
	return s.write()
}

// Delete removes a scenario; false when there was none.
func (s *Store) Delete(name string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.list {
		if s.list[i].Name == name {
			s.list = append(s.list[:i], s.list[i+1:]...)
			return true, s.write()
		}
	}
	return false, nil
}

// ForApp returns the name of the first scenario (by name) listing one of
// the given process names and the entry of its list that matched, or "", "".
// It runs on every exec in the system.
func (s *Store) ForApp(names []string) (scenario, app string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, entry := range s.apps {
		for _, name := range names {
			if MatchApp(entry.app, name) {
				return entry.scenario, entry.app
			}
		}
	}
	return "", ""
}

// MatchApp compares a normalised app entry with a process name: case-
// insensitive, ".exe" optional on either side, and a 15-character comm
// (TASK_COMM_LEN) matches by prefix.
func MatchApp(app, name string) bool {
	name = strings.ToLower(name)
	if name == "" || app == "" {
		return false
	}
	appStem, nameStem := strings.TrimSuffix(app, ".exe"), strings.TrimSuffix(name, ".exe")
	if appStem == nameStem {
		return true
	}
	return len(name) == 15 && strings.HasPrefix(app, name)
}

func (s *Store) write() error {
	s.index()
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, _ := json.MarshalIndent(s.list, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func contains(list []string, item string) bool {
	for _, element := range list {
		if element == item {
			return true
		}
	}
	return false
}
