// acerctl is the command-line client of acerd: everything the
// GUI does, over the same D-Bus API (docs/api-dbus.md).
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
	"acerctl/daemon/internal/update"
)

const usage = `usage: acerctl [--json] [--session] <command> [args]

Status
  status                          everything at a glance (default)
  caps                            what the firmware exposes on this machine
  monitor [-i ms] [-n count]      live sensors (Ctrl-C to stop)

Thermal profile
  mode                            current, allowed and extra profiles
  mode <profile>                  set: low-power|eco, quiet, balanced,
                                  balanced-performance, performance|turbo
  mode cycle                      next allowed profile (what the Sense key does)
  turbo-key [turbo|cycle]         what the Turbo key does: Turbo on, then back to the
                                  mode before, or the next allowed profile (shown
                                  once acerd has seen the key pressed)

Fans
  fan                             rpm, mode and speed of each fan
  fan <cpu|gpu|all> auto|max      firmware curve / full speed
  fan <cpu|gpu|all> <percent>     manual speed

Keyboard, lighting, battery, USB, display, boot
  kbd timeout <seconds>           backlight timeout (values in caps)
  light                           effect of each RGB lighting device
  light <device> [effect] [--color C[,C...]] [--speed N] [--brightness PCT]
                [--direction left|right]
                                  change only what is given; static on a
                                  zoned keyboard takes one colour per zone
  battery                         charge limit, calibration, health
  battery limit on|off            stop charging at 80 %
  battery calibrate start|stop    calibration (needs AC)
  usb-charging <percent>          charge USB devices while off (0 = off)
  lcd-overdrive [on|off]          faster panel response, where the firmware has it
  boot-sound [on|off]             the animation and sound at power-on, where the firmware has it

Scenarios
  scenario [list]                 saved scenarios; * marks the active one
  scenario apply|delete <name>
  scenario off                    leave the active scenario: back to the settings from before it
  scenario save <name> [--from-current] [--mode-ac P] [--mode-battery P]
                [--fan id=auto|max|PCT]... [--kbd-timeout S] [--app EXE]...
  appsync [on|off]                apply scenarios when their apps run

Other
  test [--no-questions] [-o FILE] [area...]
                                  try everything this laptop offers, measure it or ask
                                  what you see, put the settings back and write a report;
                                  areas: sensors modes fans battery firmware keyboard
                                  lighting keys (default: all)
  setup                           what is left to use everything the firmware offers
                                  (acer_wmi option, Secure Boot key, kernel modules)
  setup apply [id...]             make the pending changes (one password), then restart;
                                  signing_key again gives a new enrollment code
  reload                          re-probe kernel modules and capabilities
  update                          installed and newest release
  update check                    ask GitHub for a new release now
  update apply [VERSION]          install the newest release, or that one, older or newer (administrator password)
  update list                     the last 10 releases, pre-releases included
  update auto on|off              the daily check
  version

Development (a daemon started with --simulate)
  simulate turbo-key              press the Turbo key, as acer_wmi sees it
  simulate power ac|battery [PCT] plug or unplug the charger and set the charge
`

// Acer names of the platform_profile values.
var acerName = map[string]string{
	"low-power": "Eco", "quiet": "Quiet", "balanced": "Balanced",
	"balanced-performance": "Performance", "performance": "Turbo",
}

var (
	isJSONOutput  bool
	useSessionBus bool
	daemonClient  *client.Client
)

func main() {
	flagSet := flag.NewFlagSet("acerctl", flag.ContinueOnError)
	flagSet.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	useSession := flagSet.Bool("session", false, "talk to a daemon on the session bus (development)")
	flagSet.BoolVar(&isJSONOutput, "json", false, "machine-readable output")
	if err := flagSet.Parse(os.Args[1:]); err != nil {
		os.Exit(2)
	}
	args := flagSet.Args()
	if len(args) == 0 {
		args = []string{"status"}
	}
	if args[0] == "help" || args[0] == "-h" {
		fmt.Print(usage)
		return
	}

	var err error
	useSessionBus = *useSession
	if daemonClient, err = client.Connect(useSessionBus); err != nil {
		fail(err)
	}
	defer daemonClient.Close()

	commands := map[string]func([]string) error{
		"status": runStatusCommand, "caps": runCapabilitiesCommand, "monitor": runMonitorCommand,
		"mode": runModeCommand, "fan": runFanCommand, "fans": runFanCommand, "kbd": runKeyboardCommand, "light": runLightCommand,
		"battery": runBatteryCommand, "usb-charging": runUSBChargingCommand, "lcd-overdrive": lcdOverdriveSwitch.run, "boot-sound": bootSoundSwitch.run,
		"scenario": runScenarioCommand, "scenarios": runScenarioCommand, "appsync": runAppSyncCommand,
		"setup": runSetupCommand, "reload": runReloadCommand, "version": runVersionCommand, "update": runUpdateCommand,
		"turbo-key": runTurboKeyCommand, "simulate": runSimulateCommand, "test": runTestCommand,
	}
	runCommand, ok := commands[args[0]]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n%s", args[0], usage)
		os.Exit(2)
	}
	if err := runCommand(args[1:]); err != nil {
		fail(err)
	}
}

func fail(err error) {
	var usageErr usageError
	if errors.As(err, &usageErr) {
		fmt.Fprintf(os.Stderr, "acerctl: %v\n(see acerctl help)\n", err)
		os.Exit(2)
	}
	fmt.Fprintf(os.Stderr, "acerctl: %v\n", err)
	os.Exit(1)
}

type usageError string

func (e usageError) Error() string { return string(e) }

func newUsageError(format string, arguments ...interface{}) error {
	return usageError(fmt.Sprintf(format, arguments...))
}

// ---- status ----------------------------------------------------------------

func runStatusCommand(args []string) error {
	propertiesByInterface := map[string]map[string]dbus.Variant{}
	for _, interfaceName := range []string{client.IfSystem, client.IfMode, client.IfFans, client.IfLighting, client.IfBattery, client.IfScenarios} {
		properties, err := daemonClient.Properties(interfaceName)
		if err != nil {
			return err
		}
		propertiesByInterface[strings.TrimPrefix(interfaceName, client.BusName+".")] = properties
	}
	if isJSONOutput {
		return printJSON(plain(propertiesByInterface))
	}
	system, mode, fans, light, battery, scenarios := propertiesByInterface["System"], propertiesByInterface["Mode"], propertiesByInterface["Fans"], propertiesByInterface["Lighting"], propertiesByInterface["Battery"], propertiesByInterface["Scenarios"]
	capabilities := plainMap(system["Capabilities"])
	model := plainMap(system["Model"])

	printRow("Model", fmt.Sprintf("%s %s (BIOS %s), daemon %s", asString(model["vendor"]), asString(model["product"]), asString(model["bios"]), asString(system["Version"].Value())))
	if line := setupLine(setupItems(system["Setup"])); line != "" {
		printRow("Setup", line)
	}
	powerSource := "AC"
	if asString(mode["PowerSource"].Value()) == "battery" {
		powerSource = "battery"
	}
	printRow("Power", fmt.Sprintf("%s, battery %d %%", powerSource, asNumber(mode["BatteryPercent"].Value())))
	if _, ok := capabilities["profiles"]; ok {
		printRow("Mode", profileLine(mode))
		if _, ok := capabilities["processor_profiles"]; ok {
			printRow("", processorProfilesNote)
		}
		if _, ok := mode["PPD"]; ok { // absent on older daemons
			printRow("PPD sync", ppdLine(mode))
		}
	}
	if _, ok := capabilities["turbo_key"]; ok {
		printRow("Turbo key", turboKeyText[asString(system["TurboKey"].Value())])
	}
	if _, ok := capabilities["fans"]; ok {
		printRow("Fans", fanLine(plainMap(fans["State"])))
	}
	if _, ok := capabilities["kbd_backlight"]; ok {
		keyboard := plainMap(light["Keyboard"])
		backlight := "off"
		if isOn, _ := keyboard["on"].(bool); isOn {
			backlight = "on"
		}
		printRow("Keyboard", fmt.Sprintf("backlight %s, timeout %s", backlight, timeout(keyboard["timeout_s"])))
	}
	if lightingCapabilities, ok := capabilities["lighting"].(map[string]interface{}); ok {
		states := plainMap(light["Devices"])
		for _, id := range sortedKeys(lightingCapabilities) {
			printRow(lightLabel(id), lightLine(states[id])+readOnlyMark(lightingCapabilities[id]))
		}
	}
	printRow("Battery", batteryLine(capabilities, battery))
	for _, setting := range firmwareSwitches {
		if _, ok := capabilities[setting.capability]; ok {
			printRow(setting.row, setting.label+" "+onOff(system[setting.property].Value()))
		}
	}
	// a scenario combines mode, fans and keyboard: nothing to show without them
	_, hasProfiles := capabilities["profiles"]
	_, hasFans := capabilities["fans"]
	_, hasKeyboardBacklight := capabilities["kbd_backlight"]
	if !hasProfiles && !hasFans && !hasKeyboardBacklight {
		return nil
	}
	active := asString(scenarios["Active"].Value())
	appSyncText := "App Sync off"
	if isAppSyncOn, _ := scenarios["AppSync"].Value().(bool); isAppSyncOn {
		appSyncText = "App Sync on"
	}
	switch app := asString(scenarios["ActiveApp"].Value()); {
	case active == "":
		printRow("Scenario", fmt.Sprintf("none (%s)", appSyncText))
	case app != "":
		printRow("Scenario", fmt.Sprintf("%s (App Sync, for %s)", active, app))
	default:
		printRow("Scenario", fmt.Sprintf("%s (applied by hand; %s)", active, appSyncText))
	}
	return nil
}

// ppdLine tells whether the desktop power mode follows the Acer mode.
func ppdLine(mode map[string]dbus.Variant) string {
	if ppd := asString(mode["PPD"].Value()); ppd != "" {
		return fmt.Sprintf("on (%s): the desktop power mode follows the mode", ppd)
	}
	return "off: no tuned-ppd or power-profiles-daemon on the bus, the desktop power mode does not follow"
}

// processorProfilesNote goes with the modes of a laptop whose Acer firmware has none.
const processorProfilesNote = "the AMD processor's modes: they change its power limits, not the fans"

func profileLine(mode map[string]dbus.Variant) string {
	current := asString(mode["Current"].Value())
	allowed, _ := mode["Allowed"].Value().([]string)
	extras, _ := mode["Extras"].Value().([]string)
	var parts []string
	for _, profile := range allowed {
		if contains(extras, profile) {
			profile += " (extra)"
		}
		parts = append(parts, profile)
	}
	return fmt.Sprintf("%s (%s); allowed now: %s", current, acerName[current], strings.Join(parts, ", "))
}

func fanLine(state map[string]interface{}) string {
	var parts []string
	for _, id := range sortedKeys(state) {
		fan, _ := state[id].(map[string]interface{})
		mode := asString(fan["mode"])
		if mode == "manual" {
			mode = fmt.Sprintf("manual %d %%", asNumber(fan["speed"]))
		}
		parts = append(parts, fmt.Sprintf("%s %d rpm %s", id, asNumber(fan["rpm"]), mode))
	}
	return strings.Join(parts, "; ")
}

func batteryLine(capabilities map[string]interface{}, battery map[string]dbus.Variant) string {
	batteryCapabilities, _ := capabilities["battery"].(map[string]interface{})
	var parts []string
	if hasChargeLimit, _ := batteryCapabilities["charge_limit"].(bool); hasChargeLimit {
		parts = append(parts, "limit 80 % "+onOff(battery["ChargeLimit"].Value()))
	}
	if hasCalibration, _ := batteryCapabilities["calibration"].(bool); hasCalibration && battery["Calibrating"].Value() == true {
		parts = append(parts, "calibrating")
	}
	if _, ok := capabilities["usb_charging"]; ok {
		usbChargePercent := asNumber(battery["UsbCharging"].Value())
		if usbChargePercent == 0 {
			parts = append(parts, "USB charging off")
		} else {
			parts = append(parts, fmt.Sprintf("USB charging until %d %%", usbChargePercent))
		}
	}
	health := plainMap(battery["Health"])
	if _, ok := health["health_pct"]; ok {
		parts = append(parts, fmt.Sprintf("health %d %%, %d cycles", asNumber(health["health_pct"]), asNumber(health["cycles"])))
	}
	if temperature, ok := health["temp"].(float64); ok {
		parts = append(parts, fmt.Sprintf("%.1f °C", temperature))
	}
	return strings.Join(parts, "; ")
}

// hasCap reports whether the daemon lists name in System.Capabilities.
func hasCapability(name string) (bool, error) {
	capabilities, err := daemonClient.Property(client.IfSystem, "Capabilities")
	if err != nil {
		return false, err
	}
	_, ok := plainMap(capabilities)[name]
	return ok, nil
}

func runCapabilitiesCommand(args []string) error {
	property, err := daemonClient.Property(client.IfSystem, "Capabilities")
	if err != nil {
		return err
	}
	if isJSONOutput {
		return printJSON(plain(property))
	}
	capabilities := plainMap(property)
	for _, name := range sortedKeys(capabilities) {
		printRow(name, compact(capabilities[name]))
	}
	return nil
}

func runVersionCommand(args []string) error {
	version, err := daemonClient.Property(client.IfSystem, "Version")
	if err != nil {
		return err
	}
	fmt.Println("daemon", asString(version.Value()))
	return nil
}

func runReloadCommand(args []string) error {
	return daemonClient.Call(client.IfSystem, "Reload", nil)
}

// ---- Turbo key -------------------------------------------------------------

var turboKeyText = map[string]string{
	"turbo": "Turbo on, then back to the mode before", "cycle": "next allowed profile",
}

func runTurboKeyCommand(args []string) error {
	if len(args) > 1 {
		return newUsageError("turbo-key [turbo|cycle]")
	}
	if len(args) == 1 {
		return daemonClient.Call(client.IfSystem, "SetTurboKey", nil, args[0])
	}
	if hasTurboKey, err := hasCapability("turbo_key"); err != nil {
		return err
	} else if !hasTurboKey {
		return fmt.Errorf("no Turbo key seen on this laptop yet: acerd recognises it at its first press")
	}
	action, err := daemonClient.Property(client.IfSystem, "TurboKey")
	if err != nil {
		return err
	}
	if isJSONOutput {
		return printJSON(action.Value())
	}
	fmt.Printf("%s (%s)\n", asString(action.Value()), turboKeyText[asString(action.Value())])
	return nil
}

// ---- simulation ------------------------------------------------------------

func runSimulateCommand(args []string) error {
	if len(args) == 0 {
		return newUsageError("simulate turbo-key | power ac|battery [percent]")
	}
	var err error
	switch args[0] {
	case "turbo-key":
		err = daemonClient.Call(client.IfSimulation, "PressTurboKey", nil)
	case "power":
		if len(args) < 2 || len(args) > 3 {
			return newUsageError("simulate power ac|battery [percent]")
		}
		percent := uint64(80)
		if len(args) == 3 {
			if percent, err = strconv.ParseUint(strings.TrimSuffix(args[2], "%"), 10, 32); err != nil {
				return newUsageError("simulate power takes a percentage, not %q", args[2])
			}
		}
		err = daemonClient.Call(client.IfSimulation, "SetPower", nil, args[1], uint32(percent))
	default:
		return newUsageError("unknown simulation %q", args[0])
	}
	var clientError *client.Error
	if errors.As(err, &clientError) && clientError.Kind == "org.freedesktop.DBus.Error.UnknownInterface" {
		return fmt.Errorf("this acerd is not simulating a laptop (start it with --simulate)")
	}
	return err
}

// ---- setup -----------------------------------------------------------------

// The System.Setup items, worded as the app's setup dialog words them.
var setupNames = map[string]string{
	"blacklist": "acer_wmi driver", "acer_wmi": "Modes and fans", "signing_key": "Secure Boot key", "modules": "Kernel modules",
}

func setupText(id, state, detail string) string {
	switch id + "." + state {
	case "blacklist.ask":
		return fmt.Sprintf("Blocked in %s, so it does not load at boot, and the modes, fans and Fn keys that depend on it are missing. The file usually comes from Div-Acer-Manager-Max or Linuwu-Sense, which replace the driver and stop working without it: remove the block only if you no longer use them (uninstall them too) with acerctl setup apply blacklist. It takes effect at the next boot.", detail)
	case "blacklist.manual":
		return fmt.Sprintf("Blocked by %s, so it does not load at boot, and the modes, fans and Fn keys that depend on it are missing. acerd does not edit packages' files or the kernel command line: if you no longer use the tool that blocked it, remove the block there and restart.", detail)
	case "blacklist.reboot":
		return "Nothing blocks it any more: it loads at the next boot."
	case "acer_wmi.needed":
		return fmt.Sprintf("The firmware has them, but the acer_wmi driver lacks the option that exposes them (%s). It will be saved and takes effect at the next boot.", detail)
	case "acer_wmi.reboot":
		return "Option saved: it takes effect at the next boot."
	case "signing_key.needed":
		return "The kernel modules are signed with the key akmods (or DKMS) already has, but the firmware does not accept it yet. It will be enrolled for you to confirm when you restart."
	case "signing_key.reboot":
		return "Enrollment requested: confirm it on the blue screen when you restart. Lost the code? acerctl setup apply signing_key gives a new one."
	}
	switch id + "." + state + "." + detail {
	case "acer_wmi.manual.oldkernel":
		return "This kernel's acer_wmi driver cannot expose them yet: the modes need kernel 6.9 or newer, and fan control 6.19."
	case "signing_key.manual.nokey":
		return "Secure Boot is on and the key that signs the modules (akmods or DKMS) does not exist yet. Restart, or reinstall the modules package, so it is created, then run acerctl setup again."
	case "signing_key.manual.nomokutil":
		return "The mokutil program is needed to enroll the key: install the mokutil package."
	case "modules.manual.missing":
		return "Not installed: install the modules package (akmod-acerctl on Fedora, acerctl-dkms on Debian and Ubuntu)."
	case "modules.manual.noheaders":
		return "acerctl-dkms is installed, but DKMS could not build the modules: the running kernel's headers are missing. Install them (sudo apt install linux-headers-$(uname -r)), DKMS builds the modules right after; then restart."
	case "modules.manual.notbuilt":
		return "acerctl-dkms is installed, but DKMS could not build the modules for the running kernel. sudo dkms autoinstall tries again and shows the error; please report it on GitHub."
	case "modules.manual.notloaded":
		return "Installed, but not loaded. Restart: after a kernel update, akmods or DKMS rebuilds them."
	}
	return strings.TrimSpace(state + " " + detail)
}

// setupFresh reads System.Setup; when it lists something to do, acerd first
// re-reads it (RefreshSetup), as the system may have changed since it started
// (DKMS builds the modules once the kernel headers are installed).
func readFreshSetup() ([]map[string]string, error) {
	property, err := daemonClient.Property(client.IfSystem, "Setup")
	if err != nil {
		return nil, err
	}
	items := setupItems(property)
	isPending := false
	for _, item := range items {
		isPending = isPending || item["state"] == "needed" || item["state"] == "ask" || item["state"] == "manual"
	}
	if !isPending || daemonClient.Call(client.IfSystem, "RefreshSetup", nil) != nil { // an older acerd lacks it
		return items, nil
	}
	if property, err = daemonClient.Property(client.IfSystem, "Setup"); err != nil {
		return nil, err
	}
	return setupItems(property), nil
}

// setupItems turns the System.Setup property into id/state/detail maps.
func setupItems(property dbus.Variant) []map[string]string {
	items := []map[string]string{}
	list, _ := plain(property).([]interface{})
	for _, element := range list {
		setupItem := plainMap(element)
		items = append(items, map[string]string{"id": asString(setupItem["id"]), "state": asString(setupItem["state"]), "detail": asString(setupItem["detail"])})
	}
	return items
}

// setupLine is the status row: what is left to do, or the restart that finishes it.
func setupLine(items []map[string]string) string {
	todo, needsReboot := 0, false
	for _, item := range items {
		switch item["state"] {
		case "needed", "manual":
			todo++
		case "reboot":
			needsReboot = true
		}
	}
	switch {
	case todo == 1:
		return "1 step left: acerctl setup"
	case todo > 1:
		return fmt.Sprintf("%d steps left: acerctl setup", todo)
	case needsReboot:
		return "restart to finish the setup"
	}
	return ""
}

func runSetupCommand(args []string) error {
	if len(args) > 0 && args[0] == "apply" {
		return applySetup(args[1:])
	}
	if len(args) > 0 {
		return newUsageError("setup takes apply [id...]")
	}
	items, err := readFreshSetup()
	if err != nil {
		return err
	}
	if isJSONOutput {
		return printJSON(items)
	}
	if len(items) == 0 {
		fmt.Println("nothing to do: everything the firmware offers is set up")
		return nil
	}
	isNeeded, shouldAsk := false, false
	for i, item := range items {
		if i > 0 {
			fmt.Println()
		}
		name := setupNames[item["id"]]
		if name == "" {
			name = item["id"]
		}
		fmt.Printf("%s (%s): %s\n  %s\n", name, item["id"], item["state"], setupText(item["id"], item["state"], item["detail"]))
		isNeeded = isNeeded || item["state"] == "needed"
		shouldAsk = shouldAsk || item["state"] == "ask"
	}
	if isNeeded {
		fmt.Println("\nacerctl setup apply makes the changes marked needed, with one administrator password; they take effect after a restart.")
	}
	if shouldAsk {
		fmt.Println("\nThe ones marked ask are only made when named: acerctl setup apply <id>.")
	}
	return nil
}

// setupApply calls ApplySetup with the given ids, or every item in the
// "needed" state (an "ask" one only when named), and shows the code the
// firmware's enrollment screen asks for.
func applySetup(ids []string) error {
	var askedIDs []string
	if len(ids) == 0 {
		items, err := readFreshSetup()
		if err != nil {
			return err
		}
		needsReboot := false
		for _, item := range items {
			switch item["state"] {
			case "needed":
				ids = append(ids, item["id"])
			case "ask":
				askedIDs = append(askedIDs, item["id"])
			case "reboot":
				needsReboot = true
			}
		}
		if len(ids) == 0 {
			if len(askedIDs) > 0 {
				fmt.Printf("nothing applied: %s only when named (acerctl setup lists why: acerctl setup apply %s)\n", strings.Join(askedIDs, ", "), strings.Join(askedIDs, " "))
			} else if needsReboot {
				fmt.Println("nothing to apply: restart to finish what was applied (systemctl reboot)")
			} else {
				fmt.Println("nothing to apply (acerctl setup lists what is left)")
			}
			return nil
		}
	}
	var code string
	if err := daemonClient.Call(client.IfSystem, "ApplySetup", []interface{}{&code}, ids); err != nil {
		return err
	}
	if isJSONOutput {
		return printJSON(map[string]interface{}{"applied": ids, "code": code})
	}
	fmt.Printf("applied: %s. Restart to finish (systemctl reboot).\n", strings.Join(ids, ", "))
	if len(askedIDs) > 0 {
		fmt.Printf("not applied: %s, only when named (acerctl setup lists why).\n", strings.Join(askedIDs, ", "))
	}
	if code != "" {
		fmt.Printf("\nCode for the blue screen: %s\n", code)
		fmt.Println("  1. Restart the laptop.")
		fmt.Println("  2. On the blue screen, choose Enroll MOK, then Continue and Yes.")
		fmt.Println("  3. Type the code and choose Reboot.")
	}
	return nil
}

// ---- mode ------------------------------------------------------------------

func runModeCommand(args []string) error {
	if len(args) == 0 {
		mode, err := daemonClient.Properties(client.IfMode)
		if err != nil {
			return err
		}
		if isJSONOutput {
			return printJSON(plain(mode))
		}
		if ok, err := hasCapability("profiles"); err != nil {
			return err
		} else if !ok {
			fmt.Println("no thermal profiles: the firmware exposes none on this machine")
			return nil
		}
		fmt.Println(profileLine(mode))
		if ok, err := hasCapability("processor_profiles"); err != nil {
			return err
		} else if ok {
			fmt.Println(processorProfilesNote)
		}
		return nil
	}
	if args[0] == "cycle" {
		var next string
		if err := daemonClient.Call(client.IfMode, "Cycle", []interface{}{&next}); err != nil {
			return err
		}
		fmt.Printf("%s (%s)\n", next, acerName[next])
		return nil
	}
	profile := map[string]string{"eco": "low-power", "turbo": "performance"}[strings.ToLower(args[0])]
	if profile == "" {
		profile = strings.ToLower(args[0])
	}
	err := daemonClient.Call(client.IfMode, "Set", nil, profile)
	var clientError *client.Error
	if profile == "performance" && errors.As(err, &clientError) && clientError.Kind == "NotSupported" {
		return fmt.Errorf("%w (performance is Acer's Turbo; Acer's Performance mode is balanced-performance)", err)
	}
	return err
}

// ---- fans ------------------------------------------------------------------

func runFanCommand(args []string) error {
	if len(args) == 0 {
		state, err := daemonClient.Property(client.IfFans, "State")
		if err != nil {
			return err
		}
		if isJSONOutput {
			return printJSON(plain(state))
		}
		if ok, err := hasCapability("fans"); err != nil {
			return err
		} else if !ok {
			fmt.Println("no fan control: the firmware exposes none on this machine")
			return nil
		}
		fmt.Println(fanLine(plainMap(state)))
		return nil
	}
	if len(args) != 2 {
		return newUsageError("fan <cpu|gpu|all> auto|max|<percent>")
	}
	id, setting := args[0], strings.TrimSuffix(args[1], "%")
	if setting == "auto" || setting == "max" || setting == "manual" {
		return daemonClient.Call(client.IfFans, "SetMode", nil, id, setting)
	}
	percent, err := strconv.ParseUint(setting, 10, 32)
	if err != nil {
		return newUsageError("fan speed must be auto, max or a percentage, not %q", args[1])
	}
	return daemonClient.Call(client.IfFans, "SetSpeed", nil, id, uint32(percent))
}

// ---- keyboard, battery, USB ------------------------------------------------

func runKeyboardCommand(args []string) error {
	if len(args) == 0 {
		property, err := daemonClient.Property(client.IfLighting, "Keyboard")
		if err != nil {
			return err
		}
		if isJSONOutput {
			return printJSON(plain(property))
		}
		if ok, err := hasCapability("kbd_backlight"); err != nil {
			return err
		} else if !ok {
			fmt.Println("no keyboard backlight control: the firmware exposes none on this machine")
			return nil
		}
		keyboard := plainMap(property)
		fmt.Printf("backlight %s, timeout %s\n", onOff(keyboard["on"]), timeout(keyboard["timeout_s"]))
		return nil
	}
	if len(args) != 2 || args[0] != "timeout" {
		return newUsageError("kbd timeout <seconds>")
	}
	timeoutSeconds, err := strconv.ParseUint(strings.TrimSuffix(args[1], "s"), 10, 32)
	if err != nil {
		return newUsageError("timeout must be a number of seconds, not %q", args[1])
	}
	return daemonClient.Call(client.IfLighting, "SetKeyboardTimeout", nil, uint32(timeoutSeconds))
}

// ---- lighting --------------------------------------------------------------

func runLightCommand(args []string) error {
	if len(args) == 0 {
		devices, err := daemonClient.Property(client.IfLighting, "Devices")
		if err != nil {
			return err
		}
		if isJSONOutput {
			return printJSON(plain(devices))
		}
		capabilitiesProperty, err := daemonClient.Property(client.IfSystem, "Capabilities")
		if err != nil {
			return err
		}
		capabilities := plainMap(capabilitiesProperty)
		lightingCapabilities, ok := capabilities["lighting"].(map[string]interface{})
		if !ok {
			fmt.Println("no RGB lighting: the firmware exposes none on this machine")
			return nil
		}
		states := plainMap(devices)
		hasLocked := false
		for _, id := range sortedKeys(lightingCapabilities) {
			deviceCapabilities, _ := lightingCapabilities[id].(map[string]interface{})
			printRow(id, lightLine(states[id])+readOnlyMark(deviceCapabilities))
			fmt.Printf("%-10s effects %s\n", "", compact(deviceCapabilities["effects"]))
			hasLocked = hasLocked || deviceCapabilities["locked"] == true
		}
		if hasLocked {
			fmt.Println("\nRead-only devices: their changes stay off until a lighting test confirms their format.")
			fmt.Println("To turn them on, run tools/lighting-test.sh and send its report in a GitHub issue:")
			fmt.Println(lightingTestURL)
		}
		return nil
	}
	if strings.HasPrefix(args[0], "-") {
		return newUsageError("light <device> [effect] [options]")
	}
	id, rest := args[0], args[1:]
	fields := map[string]dbus.Variant{}
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		fields["effect"] = dbus.MakeVariant(rest[0])
		rest = rest[1:]
	}
	flagSet := flag.NewFlagSet("light", flag.ContinueOnError)
	color := flagSet.String("color", "", "#rrggbb, or one per zone separated by commas")
	speed := flagSet.Uint("speed", 0, "effect speed (range in caps)")
	brightness := flagSet.Uint("brightness", 0, "brightness in percent")
	dir := flagSet.String("direction", "", "left or right")
	if err := flagSet.Parse(rest); err != nil {
		return usageError(err.Error())
	}
	if flagSet.NArg() > 0 {
		return newUsageError("unexpected %q", flagSet.Arg(0))
	}
	flagSet.Visit(func(visitedFlag *flag.Flag) {
		switch visitedFlag.Name {
		case "color":
			fields["colors"] = dbus.MakeVariant(strings.Split(*color, ","))
		case "speed":
			fields["speed"] = dbus.MakeVariant(uint32(*speed))
		case "brightness":
			fields["brightness"] = dbus.MakeVariant(uint32(*brightness))
		case "direction":
			fields["direction"] = dbus.MakeVariant(*dir)
		}
	})
	if len(fields) == 0 {
		devices, err := daemonClient.Property(client.IfLighting, "Devices")
		if err != nil {
			return err
		}
		if isJSONOutput {
			return printJSON(plain(plainMap(devices)[id]))
		}
		fmt.Println(lightLine(plainMap(devices)[id]))
		return nil
	}
	return daemonClient.Call(client.IfLighting, "SetLight", nil, id, fields)
}

// lightingTestURL explains the lighting test that turns lighting changes on.
const lightingTestURL = "https://github.com/FnnDK/acerctl/blob/main/docs/hardware-reports.md#lighting-test"

func lightLabel(id string) string {
	switch id {
	case "keyboard":
		return "RGB kbd"
	case "lightbar":
		return "Light bar"
	}
	return strings.ToUpper(id[:1]) + id[1:]
}

// readOnlyMark marks a locked lighting device (capabilities.lighting.<id>.locked).
func readOnlyMark(deviceCapabilities interface{}) string {
	if capabilities, _ := deviceCapabilities.(map[string]interface{}); capabilities["locked"] == true {
		return " (read-only)"
	}
	return ""
}

// lightLine is one device's state; nil when the daemon does not know it yet
// (a USB keyboard nothing was applied to).
func lightLine(value interface{}) string {
	state, ok := value.(map[string]interface{})
	if !ok {
		return "unknown (not set since the daemon started using it)"
	}
	parts := []string{asString(state["effect"])}
	if colors, ok := state["colors"].([]string); ok {
		parts[0] += " " + strings.Join(colors, " ")
	}
	if state["speed"] != nil {
		parts = append(parts, fmt.Sprintf("speed %d", asNumber(state["speed"])))
	}
	if direction := asString(state["direction"]); direction != "" {
		parts = append(parts, direction)
	}
	parts = append(parts, fmt.Sprintf("%d %%", asNumber(state["brightness"])))
	line := strings.Join(parts, ", ")
	if isReadback, _ := state["readback"].(bool); !isReadback {
		line += " (last applied)"
	}
	return line
}

func runBatteryCommand(args []string) error {
	if len(args) == 0 {
		battery, err := daemonClient.Properties(client.IfBattery)
		if err != nil {
			return err
		}
		if isJSONOutput {
			return printJSON(plain(battery))
		}
		capabilitiesProperty, err := daemonClient.Property(client.IfSystem, "Capabilities")
		if err != nil {
			return err
		}
		fmt.Println(batteryLine(plainMap(capabilitiesProperty), battery))
		health := plainMap(battery["Health"])
		if _, ok := health["design"]; ok {
			fmt.Printf("capacity %.1f of %.1f Wh, %s", float64(asNumber(health["full"]))/1e6, float64(asNumber(health["design"]))/1e6, asString(health["status"]))
			if voltage := asNumber(health["voltage"]); voltage > 0 {
				fmt.Printf(", %.2f V, %d mA", float64(voltage)/1000, health["current"])
			}
			fmt.Println()
		}
		return nil
	}
	switch {
	case len(args) == 2 && args[0] == "limit" && (args[1] == "on" || args[1] == "off"):
		return daemonClient.Call(client.IfBattery, "SetChargeLimit", nil, args[1] == "on")
	case len(args) == 2 && args[0] == "calibrate" && args[1] == "start":
		return daemonClient.Call(client.IfBattery, "StartCalibration", nil)
	case len(args) == 2 && args[0] == "calibrate" && args[1] == "stop":
		return daemonClient.Call(client.IfBattery, "StopCalibration", nil)
	}
	return newUsageError("battery [limit on|off | calibrate start|stop]")
}

func runUSBChargingCommand(args []string) error {
	if len(args) != 1 {
		return newUsageError("usb-charging <percent> (0 = off)")
	}
	value := strings.TrimSuffix(args[0], "%")
	if value == "off" {
		value = "0"
	}
	percent, err := strconv.ParseUint(value, 10, 32)
	if err != nil {
		return newUsageError("usb-charging takes a percentage or off, not %q", args[0])
	}
	return daemonClient.Call(client.IfBattery, "SetUsbCharging", nil, uint32(percent))
}

// firmwareSwitch is a setting the firmware only turns on or off: a System
// property and its Set method (docs/api-dbus.md §2).
type firmwareSwitch struct {
	command    string // acerctl command
	capability string // System.Capabilities key
	property   string // System property; its setter is "Set" + property
	label      string // what it is, in output
	row        string // its row in status
}

var (
	lcdOverdriveSwitch = firmwareSwitch{"lcd-overdrive", "lcd_overdrive", "LcdOverdrive", "LCD overdrive", "Display"}
	bootSoundSwitch    = firmwareSwitch{"boot-sound", "boot_sound", "BootSound", "boot animation and sound", "Boot"}
	firmwareSwitches   = []firmwareSwitch{lcdOverdriveSwitch, bootSoundSwitch}
)

// run shows the switch, or turns it on or off.
func (setting firmwareSwitch) run(args []string) error {
	if len(args) == 0 {
		property, err := daemonClient.Property(client.IfSystem, setting.property)
		if err != nil {
			return err
		}
		if isJSONOutput {
			return printJSON(plain(property))
		}
		hasSwitch, err := hasCapability(setting.capability)
		if err != nil {
			return err
		}
		if !hasSwitch {
			fmt.Printf("no %s control: the firmware exposes none on this machine\n", setting.label)
			return nil
		}
		fmt.Println(setting.label + " " + onOff(property.Value()))
		return nil
	}
	if len(args) != 1 || (args[0] != "on" && args[0] != "off") {
		return newUsageError("%s [on|off]", setting.command)
	}
	return daemonClient.Call(client.IfSystem, "Set"+setting.property, nil, args[0] == "on")
}

// ---- scenarios -------------------------------------------------------------

func runScenarioCommand(args []string) error {
	if len(args) == 0 || args[0] == "list" {
		return listScenarios()
	}
	switch args[0] {
	case "off", "deactivate":
		return daemonClient.Call(client.IfScenarios, "Deactivate", nil)
	case "apply", "delete":
		if len(args) != 2 {
			return newUsageError("scenario %s <name>", args[0])
		}
		return daemonClient.Call(client.IfScenarios, map[string]string{"apply": "Apply", "delete": "Delete"}[args[0]], nil, args[1])
	case "save":
		return saveScenario(args[1:])
	}
	return newUsageError("unknown scenario command %q", args[0])
}

func listScenarios() error {
	properties, err := daemonClient.Properties(client.IfScenarios)
	if err != nil {
		return err
	}
	if isJSONOutput {
		return printJSON(plain(properties))
	}
	scenarios, _ := plain(properties["List"]).([]interface{})
	active := asString(properties["Active"].Value())
	if len(scenarios) == 0 {
		fmt.Println("no scenarios (create one with: acerctl scenario save <name> --from-current)")
	}
	for _, element := range scenarios {
		scenario, _ := element.(map[string]interface{})
		name := asString(scenario["name"])
		mark := " "
		if name == active {
			mark = "*"
		}
		var parts []string
		if profile := asString(scenario["mode_ac"]); profile != "" {
			parts = append(parts, "AC "+profile)
		}
		if profile := asString(scenario["mode_battery"]); profile != "" {
			parts = append(parts, "battery "+profile)
		}
		if fans, ok := scenario["fans"].(map[string]interface{}); ok {
			for _, id := range sortedKeys(fans) {
				fanSetting, _ := fans[id].(map[string]interface{})
				mode := asString(fanSetting["mode"])
				if mode == "manual" {
					mode = fmt.Sprintf("%d %%", asNumber(fanSetting["speed"]))
				}
				parts = append(parts, "fan "+id+" "+mode)
			}
		}
		if keyboardTimeout, ok := scenario["kbd_timeout_s"]; ok {
			parts = append(parts, "kbd "+timeout(keyboardTimeout))
		}
		if apps, ok := scenario["apps"].([]string); ok && len(apps) > 0 {
			parts = append(parts, "apps "+strings.Join(apps, ","))
		}
		fmt.Printf("%s %-16s %s\n", mark, name, strings.Join(parts, "; "))
	}
	if isAppSyncOn, _ := properties["AppSync"].Value().(bool); !isAppSyncOn && len(scenarios) > 0 {
		fmt.Println("(App Sync is off)")
	}
	return nil
}

type multiFlag []string

func (mf *multiFlag) String() string         { return strings.Join(*mf, ",") }
func (mf *multiFlag) Set(value string) error { *mf = append(*mf, value); return nil }

func saveScenario(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return newUsageError("scenario save <name> [options]")
	}
	name := args[0]
	flagSet := flag.NewFlagSet("scenario save", flag.ContinueOnError)
	useCurrent := flagSet.Bool("from-current", false, "start from the current profile, fans and keyboard timeout")
	modeAC := flagSet.String("mode-ac", "", "profile on AC")
	modeBattery := flagSet.String("mode-battery", "", "profile on battery")
	keyboardTimeout := flagSet.Int("kbd-timeout", -1, "keyboard backlight timeout in seconds")
	var fans, apps multiFlag
	flagSet.Var(&fans, "fan", "id=auto|max|PERCENT (repeatable; id may be all)")
	flagSet.Var(&apps, "app", "executable that triggers the scenario (repeatable)")
	if err := flagSet.Parse(args[1:]); err != nil {
		return usageError(err.Error())
	}
	if flagSet.NArg() > 0 {
		return newUsageError("unexpected %q", flagSet.Arg(0))
	}

	scenario := map[string]dbus.Variant{"name": dbus.MakeVariant(name)}
	fanSettings := map[string]map[string]dbus.Variant{}
	if *useCurrent {
		mode, err := daemonClient.Properties(client.IfMode)
		if err != nil {
			return err
		}
		key := "mode_ac"
		if asString(mode["PowerSource"].Value()) == "battery" {
			key = "mode_battery"
		}
		scenario[key] = mode["Current"]
		if state, err := daemonClient.Property(client.IfFans, "State"); err == nil {
			for id, fan := range plainMap(state) {
				fanState, _ := fan.(map[string]interface{})
				setting := map[string]dbus.Variant{"mode": dbus.MakeVariant(asString(fanState["mode"]))}
				if asString(fanState["mode"]) == "manual" {
					setting["speed"] = dbus.MakeVariant(uint32(asNumber(fanState["speed"])))
				}
				fanSettings[id] = setting
			}
		}
		if keyboard, err := daemonClient.Property(client.IfLighting, "Keyboard"); err == nil {
			if timeoutSeconds, ok := plainMap(keyboard)["timeout_s"]; ok {
				scenario["kbd_timeout_s"] = dbus.MakeVariant(uint32(asNumber(timeoutSeconds)))
			}
		}
	}
	if *modeAC != "" {
		scenario["mode_ac"] = dbus.MakeVariant(*modeAC)
	}
	if *modeBattery != "" {
		scenario["mode_battery"] = dbus.MakeVariant(*modeBattery)
	}
	if *keyboardTimeout >= 0 {
		scenario["kbd_timeout_s"] = dbus.MakeVariant(uint32(*keyboardTimeout))
	}
	for _, fanArgument := range fans {
		id, value, ok := strings.Cut(fanArgument, "=")
		if !ok {
			return newUsageError("--fan takes id=auto|max|PERCENT, not %q", fanArgument)
		}
		setting := map[string]dbus.Variant{}
		switch value = strings.TrimSuffix(value, "%"); value {
		case "auto", "max":
			setting["mode"] = dbus.MakeVariant(value)
		default:
			percent, err := strconv.ParseUint(value, 10, 32)
			if err != nil {
				return newUsageError("--fan %s: speed must be auto, max or a percentage", fanArgument)
			}
			setting["mode"] = dbus.MakeVariant("manual")
			setting["speed"] = dbus.MakeVariant(uint32(percent))
		}
		ids := []string{id}
		if id == "all" {
			state, err := daemonClient.Property(client.IfFans, "State")
			if err != nil {
				return err
			}
			ids = sortedKeys(plainMap(state))
		}
		for _, fanID := range ids {
			fanSettings[fanID] = setting
		}
	}
	if len(fanSettings) > 0 {
		scenario["fans"] = dbus.MakeVariant(fanSettings)
	}
	if len(apps) > 0 {
		scenario["apps"] = dbus.MakeVariant([]string(apps))
	}
	if len(scenario) == 1 {
		return newUsageError("an empty scenario does nothing; pass --from-current or some options")
	}
	return daemonClient.Call(client.IfScenarios, "Save", nil, scenario)
}

func runAppSyncCommand(args []string) error {
	if len(args) == 0 {
		property, err := daemonClient.Property(client.IfScenarios, "AppSync")
		if err != nil {
			return err
		}
		fmt.Println("App Sync", onOff(property.Value()))
		return nil
	}
	if args[0] != "on" && args[0] != "off" {
		return newUsageError("appsync [on|off]")
	}
	return daemonClient.Call(client.IfScenarios, "SetAppSync", nil, args[0] == "on")
}

// ---- monitor ---------------------------------------------------------------

func runMonitorCommand(args []string) error {
	flagSet := flag.NewFlagSet("monitor", flag.ContinueOnError)
	intervalMs := flagSet.Uint("i", 1000, "interval in ms (minimum 500)")
	count := flagSet.Int("n", 0, "stop after this many samples (0 = until Ctrl-C)")
	if err := flagSet.Parse(args); err != nil {
		return usageError(err.Error())
	}
	samples, stop, err := daemonClient.Subscribe(uint32(*intervalMs))
	if err != nil {
		return err
	}
	defer stop()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	for sampleCount := 0; *count == 0 || sampleCount < *count; sampleCount++ {
		select {
		case <-signals:
			return nil
		case sample, ok := <-samples:
			if !ok {
				return nil
			}
			if isJSONOutput {
				data, _ := json.Marshal(plain(sample))
				fmt.Println(string(data))
				continue
			}
			fmt.Println(sampleLine(plain(sample).(map[string]interface{})))
		}
	}
	return nil
}

func sampleLine(sample map[string]interface{}) string {
	parts := []string{time.Now().Format("15:04:05")}
	if cpu, ok := sample["cpu"].(map[string]interface{}); ok {
		parts = append(parts, fmt.Sprintf("cpu %s %3d%% %4d MHz %s", temp(cpu["temp"]), asNumber(cpu["usage"]), asNumber(cpu["freq"]), watts(cpu["power"])))
	}
	if gpu, ok := sample["gpu"].(map[string]interface{}); ok && gpu["active"] == false {
		parts = append(parts, "gpu off (suspended)")
	} else if ok {
		parts = append(parts, fmt.Sprintf("gpu %s %3d%% %4d MHz %s", temp(gpu["temp"]), asNumber(gpu["usage"]), asNumber(gpu["clock"]), watts(gpu["power"])))
	}
	if fans, ok := sample["fans"].(map[string]interface{}); ok {
		var rpm []string
		for _, id := range sortedKeys(fans) {
			rpm = append(rpm, fmt.Sprintf("%d", asNumber(fans[id])))
		}
		parts = append(parts, "fans "+strings.Join(rpm, "/")+" rpm")
	}
	if ram, ok := sample["ram"].(map[string]interface{}); ok {
		parts = append(parts, fmt.Sprintf("ram %.1f/%.1f GiB", gib(ram["used"]), gib(ram["total"])))
	}
	if net, ok := sample["net"].(map[string]interface{}); ok {
		parts = append(parts, fmt.Sprintf("net ↓%s ↑%s", rate(net["rx"]), rate(net["tx"])))
	}
	if battery, ok := sample["battery"].(map[string]interface{}); ok {
		parts = append(parts, fmt.Sprintf("bat %d%% %d mA", asNumber(battery["percent"]), battery["current"]))
	}
	return strings.Join(parts, " | ")
}

// ---- formatting helpers ----------------------------------------------------

// plain unwraps variants recursively into maps, slices and scalars.
func plain(value interface{}) interface{}               { return client.Plain(value) }
func plainMap(value interface{}) map[string]interface{} { return client.PlainMap(value) }

func printJSON(value interface{}) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}

func printRow(label, value string) { fmt.Printf("%-10s %s\n", label, value) }

func asString(value interface{}) string { text, _ := value.(string); return text }

func asNumber(value interface{}) uint64 {
	switch typed := value.(type) {
	case uint32:
		return uint64(typed)
	case uint64:
		return typed
	case int32:
		return uint64(typed)
	case int64:
		return uint64(typed)
	case float64:
		return uint64(typed)
	}
	return 0
}

func onOff(value interface{}) string {
	if isOn, _ := value.(bool); isOn {
		return "on"
	}
	return "off"
}

func timeout(value interface{}) string {
	if value == nil {
		return "?"
	}
	if asNumber(value) == 0 {
		return "never"
	}
	return fmt.Sprintf("%d s", asNumber(value))
}

func temp(value interface{}) string {
	if celsius, ok := value.(float64); ok {
		return fmt.Sprintf("%3.0f°C", celsius)
	}
	return "  -°C"
}

func watts(value interface{}) string {
	if power, ok := value.(float64); ok {
		return fmt.Sprintf("%5.1f W", power)
	}
	return "    - W"
}

func gib(value interface{}) float64 { return float64(asNumber(value)) / (1 << 30) }

func rate(value interface{}) string {
	bytesPerSecond := float64(asNumber(value))
	switch {
	case bytesPerSecond >= 1<<20:
		return fmt.Sprintf("%.1f MiB/s", bytesPerSecond/(1<<20))
	case bytesPerSecond >= 1<<10:
		return fmt.Sprintf("%.0f KiB/s", bytesPerSecond/(1<<10))
	}
	return fmt.Sprintf("%.0f B/s", bytesPerSecond)
}

func compact(value interface{}) string {
	switch typed := value.(type) {
	case map[string]interface{}:
		var parts []string
		for _, key := range sortedKeys(typed) {
			parts = append(parts, key+"="+compact(typed[key]))
		}
		return strings.Join(parts, " ")
	case []string:
		return strings.Join(typed, ",")
	}
	return fmt.Sprint(value)
}

func sortedKeys(values map[string]interface{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func contains(list []string, item string) bool {
	for _, element := range list {
		if element == item {
			return true
		}
	}
	return false
}

// ---- update ----------------------------------------------------------------

func runUpdateCommand(args []string) error {
	subcommand := ""
	if len(args) > 0 {
		subcommand = args[0]
	}
	switch {
	case subcommand == "" && len(args) == 0:
	case subcommand == "check" && len(args) == 1:
		if err := daemonClient.Call(client.IfUpdate, "Check", nil); err != nil {
			return err
		}
	case subcommand == "apply" && len(args) == 1:
		return applyUpdate("")
	case subcommand == "apply" && len(args) == 2:
		return applyUpdate(strings.TrimPrefix(args[1], "v"))
	case subcommand == "list" && len(args) == 1:
		return listReleases()
	case subcommand == "auto" && len(args) == 2 && (args[1] == "on" || args[1] == "off"):
		return daemonClient.Call(client.IfUpdate, "SetAutoCheck", nil, args[1] == "on")
	default:
		return newUsageError("update [check | list | apply [VERSION] | auto on|off]")
	}
	update, err := daemonClient.Properties(client.IfUpdate)
	if err != nil {
		return err
	}
	if isJSONOutput {
		return printJSON(client.PlainMap(update))
	}
	versionProperty, _ := daemonClient.Property(client.IfSystem, "Version")
	fmt.Println(updateLine(asString(versionProperty.Value()), client.PlainMap(update)))
	return nil
}

// firstInstallScript is the first release with packaging/install.sh.
const firstInstallScript = "0.1.5"

// listReleases prints the newest releases, one per line.
func listReleases() error {
	var releases []map[string]dbus.Variant
	if err := daemonClient.Call(client.IfUpdate, "Releases", []interface{}{&releases}); err != nil {
		return err
	}
	plainReleases := make([]map[string]interface{}, 0, len(releases))
	for _, release := range releases {
		plainReleases = append(plainReleases, client.PlainMap(release))
	}
	if isJSONOutput {
		return printJSON(plainReleases)
	}
	versionProperty, _ := daemonClient.Property(client.IfSystem, "Version")
	installed := asString(versionProperty.Value())
	hasScriptInstall := false
	for _, release := range plainReleases {
		version, _ := release["Version"].(string)
		published, _ := release["Published"].(string)
		var notes []string
		if release["Prerelease"] == true {
			notes = append(notes, "pre-release")
		}
		if version == installed {
			notes = append(notes, "installed")
		}
		switch {
		case release["Signed"] == true:
		case update.Newer(firstInstallScript, version):
			notes = append(notes, "no signature or install.sh")
		default:
			notes = append(notes, "no signature: its own install.sh, below")
			hasScriptInstall = true
		}
		date, _, _ := strings.Cut(published, "T")
		fmt.Println(strings.TrimRight(fmt.Sprintf("%-8s %-10s %s", version, date, strings.Join(notes, ", ")), " "))
	}
	if hasScriptInstall {
		fmt.Printf("\nAn unsigned release installs with the install.sh of its tag, not acerctl update apply:\n"+
			"  curl -fLO https://raw.githubusercontent.com/%s/vVERSION/packaging/install.sh\n"+
			"  sudo sh install.sh --nitro   # or --predator, --acer, --no-gui\n"+
			"Going back from a newer version, dnf and apt may refuse: run packaging/uninstall.sh first.\n", update.Repo)
	}
	return nil
}

// updateLine words the Update properties for one installed version.
func updateLine(installed string, update map[string]interface{}) string {
	latest, _ := update["Latest"].(string)
	detail, _ := update["Detail"].(string)
	manager, _ := update["Manager"].(string)
	target, _ := update["Target"].(string)
	if target == "" { // an acerd from before ApplyVersion
		target = latest
	}
	var status string
	switch update["State"] {
	case "checking":
		status = "checking for a new release"
	case "downloading":
		status = "downloading " + target + " " + detail
	case "installing":
		status = "installing " + detail
	case "done":
		status = "updated to " + detail + " (reopen the app if it is open)"
	case "reboot":
		status = detail + " is installed: restart to use it (systemctl reboot)"
	case "failed":
		status = "the update failed: " + detail
	default:
		switch {
		case update["Available"] == true && manager == "":
			status = latest + " is out: acerctl was not installed from the release packages, update it with install.sh"
		case update["Available"] == true:
			status = latest + " is out: acerctl update apply installs it"
		case latest == "":
			status = "no newer release known"
		default:
			status = "up to date"
		}
	}
	line := "acerctl " + installed + ", " + status
	if checked, _ := update["LastCheck"].(int64); checked > 0 {
		line += "\nlast checked " + time.Unix(checked, 0).Format("2006-01-02 15:04")
	}
	if update["AutoCheck"] == false {
		line += "; daily check off (acerctl update auto on)"
	}
	return line
}

// applyUpdate starts the update (to version, or to the newest release when
// version is "") and follows it to its end.
func applyUpdate(version string) error {
	var err error
	if version == "" {
		err = daemonClient.Call(client.IfUpdate, "Apply", nil)
	} else {
		err = daemonClient.Call(client.IfUpdate, "ApplyVersion", nil, version)
	}
	if err != nil {
		return err
	}
	versionProperty, _ := daemonClient.Property(client.IfSystem, "Version")
	installed, last := asString(versionProperty.Value()), ""
	for {
		// acerd restarts in the middle when the new acerctl package goes
		// in: wait for it to come back
		properties, err := daemonClient.Properties(client.IfUpdate)
		if err != nil {
			daemonClient.Close()
			time.Sleep(time.Second)
			if daemonClient, err = client.Connect(useSessionBus); err != nil {
				return err
			}
			continue
		}
		update := client.PlainMap(properties)
		if line := updateLine(installed, update); line != last {
			fmt.Println(strings.SplitN(line, "\n", 2)[0])
			last = line
		}
		switch update["State"] {
		case "done", "reboot":
			return nil
		case "failed":
			return errors.New("update failed")
		}
		time.Sleep(time.Second)
	}
}
