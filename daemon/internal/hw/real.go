package hw

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	extrasDir                 = "/sys/devices/platform/acer-wmi-extras"
	batteryDriverDir          = "/sys/bus/wmi/drivers/acer-wmi-battery"
	platformProfileClassGlob  = "/sys/class/platform-profile/*/profile"
	platformProfileLegacyPath = "/sys/firmware/acpi/platform_profile"

	// The names drivers register their platform profile under.
	acerWMIProfileName = "acer-wmi"
	amdPMFProfileName  = "amd-pmf"
)

// Probe detects every backend on the running machine.
func Probe() *Hardware {
	hardware := &Hardware{Model: probeModel()}
	if profiles := probeProfiles(); profiles != nil {
		hardware.Profiles = profiles
		hardware.WMIEvents = probeWMIEvents() // acer_wmi acts on the Turbo key only with its platform profile
	} else if profiles := probeProcessorProfiles(); profiles != nil {
		hardware.Profiles = profiles
	}
	if fans := probeFans(); fans != nil {
		hardware.Fans = fans
		hardware.Thermal = fans
	} else if cpuThermal := probeCPUThermal(); cpuThermal != nil {
		hardware.Thermal = cpuThermal
	}
	if exists(filepath.Join(extrasDir, "kbd_backlight_timeout")) {
		hardware.Keyboard = &extrasKeyboard{}
	}
	if exists(filepath.Join(extrasDir, "usb_charging")) {
		hardware.USB = &extrasUSB{}
	}
	if exists(filepath.Join(extrasDir, "lcd_overdrive")) {
		hardware.Overdrive = extrasSwitch("lcd_overdrive")
	}
	if exists(filepath.Join(extrasDir, "boot_sound")) {
		hardware.BootSound = extrasSwitch("boot_sound")
	}
	if lights := probeLighting(); lights != nil {
		hardware.Lights = lights
	}
	if batteryControl := probeBatteryControl(); batteryControl != nil {
		hardware.BatteryCtl = batteryControl
	}
	hardware.Battery = probeBatteryInfo()
	if Root == "" { // NVML and nvidia-smi ask the driver, which a fixture tree does not have
		if gpu := probeNVML(); gpu != nil {
			hardware.GPU = gateRuntimePM(gpu)
		} else if gpu := probeGPU(); gpu != nil {
			hardware.GPU = gateRuntimePM(gpu) // nvidia-smi fallback
		}
	}
	hardware.SenseKey = probeSenseKey()
	hardware.Setup = realSetup{}
	slog.Info("probe done", "caps", hardware.Capabilities())
	return hardware
}

// ---- model / DMI -----------------------------------------------------------

func probeModel() map[string]interface{} {
	model := map[string]interface{}{}
	for key, file := range map[string]string{"vendor": "sys_vendor", "product": "product_name", "bios": "bios_version"} {
		if value, err := readStr("/sys/class/dmi/id/" + file); err == nil {
			model[key] = value
		}
	}
	if release, err := readStr("/proc/sys/kernel/osrelease"); err == nil {
		model["kernel"] = release
	}
	moduleVersions := map[string]string{}
	for _, name := range []string{"acer_wmi", "acer_wmi_extras", "acer_wmi_battery"} {
		dir := "/sys/module/" + name
		if !exists(dir) {
			moduleVersions[name] = "absent"
			continue
		}
		if version, err := readStr(dir + "/version"); err == nil {
			moduleVersions[name] = version
		} else {
			moduleVersions[name] = "loaded"
		}
	}
	model["modules"] = moduleVersions
	if text, err := readStr("/sys/module/acer_wmi/parameters/force_caps"); err == nil {
		if forceCaps, err := strconv.ParseInt(text, 0, 64); err == nil && forceCaps >= 0 {
			model["acer_wmi_caps"] = uint32(forceCaps)
		}
	}
	return model
}

// ---- thermal profiles ------------------------------------------------------

type sysfsProfiles struct {
	path           string
	supported      []string
	isFromFirmware bool
}

// profilesRetry bounds readSupported: right after boot the firmware can fail
// the supported-profiles call, and the driver's list it would fall back to
// offers every profile, Turbo included, whatever the firmware has.
var profilesRetry = struct {
	tries int
	delay time.Duration
}{5, 400 * time.Millisecond}

var profilesRead = readStr // replaced in tests

// readSupported reads acer-wmi-extras' supported_profiles, retrying errors
// that can pass; a missing file (module not loaded) and "not supported"
// (no profile mask in this firmware) are final.
func readSupported(path string) (string, error) {
	var supported string
	var err error
	for i := 0; i < profilesRetry.tries; i++ {
		if i > 0 {
			time.Sleep(profilesRetry.delay)
		}
		supported, err = profilesRead(path)
		if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.EOPNOTSUPP) {
			return supported, err
		}
		slog.Info("supported_profiles not readable yet", "attempt", i+1, "err", err)
	}
	return supported, err
}

// profilePathOf returns the platform profile a driver registered, "" without one.
func profilePathOf(driver string) string {
	for _, path := range glob(platformProfileClassGlob) {
		if name, err := readStr(filepath.Join(filepath.Dir(path), "name")); err == nil && name == driver {
			return path
		}
	}
	return ""
}

// acerProfilePath returns acer_wmi's platform profile, "" without one. Other
// drivers have theirs next to it: amd-pmf on AMD laptops, which accepts the
// same mode names but does not change the Acer mode. Kernels before 6.14 have
// a single profile and no class to tell whose it is.
func acerProfilePath() string {
	if len(glob(platformProfileClassGlob)) == 0 && exists(platformProfileLegacyPath) {
		return platformProfileLegacyPath
	}
	return profilePathOf(acerWMIProfileName)
}

func probeProfiles() *sysfsProfiles {
	path := acerProfilePath()
	if path == "" {
		return nil
	}
	profiles := &sysfsProfiles{path: path}
	supported, err := readSupported(filepath.Join(extrasDir, "supported_profiles"))
	if err == nil && supported != "" {
		profiles.supported = strings.Fields(supported)
		profiles.isFromFirmware = true
		return profiles
	}
	choices := filepath.Join(filepath.Dir(path), "choices")
	if path == platformProfileLegacyPath {
		choices = platformProfileLegacyPath + "_choices"
	}
	// err stays the supported_profiles one: it tells which warning applies
	if driverChoices, choicesErr := readStr(choices); choicesErr == nil {
		profiles.supported = strings.Fields(driverChoices)
		if errors.Is(err, fs.ErrNotExist) {
			slog.Warn("acer-wmi-extras absent: profile list comes from the driver, not the firmware", "profiles", profiles.supported)
		} else {
			slog.Warn("the firmware's profile list could not be read: profile list comes from the driver", "err", err, "profiles", profiles.supported)
		}
		return profiles
	}
	return nil
}

// processorProfiles are amd-pmf's: three sets of power and temperature limits
// of the AMD processor, which leave the fans alone. acerd offers them where the
// Acer firmware has no modes. The driver's performance goes by the name
// balanced-performance, since performance is Acer's Turbo in the API.
type processorProfiles struct{ *sysfsProfiles }

func probeProcessorProfiles() *processorProfiles {
	path := profilePathOf(amdPMFProfileName)
	if path == "" || !lacksAcerModes() {
		return nil
	}
	return &processorProfiles{&sysfsProfiles{path: path, supported: []string{"low-power", "balanced", "balanced-performance"}}}
}

// lacksAcerModes reports that the Acer firmware has no modes. Not knowing (no
// acer-wmi-extras to ask, a failing read) is false: the setup items then lead
// to the Acer modes, and the processor's would pass for them.
func lacksAcerModes() bool {
	if !exists("/sys/module/acer_wmi_extras") {
		return false
	}
	supported, err := readSupported(filepath.Join(extrasDir, "supported_profiles"))
	if err != nil {
		return errors.Is(err, fs.ErrNotExist) || errors.Is(err, unix.EOPNOTSUPP)
	}
	return supported == ""
}

func (pp *processorProfiles) FromProcessor() bool { return true }

// Current also translates quiet, which the driver takes from others and gives
// the limits of low-power.
func (pp *processorProfiles) Current() (string, error) {
	profile, err := pp.sysfsProfiles.Current()
	switch profile {
	case "performance":
		profile = "balanced-performance"
	case "quiet":
		profile = "low-power"
	}
	return profile, err
}

func (pp *processorProfiles) Set(profile string) error {
	if profile == "balanced-performance" {
		profile = "performance"
	}
	return pp.sysfsProfiles.Set(profile)
}

// Watch polls the class attribute and the legacy /sys/firmware/acpi file:
// writes through either path notify at least one of them. Every poll() wake
// re-reads the attribute (a WMI call, so under wmiMu) to re-arm it.
func (sp *sysfsProfiles) Watch(ctx context.Context) <-chan struct{} {
	events := make(chan struct{}, 1)
	var pollFds []unix.PollFd
	for _, path := range []string{sp.path, platformProfileLegacyPath} {
		if !exists(path) {
			continue
		}
		fd, err := unix.Open(rooted(path), unix.O_RDONLY|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		pollFds = append(pollFds, unix.PollFd{Fd: int32(fd), Events: unix.POLLPRI | unix.POLLERR})
	}
	if len(pollFds) == 0 {
		close(events)
		return events
	}
	rearm := func() {
		buffer := make([]byte, 64)
		wmiMu.Lock()
		for _, pollFd := range pollFds {
			_, _ = unix.Pread(int(pollFd.Fd), buffer, 0)
		}
		wmiMu.Unlock()
	}
	rearm()
	go func() {
		defer func() {
			for _, pollFd := range pollFds {
				_ = unix.Close(int(pollFd.Fd))
			}
			close(events)
		}()
		for ctx.Err() == nil {
			readyCount, err := unix.Poll(pollFds, 1000)
			if err != nil && err != unix.EINTR {
				slog.Warn("platform_profile poll failed", "err", err)
				return
			}
			if readyCount <= 0 {
				continue
			}
			for i := range pollFds {
				pollFds[i].Revents = 0
			}
			rearm()
			select {
			case events <- struct{}{}:
			default:
			}
		}
	}()
	return events
}

func (sp *sysfsProfiles) Supported() []string      { return sp.supported }
func (sp *sysfsProfiles) FromFirmware() bool       { return sp.isFromFirmware }
func (sp *sysfsProfiles) FromProcessor() bool      { return false }
func (sp *sysfsProfiles) Current() (string, error) { return readStr(sp.path) }

// Set writes the mode. With another driver's profile next to Acer's it goes
// through the ACPI file, which moves them all together: left on different
// ones, the kernel's cycle behind the mode key fails (docs/firmware-wmi.md
// §16). The file refuses a mode some driver lacks; then only Acer's changes.
func (sp *sysfsProfiles) Set(profile string) error {
	if len(glob(platformProfileClassGlob)) > 1 {
		err := writeStr(platformProfileLegacyPath, profile)
		if err == nil {
			return nil
		}
		slog.Warn("could not set every driver's platform profile, setting Acer's", "profile", profile, "err", err)
	}
	return writeStr(sp.path, profile)
}

// ---- fans and temperatures (hwmon "acer") ----------------------------------

type acerHwmon struct {
	dir    string
	ids    []string // in channel order: cpu=1, gpu=2
	hasPWM bool
}

var fanChannel = map[string]int{"cpu": 1, "gpu": 2}
var tempChannel = map[string]int{"cpu": 1, "gpu": 2, "external": 3}

func probeFans() *acerHwmon {
	dir := hwmonByName("acer")
	if dir == "" {
		return nil
	}
	hwmon := &acerHwmon{dir: dir}
	for _, id := range []string{"cpu", "gpu"} {
		if exists(filepath.Join(dir, fmt.Sprintf("fan%d_input", fanChannel[id]))) {
			hwmon.ids = append(hwmon.ids, id)
		}
	}
	hwmon.hasPWM = exists(filepath.Join(dir, "pwm1_enable"))
	return hwmon
}

func (ah *acerHwmon) IDs() []string      { return ah.ids }
func (ah *acerHwmon) Controllable() bool { return ah.hasPWM }
func (ah *acerHwmon) Range(string) Range { return Range{0, 100} }

func (ah *acerHwmon) RPM() (map[string]uint32, error) {
	out := map[string]uint32{}
	for _, id := range ah.ids {
		if rpm, err := readUint(filepath.Join(ah.dir, fmt.Sprintf("fan%d_input", fanChannel[id]))); err == nil {
			out[id] = uint32(rpm)
		}
	}
	return out, nil
}

func (ah *acerHwmon) State() (map[string]FanState, error) {
	out := map[string]FanState{}
	for _, id := range ah.ids {
		channel := fanChannel[id]
		state := FanState{Mode: "auto"}
		if rpm, err := readUint(filepath.Join(ah.dir, fmt.Sprintf("fan%d_input", channel))); err == nil {
			state.RPM = uint32(rpm)
		}
		if ah.hasPWM {
			switch enable, _ := readInt(filepath.Join(ah.dir, fmt.Sprintf("pwm%d_enable", channel))); enable {
			case 0:
				state.Mode = "max"
			case 1:
				state.Mode = "manual"
			default:
				state.Mode = "auto"
			}
			if pwm, err := readUint(filepath.Join(ah.dir, fmt.Sprintf("pwm%d", channel))); err == nil {
				state.Speed = uint32((pwm*100 + 127) / 255)
			}
		}
		out[id] = state
	}
	return out, nil
}

func (ah *acerHwmon) targets(id string) ([]string, error) {
	if id == "all" {
		return ah.ids, nil
	}
	for _, fanID := range ah.ids {
		if fanID == id {
			return []string{id}, nil
		}
	}
	return nil, fmt.Errorf("unknown fan %q", id)
}

func (ah *acerHwmon) SetMode(id, mode string) error {
	if !ah.hasPWM {
		return ErrAbsent
	}
	enable := map[string]string{"max": "0", "manual": "1", "auto": "2"}[mode]
	if enable == "" {
		return fmt.Errorf("unknown fan mode %q", mode)
	}
	ids, err := ah.targets(id)
	if err != nil {
		return err
	}
	for _, fanID := range ids {
		if err := writeStr(filepath.Join(ah.dir, fmt.Sprintf("pwm%d_enable", fanChannel[fanID])), enable); err != nil {
			return err
		}
	}
	return nil
}

func (ah *acerHwmon) SetSpeed(id string, percent uint32) error {
	if !ah.hasPWM {
		return ErrAbsent
	}
	ids, err := ah.targets(id)
	if err != nil {
		return err
	}
	pwmValue := strconv.FormatUint(uint64((percent*255+50)/100), 10)
	for _, fanID := range ids {
		channel := fanChannel[fanID]
		if enable, _ := readInt(filepath.Join(ah.dir, fmt.Sprintf("pwm%d_enable", channel))); enable != 1 {
			if err := writeStr(filepath.Join(ah.dir, fmt.Sprintf("pwm%d_enable", channel)), "1"); err != nil {
				return err
			}
		}
		if err := writeStr(filepath.Join(ah.dir, fmt.Sprintf("pwm%d", channel)), pwmValue); err != nil {
			return err
		}
	}
	return nil
}

func (ah *acerHwmon) Temps() (map[string]float64, error) {
	out := map[string]float64{}
	for id, channel := range tempChannel {
		if milliCelsius, err := readInt(filepath.Join(ah.dir, fmt.Sprintf("temp%d_input", channel))); err == nil {
			out[id] = float64(milliCelsius) / 1000
		}
	}
	return out, nil
}

// ---- CPU temperature without the acer hwmon --------------------------------

// cpuThermal reads the CPU package temperature from the CPU's own hwmon
// driver, for models whose firmware exposes no sensors through acer_wmi (the
// Aspire AG15-71P). temp1 is "Package id 0" on coretemp and Tctl on k10temp.
type cpuThermal struct{ input string }

func probeCPUThermal() *cpuThermal {
	for _, name := range []string{"coretemp", "k10temp"} {
		if dir := hwmonByName(name); dir != "" && exists(filepath.Join(dir, "temp1_input")) {
			return &cpuThermal{input: filepath.Join(dir, "temp1_input")}
		}
	}
	return nil
}

func (ct *cpuThermal) Temps() (map[string]float64, error) {
	milliCelsius, err := readInt(ct.input)
	if err != nil {
		return nil, err
	}
	return map[string]float64{"cpu": float64(milliCelsius) / 1000}, nil
}

// ---- acer-wmi-extras: keyboard timeout, USB charging, on/off switches ------

type extrasKeyboard struct{}

func (extrasKeyboard) Timeouts() []uint32 { return []uint32{0, 30} }
func (extrasKeyboard) Timeout() (uint32, error) {
	timeout, err := readUint(filepath.Join(extrasDir, "kbd_backlight_timeout"))
	return uint32(timeout), err
}
func (extrasKeyboard) SetTimeout(seconds uint32) error {
	return writeStr(filepath.Join(extrasDir, "kbd_backlight_timeout"), strconv.FormatUint(uint64(seconds), 10))
}
func (extrasKeyboard) On() (bool, error) {
	state, err := readInt(filepath.Join(extrasDir, "kbd_backlight_state"))
	return state != 0, err
}

type extrasUSB struct{}

func (extrasUSB) Values() []uint32 { return []uint32{0, 10, 20, 30} }
func (extrasUSB) Get() (uint32, error) {
	percent, err := readUint(filepath.Join(extrasDir, "usb_charging"))
	return uint32(percent), err
}
func (extrasUSB) Set(percent uint32) error {
	return writeStr(filepath.Join(extrasDir, "usb_charging"), strconv.FormatUint(uint64(percent), 10))
}

// extrasSwitch is a 0/1 attribute of acer-wmi-extras, named by its value
// (lcd_overdrive, boot_sound). The module creates each one only where the
// firmware answered its probe with a known state, and checks each write by
// reading it back.
type extrasSwitch string

func (attribute extrasSwitch) IsOn() (bool, error) {
	state, err := readInt(filepath.Join(extrasDir, string(attribute)))
	return state == 1, err
}
func (attribute extrasSwitch) SetOn(isOn bool) error {
	value := "0"
	if isOn {
		value = "1"
	}
	return writeStr(filepath.Join(extrasDir, string(attribute)), value)
}

// ---- acer-wmi-battery: charge limit, calibration ---------------------------

type wmiBattery struct {
	hasLimit, hasCalibration bool
	upower                   *upowerLimit // nil: no power_supply extension, write health_mode
}

func probeBatteryControl() *wmiBattery {
	if !exists(batteryDriverDir) {
		return nil
	}
	battery := &wmiBattery{}
	// The driver reports -1 when the firmware lacks the function.
	if healthMode, err := readInt(filepath.Join(batteryDriverDir, "health_mode")); err == nil && healthMode >= 0 {
		battery.hasLimit = true
	}
	if calibrationMode, err := readInt(filepath.Join(batteryDriverDir, "calibration_mode")); err == nil && calibrationMode >= 0 {
		battery.hasCalibration = true
	}
	if !battery.hasLimit && !battery.hasCalibration {
		return nil
	}
	if battery.hasLimit {
		if battery.upower = probeUPowerLimit(); battery.upower != nil {
			slog.Info("charge limit through UPower", "battery", battery.upower.native)
		}
	}
	return battery
}

func (wb *wmiBattery) HasChargeLimit() bool { return wb.hasLimit }
func (wb *wmiBattery) HasCalibration() bool { return wb.hasCalibration }
func (wb *wmiBattery) ChargeLimit() (bool, error) {
	healthMode, err := readInt(filepath.Join(batteryDriverDir, "health_mode"))
	return healthMode > 0, err
}
func (wb *wmiBattery) SetChargeLimit(isOn bool) error {
	if wb.upower != nil {
		if DryRun {
			slog.Info("dry-run: skip UPower EnableChargeThreshold", "on", isOn)
			return nil
		}
		err := wb.upower.set(isOn)
		if err == nil {
			return nil
		}
		slog.Warn("UPower charge threshold failed, writing health_mode", "err", err)
	}
	return writeStr(filepath.Join(batteryDriverDir, "health_mode"), formatBool(isOn))
}
func (wb *wmiBattery) Calibrating() (bool, error) {
	calibrationMode, err := readInt(filepath.Join(batteryDriverDir, "calibration_mode"))
	return calibrationMode > 0, err
}
func (wb *wmiBattery) SetCalibrating(isOn bool) error {
	return writeStr(filepath.Join(batteryDriverDir, "calibration_mode"), formatBool(isOn))
}

func formatBool(isOn bool) string {
	if isOn {
		return "1"
	}
	return "0"
}

// ---- power_supply + hwmon "acer_battery" -----------------------------------

type powerSupplyBattery struct {
	acPath, batteryPath, hwmonDir string

	mu         sync.Mutex
	temp       float64   // acer_battery temp1: a WMI call (~5 ms), and it moves slowly
	tempReadAt time.Time // so it is read at most every batteryTempEvery
}

const batteryTempEvery = 30 * time.Second

func probeBatteryInfo() *powerSupplyBattery {
	return &powerSupplyBattery{
		acPath:      powerSupplyByType("Mains"),
		batteryPath: powerSupplyByType("Battery"),
		hwmonDir:    hwmonByName("acer_battery"),
	}
}

func (pb *powerSupplyBattery) HasSensors() bool { return pb.hwmonDir != "" }

func (pb *powerSupplyBattery) Power() (Power, error) {
	power := Power{Source: "ac", Percent: 100}
	if pb.acPath != "" {
		if online, err := readInt(filepath.Join(pb.acPath, "online")); err == nil && online == 0 {
			power.Source = "battery"
		}
	}
	if pb.batteryPath != "" {
		if capacity, err := readUint(filepath.Join(pb.batteryPath, "capacity")); err == nil {
			power.Percent = uint32(capacity)
		}
	}
	return power, nil
}

// batteryTemp returns the acer_battery temperature, re-read at most every
// batteryTempEvery; NoTemp without the sensor.
func (pb *powerSupplyBattery) batteryTemp() float64 {
	if pb.hwmonDir == "" {
		return NoTemp
	}
	pb.mu.Lock()
	defer pb.mu.Unlock()
	if pb.tempReadAt.IsZero() || time.Since(pb.tempReadAt) >= batteryTempEvery {
		if milliCelsius, err := readInt(filepath.Join(pb.hwmonDir, "temp1_input")); err == nil {
			pb.temp, pb.tempReadAt = float64(milliCelsius)/1000, time.Now()
		} else if pb.tempReadAt.IsZero() {
			return NoTemp
		}
	}
	return pb.temp
}

func (pb *powerSupplyBattery) Health() (Health, error) {
	health := Health{Temp: NoTemp}
	if pb.batteryPath == "" {
		return health, ErrAbsent
	}
	if value, err := readUint(filepath.Join(pb.batteryPath, "cycle_count")); err == nil {
		health.Cycles = uint32(value)
	}
	health.Full, _ = readUint(filepath.Join(pb.batteryPath, "energy_full"))
	health.Design, _ = readUint(filepath.Join(pb.batteryPath, "energy_full_design"))
	if health.Full == 0 {
		// charge_* devices (the ANV15-52) report µAh: convert at the
		// nominal voltage, as UPower does (3 733 000 µAh × 15.4 V = 57.5 Wh).
		full, _ := readUint(filepath.Join(pb.batteryPath, "charge_full"))
		design, _ := readUint(filepath.Join(pb.batteryPath, "charge_full_design"))
		nominalMicrovolts, _ := readUint(filepath.Join(pb.batteryPath, "voltage_min_design"))
		health.Full, health.Design = full*nominalMicrovolts/1e6, design*nominalMicrovolts/1e6
	}
	health.Status, _ = readStr(filepath.Join(pb.batteryPath, "status"))
	// Voltage and current: power_supply is a cached ACPI read; the
	// acer_battery hwmon (SBS over WMI) only when power_supply lacks them.
	// power_supply gives the magnitude; the sign follows the status, as in
	// the signed SBS current (negative while discharging).
	if value, err := readInt(filepath.Join(pb.batteryPath, "voltage_now")); err == nil {
		health.Voltage = uint32(value / 1000)
	} else if pb.hwmonDir != "" {
		if value, err := readInt(filepath.Join(pb.hwmonDir, "in0_input")); err == nil {
			health.Voltage = uint32(value)
		}
	}
	if value, err := readInt(filepath.Join(pb.batteryPath, "current_now")); err == nil {
		health.Current = int32(value / 1000)
		if health.Status == "Discharging" && health.Current > 0 {
			health.Current = -health.Current
		}
	} else if pb.hwmonDir != "" {
		if value, err := readInt(filepath.Join(pb.hwmonDir, "curr1_input")); err == nil {
			health.Current = int32(value)
		}
	}
	health.Temp = pb.batteryTemp()
	return health, nil
}

// ---- GPU via nvidia-smi (NVML comes later) ---------------------------------

type smiGPU struct{ binaryPath string }

func probeGPU() *smiGPU {
	binaryPath, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil
	}
	gpu := &smiGPU{binaryPath: binaryPath}
	if _, err := gpu.Sample(); err != nil {
		slog.Warn("nvidia-smi present but not usable", "err", err)
		return nil
	}
	return gpu
}

func (sg *smiGPU) Sample() (GPUSample, error) {
	out, err := exec.Command(sg.binaryPath, "--query-gpu=temperature.gpu,utilization.gpu,clocks.gr,clocks.mem,power.draw",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return GPUSample{}, err
	}
	fields := strings.Split(strings.TrimSpace(string(out)), ",")
	if len(fields) < 5 {
		return GPUSample{}, fmt.Errorf("unexpected nvidia-smi output %q", out)
	}
	parse := func(text string) float64 { value, _ := strconv.ParseFloat(strings.TrimSpace(text), 64); return value }
	return GPUSample{Temp: parse(fields[0]), Usage: uint32(parse(fields[1])), Clock: uint32(parse(fields[2])),
		MemClock: uint32(parse(fields[3])), Power: parse(fields[4])}, nil
}

// ---- Sense key -------------------------------------------------------------

// probeSenseKey checks that the internal keyboard has the NitroSense /
// PredatorSense button mapped (see sensekey.go).
func probeSenseKey() bool {
	devicePath := senseKeyDevice()
	return devicePath != "" && senseKeyMapped(devicePath)
}
