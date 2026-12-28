package hw

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
)

// simModel is what Simulate gives one model.
type simModel struct {
	product, bios      string
	profiles           []string // firmware profiles; none: no operating modes
	hasFans            bool     // acer_wmi's hwmon: fan control and the GPU and system temperatures
	hasGPU             bool     // NVIDIA dGPU read through NVML
	hasUSBCharging     bool     // USB charging while off (acer-wmi-extras)
	hasKeyboardTimeout bool     // single-colour backlight timeout (acer-wmi-extras)
	hasLCDOverdrive    bool     // panel overdrive switch (acer-wmi-extras)
	hasBootSound       bool     // boot animation and sound switch (acer-wmi-extras)
	lights             []LightDevice
	initial            map[string]LightState // what the readable devices report at start
	health             Health                // battery readings
}

var (
	// acerWMIChoices are the platform_profile choices mainline acer_wmi
	// registers, whatever the firmware offers (docs/firmware-wmi.md §8).
	acerWMIChoices   = []string{"low-power", "quiet", "balanced", "balanced-performance", "performance"}
	predatorProfiles = acerWMIChoices // the simulated Predators' firmware offers every mode
	nitroHealth      = Health{Cycles: 41, Full: 54_000_000, Design: 57_480_000, Status: "Not charging", Voltage: 16440, Temp: 25.6}
)

// simModels are the models Simulate knows. The ANV15-52 and AG15-71P values
// were read from the real machines (the AG15-71P has battery control only:
// no operating modes, fans, dGPU, USB charging or keyboard backlight). The
// Predators follow what public sources report (docs/firmware-wmi.md §11),
// not a machine we could test, with the ANV15-52's battery; their lighting
// devices are the real backends' (light_ec.go, light_usb.go):
//   - PHN16-72: 4-zone keyboard (methods 6/20, target 1) and logo (method 20,
//     target 2, the light bar channel of other models); LCD overdrive and
//     the boot animation and sound, which Linuwu-Sense offers on its Predator
//     models (docs/firmware-wmi.md §13, §4.1);
//   - PH16-71: USB keyboard that cannot be read back, and a light bar
//     (method 20, target 2); no single-colour backlight timeout;
//   - PH16-72: product photos show a light bar behind the lid and a lit lid
//     logo, so a mock with both: the PH16-71's keyboard and light bar and the
//     PHN16-72's logo (how its logo is reached is not known).
var simModels = map[string]simModel{
	"AG15-71P": {
		product: "Aspire AG15-71P", bios: "V1.13",
		health: Health{Full: 54_191_250, Design: 53_043_750, Status: "Not charging", Voltage: 12205, Temp: 26.9},
	},
	"ANV15-52": {
		product: "Nitro ANV15-52", bios: "V1.31",
		profiles: []string{"low-power", "quiet", "balanced", "balanced-performance"},
		hasFans:  true, hasGPU: true, hasUSBCharging: true, hasKeyboardTimeout: true,
		health: nitroHealth,
	},
	"PHN16-72": {
		product: "Predator PHN16-72", bios: "V1.31",
		profiles: predatorProfiles,
		hasFans:  true, hasGPU: true, hasUSBCharging: true, hasKeyboardTimeout: true, hasLCDOverdrive: true, hasBootSound: true,
		health: nitroHealth,
		lights: []LightDevice{
			ecKeyboardDevice(4),
			logoDevice,
		},
		initial: map[string]LightState{
			"keyboard": {Effect: "static", Brightness: 80, Colors: []string{"#00a2ff", "#3d7bff", "#7a54ff", "#b833ff"}},
			"logo":     {Effect: "static", Brightness: 100, Colors: []string{"#00a2ff"}},
		},
	},
	"PH16-71": {
		product: "Predator PH16-71", bios: "V1.31",
		profiles: predatorProfiles,
		hasFans:  true, hasGPU: true, hasUSBCharging: true,
		health: nitroHealth,
		lights: []LightDevice{usbKeyboardDevice, lightBarDevice},
		initial: map[string]LightState{
			"lightbar": {Effect: "breathing", Speed: 3, Brightness: 100, Colors: []string{"#00a2ff"}},
		},
	},
	"PH16-72": {
		product: "Predator PH16-72", bios: "V1.31",
		profiles: predatorProfiles,
		hasFans:  true, hasGPU: true, hasUSBCharging: true,
		health: nitroHealth,
		lights: []LightDevice{usbKeyboardDevice, lightBarDevice, logoDevice},
		initial: map[string]LightState{
			"lightbar": {Effect: "breathing", Speed: 3, Brightness: 100, Colors: []string{"#00a2ff"}},
			"logo":     {Effect: "static", Brightness: 100, Colors: []string{"#00a2ff"}},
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
		hasFans:  spec.hasFans,
		fans:     map[string]FanState{"cpu": {RPM: 2100, Mode: "auto"}, "gpu": {RPM: 0, Mode: "auto"}},
		timeout:  30, usb: 30, hasChargeLimit: true,
		power:  Power{Source: "ac", Percent: 80},
		health: spec.health,
		lights: map[string]LightState{},
		events: make(chan struct{}, 1),
	}
	for id, state := range spec.initial {
		simulated.lights[id] = state
	}
	hardware := &Hardware{
		Model: map[string]interface{}{"vendor": "Acer", "product": spec.product + " (simulated)", "bios": spec.bios,
			"kernel": "simulated", "modules": map[string]string{"acer_wmi": "sim", "acer_wmi_extras": "sim", "acer_wmi_battery": "sim"}},
		Thermal: simulated, BatteryCtl: simulated, Battery: simulated, SenseKey: true, Simulator: simulated,
	}
	if len(spec.profiles) > 0 {
		hardware.Profiles = simulated
		hardware.WMIEvents = simWMIEvents{simulated}
	}
	if spec.hasFans {
		hardware.Fans = simulated
	}
	if spec.hasGPU {
		hardware.GPU = simulated
	}
	if spec.hasUSBCharging {
		hardware.USB = simUSB{simulated}
	}
	if spec.hasKeyboardTimeout {
		hardware.Keyboard = simulated
	}
	if spec.hasLCDOverdrive {
		hardware.Overdrive = &simSwitch{}
	}
	if spec.hasBootSound {
		hardware.BootSound = &simSwitch{isOn: true} // on, as the firmware ships it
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
	hasFans        bool
	fans           map[string]FanState
	timeout        uint32
	isOn           bool
	usb            uint32
	hasChargeLimit bool
	isCalibrating  bool
	power          Power
	health         Health
	lights         map[string]LightState
	events         chan struct{} // WMI events
}

// Simulator does on a simulated machine what its hardware and kernel would
// do on their own, so clients can be checked without the hardware (the
// Simulation interface, docs/api-dbus.md §11).
type Simulator interface {
	// PressTurboKey does what acer_wmi does on a Turbo (mode) key press: the
	// next platform_profile choice, then the WMI event.
	PressTurboKey() error
	// SetPower plugs or unplugs the charger and sets the charge.
	SetPower(power Power)
}

func (s *sim) PressTurboKey() error {
	if len(s.profiles) == 0 {
		return fmt.Errorf("no thermal profiles: acer_wmi has no Turbo key handling here")
	}
	s.mu.Lock()
	// platform_profile_cycle(): the next of the driver's choices, wrapping
	next := acerWMIChoices[0]
	for i, choice := range acerWMIChoices {
		if choice == s.profile && i+1 < len(acerWMIChoices) {
			next = acerWMIChoices[i+1]
		}
	}
	s.profile = next
	s.mu.Unlock()
	select {
	case s.events <- struct{}{}:
	default:
	}
	return nil
}

func (s *sim) SetPower(power Power) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.power = power
}

// simWMIEvents is the WMIEvents of a simulated machine. Its own type: a
// Watch method on sim would make the profiles a ProfileWatcher too.
type simWMIEvents struct{ *sim }

func (e simWMIEvents) Watch(context.Context) <-chan struct{} { return e.events }

func (s *sim) Supported() []string { return s.profiles }
func (s *sim) FromFirmware() bool  { return true }
func (s *sim) FromProcessor() bool { return false }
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

// Temps follows the real backends: acer_wmi's hwmon on models with fans,
// otherwise the CPU package sensor alone (coretemp/k10temp).
func (s *sim) Temps() (map[string]float64, error) {
	if !s.hasFans {
		return map[string]float64{"cpu": 52}, nil
	}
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
func (s *sim) Power() (Power, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.power, nil
}
func (s *sim) Health() (Health, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	health := s.health
	switch {
	case s.power.Source == "battery":
		health.Status, health.Current = "Discharging", -1200
	case s.power.Percent < 80 || !s.hasChargeLimit && s.power.Percent < 100:
		health.Status, health.Current = "Charging", 2400
	}
	return health, nil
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

// simSwitch is a firmware on/off setting of a simulated model.
type simSwitch struct {
	mu   sync.Mutex
	isOn bool
}

func (s *simSwitch) IsOn() (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.isOn, nil
}
func (s *simSwitch) SetOn(isOn bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.isOn = isOn
	return nil
}

// simLights is the Lighting of a simulated model: it keeps what was set and
// answers like the firmware, including the USB keyboard that cannot be read.
type simLights struct {
	*sim
	devices []LightDevice
}

// Devices are the model's, the untested ones locked as on a machine
// without lighting_set (light_real.go).
func (l simLights) Devices() []LightDevice {
	devices := make([]LightDevice, len(l.devices))
	for i, device := range l.devices {
		device.Locked = slices.Contains(untestedLightDevices, device.ID)
		devices[i] = device
	}
	return devices
}

func (l simLights) device(id string) (LightDevice, error) {
	for _, device := range l.Devices() {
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

// Restore is Set: a simulated device never goes dark.
func (l simLights) Restore(id string, state LightState) error { return l.Set(id, state) }

func (l simLights) Set(id string, state LightState) error {
	device, err := l.device(id)
	if err != nil {
		return err
	}
	if device.Locked {
		return ErrLightingLocked
	}
	if state, err = device.Normalize(state); err != nil {
		return err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lights[id] = state
	return nil
}
