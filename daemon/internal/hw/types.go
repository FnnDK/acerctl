package hw

import (
	"context"
	"math"
)

// Power is the current power source and battery charge.
type Power struct {
	Source  string // "ac" or "battery"
	Percent uint32
}

// FanState mirrors one fan of Fans.State.
type FanState struct {
	RPM   uint32
	Mode  string // auto, max, manual
	Speed uint32 // percent, meaningful in manual
}

// Range is the manual speed range of one fan, in percent.
type Range struct {
	Min, Max uint32
}

// Health is what Battery.Health exposes.
type Health struct {
	Cycles  uint32
	Full    uint64 // µWh
	Design  uint64 // µWh
	Status  string
	Voltage uint32  // mV, 0 if unknown
	Current int32   // mA
	Temp    float64 // °C, NaN if there is no sensor
}

// Profiles is the thermal profile backend (platform_profile).
type Profiles interface {
	Supported() []string
	FromFirmware() bool
	// FromProcessor: the modes are the processor driver's, not Acer's.
	FromProcessor() bool
	Current() (string, error)
	Set(profile string) error
}

// ProfileWatcher is implemented by profile backends that can signal a
// change of platform_profile without polling (sysfs_notify + poll()).
type ProfileWatcher interface {
	// Watch delivers one token per notification until ctx is done.
	Watch(ctx context.Context) <-chan struct{}
}

// Fans is the hwmon fan backend.
type Fans interface {
	IDs() []string
	Controllable() bool
	Range(id string) Range
	// State reads RPM, mode and speed. Mode and speed go through WMI/SMM
	// (~23 ms per fan on the ANV15-52); RPM alone is an EC read (~0.2 ms).
	State() (map[string]FanState, error)
	// RPM reads only the speeds, for the frequent refreshes.
	RPM() (map[string]uint32, error)
	SetMode(id, mode string) error
	SetSpeed(id string, percent uint32) error
}

// Thermal reads the firmware temperature sensors.
type Thermal interface {
	Temps() (map[string]float64, error) // cpu, gpu, external
}

// Keyboard is the single-colour keyboard backlight (acer-wmi-extras).
type Keyboard interface {
	Timeouts() []uint32
	Timeout() (uint32, error)
	SetTimeout(seconds uint32) error
	On() (bool, error)
}

// USBCharging is the off-state USB charger (acer-wmi-extras).
type USBCharging interface {
	Values() []uint32
	Get() (uint32, error)
	Set(percent uint32) error
}

// Switch is a firmware setting that is only on or off (acer-wmi-extras):
// LCD overdrive, boot animation and sound.
type Switch interface {
	IsOn() (bool, error)
	SetOn(isOn bool) error
}

// BatteryControl is the charge limit and calibration (acer-wmi-battery).
type BatteryControl interface {
	HasChargeLimit() bool
	HasCalibration() bool
	ChargeLimit() (bool, error)
	SetChargeLimit(isOn bool) error
	Calibrating() (bool, error)
	SetCalibrating(isOn bool) error
}

// BatteryInfo is the generic power_supply view plus the acer_battery hwmon.
type BatteryInfo interface {
	Power() (Power, error)
	Health() (Health, error)
	HasSensors() bool
}

// GPUSample is one reading of the discrete GPU.
type GPUSample struct {
	Off             bool // runtime-suspended: not queried, other fields zero
	Temp            float64
	Usage           uint32
	Clock, MemClock uint32
	Power           float64
}

// GPU is the NVIDIA reader (NVML, nvidia-smi as fallback).
type GPU interface {
	Sample() (GPUSample, error)
}

// Hardware is everything Probe found. Nil fields are absent backends.
type Hardware struct {
	Model      map[string]interface{}
	Profiles   Profiles
	Fans       Fans
	Thermal    Thermal
	Keyboard   Keyboard
	Lights     Lighting
	USB        USBCharging
	Overdrive  Switch // LCD overdrive
	BootSound  Switch // boot animation and sound
	BatteryCtl BatteryControl
	Battery    BatteryInfo
	GPU        GPU
	SenseKey   bool
	WMIEvents  WMIEvents // events of acer_wmi's GUID, where the Turbo key arrives (wmievents.go)
	Setup      Setup     // system changes the app can make (setup.go)
	Simulator  Simulator // only on a simulated machine (sim.go)
}

// Capabilities builds the System.Capabilities dictionary from what was
// probed. Keys are only present when the backend exists.
func (h *Hardware) Capabilities() map[string]interface{} {
	capabilities := map[string]interface{}{}
	if h.Profiles != nil {
		capabilities["profiles"] = h.Profiles.Supported()
		capabilities["profiles_from_firmware"] = h.Profiles.FromFirmware()
		if h.Profiles.FromProcessor() {
			capabilities["processor_profiles"] = true
		}
	}
	if h.Fans != nil && h.Fans.Controllable() {
		ranges := map[string]Range{}
		for _, id := range h.Fans.IDs() {
			ranges[id] = h.Fans.Range(id)
		}
		capabilities["fans"] = map[string]interface{}{
			"ids":   h.Fans.IDs(),
			"modes": []string{"auto", "max", "manual"},
			"range": ranges,
			"curve": false,
		}
	}
	if h.Keyboard != nil {
		isRGB, zones := false, uint32(0)
		if h.Lights != nil {
			for _, device := range h.Lights.Devices() {
				if device.ID == "keyboard" {
					isRGB, zones = true, device.Zones
				}
			}
		}
		capabilities["kbd_backlight"] = map[string]interface{}{
			"timeouts": h.Keyboard.Timeouts(),
			"rgb":      isRGB,
			"zones":    zones,
		}
	}
	if h.Lights != nil {
		capabilities["lighting"] = lightCaps(h.Lights.Devices())
	}
	if h.USB != nil {
		capabilities["usb_charging"] = h.USB.Values()
	}
	if h.Overdrive != nil {
		capabilities["lcd_overdrive"] = true
	}
	if h.BootSound != nil {
		capabilities["boot_sound"] = true
	}
	if h.BatteryCtl != nil || (h.Battery != nil && h.Battery.HasSensors()) {
		batteryCapabilities := map[string]interface{}{
			"charge_limit": h.BatteryCtl != nil && h.BatteryCtl.HasChargeLimit(),
			"calibration":  h.BatteryCtl != nil && h.BatteryCtl.HasCalibration(),
			"sensors":      h.Battery != nil && h.Battery.HasSensors(),
		}
		capabilities["battery"] = batteryCapabilities
	}
	capabilities["gpu"] = map[string]interface{}{"nvml": h.GPU != nil, "oc": false}
	capabilities["cpu_power_limit"] = false
	capabilities["sense_key"] = h.SenseKey
	if product, ok := h.Model["product"].(string); ok {
		if hasNumpad, isKnown := Numpad(product); isKnown {
			capabilities["numpad"] = hasNumpad
		}
	}
	return capabilities
}

// NoTemp is the Health.Temp value when there is no battery sensor.
var NoTemp = math.NaN()
