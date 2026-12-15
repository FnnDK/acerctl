package hw

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// simModel is what Simulate gives one model.
type simModel struct {
	product, bios      string
	profiles           []string
	hasKeyboardTimeout bool // single-colour backlight timeout (acer-wmi-extras)
	lights             []LightDevice
	initial            map[string]LightState // what the readable devices report at start
}

var (
	predatorProfiles = []string{"low-power", "quiet", "balanced", "balanced-performance", "performance"}
	ecEffects        = []string{"static", "breathing", "neon", "wave", "shifting", "zoom", "meteor", "twinkling"}
	lightbarEffects  = []string{"static", "breathing", "neon", "wave", "twinkling"}
	leftRight        = []string{"left", "right"}
)

// simModels are the models Simulate knows. The ANV15-52 values were read
// from the real machine. The two Predators follow what public sources report
// (docs/firmware-wmi.md §11), not a machine we could test:
//   - PHN16-72: 4-zone keyboard (methods 6/20, target 1) and logo (method 20,
//     target 2, the light bar channel of other models);
//   - PH16-71: USB keyboard that cannot be read back, and a light bar
//     (method 20, target 2); no single-colour backlight timeout.
var simModels = map[string]simModel{
	"ANV15-52": {
		product: "Nitro ANV15-52", bios: "V1.31",
		profiles:           []string{"low-power", "quiet", "balanced", "balanced-performance"},
		hasKeyboardTimeout: true,
	},
	"PHN16-72": {
		product: "Predator PHN16-72", bios: "V1.31",
		profiles: predatorProfiles, hasKeyboardTimeout: true,
		lights: []LightDevice{
			{ID: "keyboard", Effects: ecEffects, Zones: 4, Speed: Range{1, 9}, Directions: leftRight, Readback: true},
			{ID: "logo", Effects: lightbarEffects, Speed: Range{1, 5}, Directions: leftRight, Readback: true},
		},
		initial: map[string]LightState{
			"keyboard": {Effect: "static", Brightness: 80, Colors: []string{"#00a2ff", "#3d7bff", "#7a54ff", "#b833ff"}},
			"logo":     {Effect: "static", Brightness: 100, Colors: []string{"#00a2ff"}},
		},
	},
	"PH16-71": {
		product: "Predator PH16-71", bios: "V1.31",
		profiles: predatorProfiles,
		lights: []LightDevice{
			{ID: "keyboard", Effects: []string{"static", "breathing", "wave", "snake", "ripple", "rainbow", "rain",
				"lightning", "spot", "stars", "fireball", "snow", "heartbeat"}, Speed: Range{1, 9}, Directions: leftRight},
			{ID: "lightbar", Effects: lightbarEffects, Speed: Range{1, 5}, Directions: leftRight, Readback: true},
		},
		initial: map[string]LightState{
			"lightbar": {Effect: "breathing", Speed: 3, Brightness: 100, Colors: []string{"#00a2ff"}},
		},
	},
}

// SimModels lists the model names Simulate accepts.
func SimModels() []string {
	out := make([]string, 0, len(simModels))
	for name := range simModels {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// Simulate returns an in-memory Hardware with the capabilities of a known
// model (simModels), for developing clients without the hardware.
func Simulate(model string) (*Hardware, error) {
	spec, ok := simModels[model]
	if !ok {
		return nil, fmt.Errorf("unknown simulated model %q (%s)", model, strings.Join(SimModels(), ", "))
	}
	simulated := &sim{
		profiles: spec.profiles,
		profile:  "balanced",
		fans:     map[string]FanState{"cpu": {RPM: 2100, Mode: "auto"}, "gpu": {RPM: 0, Mode: "auto"}},
		timeout:  30, usb: 30, hasChargeLimit: true,
		power:  Power{Source: "ac", Percent: 80},
		lights: map[string]LightState{},
	}
	for id, state := range spec.initial {
		simulated.lights[id] = state
	}
	hardware := &Hardware{
		Model: map[string]interface{}{"vendor": "Acer", "product": spec.product + " (simulated)", "bios": spec.bios,
			"kernel": "simulated", "modules": map[string]string{"acer_wmi": "sim", "acer_wmi_extras": "sim", "acer_wmi_battery": "sim"}},
		Profiles: simulated, Fans: simulated, Thermal: simulated, USB: simUSB{simulated}, BatteryCtl: simulated, Battery: simulated, GPU: simulated, SenseKey: true,
	}
	if spec.hasKeyboardTimeout {
		hardware.Keyboard = simulated
	}
	if len(spec.lights) > 0 {
		hardware.Lights = simLights{simulated, spec.lights}
	}
	return hardware, nil
}

type sim struct {
	mu             sync.Mutex
	profiles       []string
	profile        string
	fans           map[string]FanState
	timeout        uint32
	isOn           bool
	usb            uint32
	hasChargeLimit bool
	isCalibrating  bool
	power          Power
	lights         map[string]LightState
}

func (s *sim) Supported() []string { return s.profiles }
func (s *sim) FromFirmware() bool  { return true }
func (s *sim) Current() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.profile, nil
}
func (s *sim) Set(profile string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.profile = profile
	return nil
}

func (s *sim) IDs() []string      { return []string{"cpu", "gpu"} }
func (s *sim) Controllable() bool { return true }
func (s *sim) Range(string) Range { return Range{0, 100} }
func (s *sim) State() (map[string]FanState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]FanState{}
	for id, fan := range s.fans {
		out[id] = fan
	}
	return out, nil
}
func (s *sim) RPM() (map[string]uint32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]uint32{}
	for id, fan := range s.fans {
		out[id] = fan.RPM
	}
	return out, nil
}
func (s *sim) forEachFan(id string, change func(state *FanState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == "all" {
		for fanID := range s.fans {
			state := s.fans[fanID]
			change(&state)
			s.fans[fanID] = state
		}
		return nil
	}
	state, ok := s.fans[id]
	if !ok {
		return fmt.Errorf("unknown fan %q", id)
	}
	change(&state)
	s.fans[id] = state
	return nil
}
func (s *sim) SetMode(id, mode string) error {
	return s.forEachFan(id, func(state *FanState) {
		state.Mode = mode
		switch mode {
		case "max":
			state.RPM = 5800
		case "auto":
			state.RPM = 2100
		}
	})
}
func (s *sim) SetSpeed(id string, percent uint32) error {
	return s.forEachFan(id, func(state *FanState) { state.Mode = "manual"; state.Speed = percent; state.RPM = 1200 + percent*46 })
}
func (s *sim) Temps() (map[string]float64, error) {
	return map[string]float64{"cpu": 52, "gpu": 0, "external": 43}, nil
}

func (s *sim) Timeouts() []uint32              { return []uint32{0, 30} }
func (s *sim) Timeout() (uint32, error)        { return s.timeout, nil }
func (s *sim) SetTimeout(seconds uint32) error { s.timeout = seconds; return nil }
func (s *sim) On() (bool, error)               { return s.isOn, nil }
func (s *sim) Values() []uint32                { return []uint32{0, 10, 20, 30} }
func (s *sim) Get() (uint32, error)            { return s.usb, nil }
func (s *sim) SetUSB(percent uint32) error     { s.usb = percent; return nil }
func (s *sim) HasChargeLimit() bool            { return true }
func (s *sim) HasCalibration() bool            { return true }
func (s *sim) ChargeLimit() (bool, error)      { return s.hasChargeLimit, nil }
func (s *sim) SetChargeLimit(isOn bool) error {
	s.hasChargeLimit = isOn
	return nil
}
func (s *sim) Calibrating() (bool, error)     { return s.isCalibrating, nil }
func (s *sim) SetCalibrating(isOn bool) error { s.isCalibrating = isOn; return nil }
func (s *sim) HasSensors() bool               { return true }
func (s *sim) Power() (Power, error)          { return s.power, nil }
func (s *sim) Health() (Health, error) {
	return Health{Cycles: 41, Full: 54_000_000, Design: 57_480_000, Status: "Not charging",
		Voltage: 16440, Current: 0, Temp: 25.6}, nil
}
func (s *sim) Sample() (GPUSample, error) {
	return GPUSample{Temp: 41, Usage: 3, Clock: 210, MemClock: 405, Power: 7.5}, nil
}

// Set implements USBCharging.Set; the Profiles.Set method above has the same
// Go name, so the USB variant is exposed through this wrapper type.
type simUSB struct{ *sim }

func (u simUSB) Set(percent uint32) error { return u.SetUSB(percent) }
func (u simUSB) Values() []uint32         { return u.sim.Values() }
func (u simUSB) Get() (uint32, error) {
	return u.sim.Get()
}

// simLights is the Lighting of a simulated model: it keeps what was set and
// answers like the firmware, including the USB keyboard that cannot be read.
type simLights struct {
	*sim
	devices []LightDevice
}

func (l simLights) Devices() []LightDevice { return l.devices }

func (l simLights) device(id string) (LightDevice, error) {
	for _, device := range l.devices {
		if device.ID == id {
			return device, nil
		}
	}
	return LightDevice{}, fmt.Errorf("unknown lighting device %q", id)
}

func (l simLights) Get(id string) (LightState, error) {
	device, err := l.device(id)
	if err != nil {
		return LightState{}, err
	}
	if !device.Readback {
		return LightState{}, ErrNoReadback
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	state, ok := l.lights[id]
	if !ok {
		return device.Default(), nil
	}
	return state, nil
}

func (l simLights) Set(id string, state LightState) error {
	device, err := l.device(id)
	if err != nil {
		return err
	}
	if state, err = device.Normalize(state); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lights[id] = state
	return nil
}
