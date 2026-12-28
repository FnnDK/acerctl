package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"acerctl/daemon/client"
)

// Events sent to the frontend.
const (
	eventState  = "state"  // full State(), after every PropertiesChanged or (dis)connection
	eventSample = "sample" // one Monitor sample
)

// App is the bridge between the frontend and acerd. Every method bound to
// the frontend maps to one daemon call; the daemon decides and explains.
type App struct {
	ctx                  context.Context
	isSession            bool
	hasClientDecorations bool // client-side decorations: frameless window, own title bar

	mu                sync.Mutex
	daemonClient      *client.Client
	lastError         string
	monitorIntervalMs uint32 // requested Monitor interval in ms, 0 = off
	monitorStop       func()
	quit              chan struct{}

	hasReadSetup bool // System.Setup re-read once per start (refreshSetup); run's goroutine only

	sessionBus *dbus.Conn // settings portal (title bar)

	deviceTest *deviceTest
}

func NewApp(isSession, hasClientDecorations bool) *App {
	app := &App{isSession: isSession, hasClientDecorations: hasClientDecorations, quit: make(chan struct{})}
	app.deviceTest = &deviceTest{emit: func(state DeviceTestState) { runtime.EventsEmit(app.ctx, eventDeviceTest, state) }}
	return app
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	if a.hasClientDecorations {
		a.watchTitlebar()
	}
	go a.run()
}

func (a *App) shutdown(ctx context.Context) {
	a.deviceTest.finish()
	close(a.quit)
	if a.sessionBus != nil {
		a.sessionBus.Close()
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopMonitorLocked()
	if a.daemonClient != nil {
		a.daemonClient.Close()
		a.daemonClient = nil
	}
}

// secondInstance brings the window back when the app is launched again
// (desktop shortcut on the Sense key, launcher).
func (a *App) secondInstance(options.SecondInstanceData) {
	runtime.WindowUnminimise(a.ctx)
	runtime.Show(a.ctx)
}

// run keeps a connection to the daemon, reconnecting when it restarts.
func (a *App) run() {
	for {
		daemonClient, err := client.Connect(a.isSession)
		if err != nil {
			a.setDisconnected(err.Error())
			select {
			case <-a.quit:
				return
			case <-time.After(2 * time.Second):
				continue
			}
		}
		a.serve(daemonClient)
		select {
		case <-a.quit:
			return
		default:
		}
	}
}

// refreshSetup asks acerd, once per start of the app, to re-read System.Setup
// when it lists something to do: the system may have changed since acerd
// started (DKMS builds the modules once the kernel headers are installed).
// It runs before the first state reaches the frontend, so the setup dialog
// opens on fresh items; what changes while the app stays open shows at its
// next start. System.Reload would also do it, but re-probes everything.
func (a *App) refreshSetup(daemonClient *client.Client) {
	if a.hasReadSetup {
		return
	}
	a.hasReadSetup = true
	setup, err := daemonClient.Property(client.IfSystem, "Setup")
	if err != nil {
		return
	}
	items, _ := client.Plain(setup).([]interface{})
	for _, item := range items {
		if state := client.PlainMap(item)["state"]; state == "needed" || state == "manual" {
			_ = daemonClient.Call(client.IfSystem, "RefreshSetup", nil) // an older acerd lacks it: its Setup stays
			return
		}
	}
}

// serve forwards daemon signals until the daemon leaves the bus.
func (a *App) serve(daemonClient *client.Client) {
	conn := daemonClient.Conn()
	signals := make(chan *dbus.Signal, 64)
	conn.Signal(signals)
	defer conn.RemoveSignal(signals)
	_ = conn.AddMatchSignal(
		dbus.WithMatchObjectPath(client.ObjPath),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"),
		dbus.WithMatchMember("PropertiesChanged"),
	)
	_ = conn.AddMatchSignal(
		dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"),
		dbus.WithMatchArg(0, client.BusName),
	)

	a.mu.Lock()
	a.daemonClient, a.lastError = daemonClient, ""
	if a.monitorIntervalMs > 0 {
		a.startMonitorLocked()
	}
	a.mu.Unlock()
	a.refreshSetup(daemonClient)
	a.emitState()
	a.ensureAgent() // first run after install: no login yet to autostart it

	// PropertiesChanged comes in bursts (one per interface); coalesce them.
	var pending <-chan time.Time
	for {
		select {
		case <-a.quit:
			return
		case <-pending:
			pending = nil
			a.emitState()
		case signal, ok := <-signals:
			if !ok {
				a.drop(daemonClient, "connection to D-Bus lost")
				return
			}
			switch signal.Name {
			case "org.freedesktop.DBus.Properties.PropertiesChanged":
				if pending == nil {
					pending = time.After(80 * time.Millisecond)
				}
			case "org.freedesktop.DBus.NameOwnerChanged":
				if len(signal.Body) == 3 && signal.Body[2] == "" {
					a.drop(daemonClient, "acerd stopped")
					return
				}
			}
		}
	}
}

func (a *App) drop(daemonClient *client.Client, reason string) {
	a.mu.Lock()
	a.stopMonitorLocked()
	if a.daemonClient == daemonClient {
		a.daemonClient = nil
	}
	a.mu.Unlock()
	daemonClient.Close()
	a.setDisconnected(reason)
}

func (a *App) setDisconnected(reason string) {
	a.mu.Lock()
	hasChanged := a.lastError != reason
	a.lastError = reason
	a.mu.Unlock()
	if hasChanged {
		a.emitState()
	}
}

func (a *App) emitState() { runtime.EventsEmit(a.ctx, eventState, a.State()) }

func (a *App) client() (*client.Client, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.daemonClient == nil {
		return nil, toUIError(&client.Error{Kind: "Disconnected", Msg: a.lastError})
	}
	return a.daemonClient, nil
}

// State is everything the daemon publishes, one dictionary per interface
// (property names as in docs/api-dbus.md), plus the connection status.
func (a *App) State() map[string]interface{} {
	state := map[string]interface{}{"connected": false}
	a.mu.Lock()
	daemonClient, lastError := a.daemonClient, a.lastError
	a.mu.Unlock()
	if daemonClient == nil {
		state["error"] = lastError
		return state
	}
	interfacesByKey := map[string]string{
		"system": client.IfSystem, "mode": client.IfMode, "fans": client.IfFans,
		"lighting": client.IfLighting, "battery": client.IfBattery, "scenarios": client.IfScenarios,
	}
	for key, interfaceName := range interfacesByKey {
		properties, err := daemonClient.Properties(interfaceName)
		if err != nil {
			state["error"] = err.Error()
			return state
		}
		state[key] = client.PlainMap(properties)
	}
	// Update is newer than the other interfaces: optional
	if properties, err := daemonClient.Properties(client.IfUpdate); err == nil {
		state["update"] = client.PlainMap(properties)
	}
	state["connected"] = true
	return state
}

// Monitor starts (interval > 0) or stops the sample stream. The frontend
// stops it while the window is hidden: without subscribers the daemon does
// not sample at all.
func (a *App) Monitor(intervalMs uint32) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if intervalMs == a.monitorIntervalMs {
		return
	}
	a.stopMonitorLocked()
	a.monitorIntervalMs = intervalMs
	if intervalMs > 0 && a.daemonClient != nil {
		a.startMonitorLocked()
	}
}

func (a *App) startMonitorLocked() {
	samples, stop, err := a.daemonClient.Subscribe(a.monitorIntervalMs)
	if err != nil {
		runtime.LogWarningf(a.ctx, "monitor: %v", err)
		return
	}
	a.monitorStop = stop
	go func() {
		for sample := range samples {
			runtime.EventsEmit(a.ctx, eventSample, client.PlainMap(sample))
		}
	}()
}

func (a *App) stopMonitorLocked() {
	if a.monitorStop != nil {
		a.monitorStop()
		a.monitorStop = nil
	}
}

// call runs one daemon method and turns its refusal into a frontend error.
func (a *App) call(interfaceName, method string, args ...interface{}) error {
	daemonClient, err := a.client()
	if err != nil {
		return err
	}
	return toUIError(daemonClient.Call(interfaceName, method, nil, args...))
}

// toUIError encodes daemon errors as JSON {kind, msg} so the frontend can
// translate the kind and show the daemon's reason as is.
func toUIError(err error) error {
	if err == nil {
		return nil
	}
	clientError := &client.Error{Kind: "Other", Msg: err.Error()}
	errors.As(err, &clientError)
	encoded, _ := json.Marshal(map[string]string{"kind": clientError.Kind, "msg": clientError.Msg})
	return errors.New(string(encoded))
}

func (a *App) SetMode(profile string) error { return a.call(client.IfMode, "Set", profile) }

func (a *App) SetFanMode(fan, mode string) error { return a.call(client.IfFans, "SetMode", fan, mode) }

func (a *App) SetFanSpeed(fan string, percent uint32) error {
	return a.call(client.IfFans, "SetSpeed", fan, percent)
}

func (a *App) SetKeyboardTimeout(seconds uint32) error {
	return a.call(client.IfLighting, "SetKeyboardTimeout", seconds)
}

// SetLight changes the given fields of one lighting device (effect,
// speed, brightness, direction, colors), as Lighting.SetLight does.
func (a *App) SetLight(id string, fields map[string]interface{}) error {
	variantsByField := map[string]dbus.Variant{}
	for fieldName, fieldValue := range fields {
		switch typedValue := fieldValue.(type) {
		case float64: // JSON numbers: speed, brightness
			variantsByField[fieldName] = dbus.MakeVariant(uint32(typedValue))
		case []interface{}: // colors
			colors := make([]string, 0, len(typedValue))
			for _, color := range typedValue {
				colorValue, _ := color.(string)
				colors = append(colors, colorValue)
			}
			variantsByField[fieldName] = dbus.MakeVariant(colors)
		default:
			variantsByField[fieldName] = dbus.MakeVariant(fieldValue)
		}
	}
	return a.call(client.IfLighting, "SetLight", id, variantsByField)
}

func (a *App) SetChargeLimit(on bool) error { return a.call(client.IfBattery, "SetChargeLimit", on) }

func (a *App) StartCalibration() error { return a.call(client.IfBattery, "StartCalibration") }

func (a *App) StopCalibration() error { return a.call(client.IfBattery, "StopCalibration") }

func (a *App) SetUsbCharging(percent uint32) error {
	return a.call(client.IfBattery, "SetUsbCharging", percent)
}

func (a *App) SetLcdOverdrive(on bool) error { return a.call(client.IfSystem, "SetLcdOverdrive", on) }

func (a *App) SetBootSound(on bool) error { return a.call(client.IfSystem, "SetBootSound", on) }

func (a *App) ApplyScenario(name string) error { return a.call(client.IfScenarios, "Apply", name) }

func (a *App) DeleteScenario(name string) error { return a.call(client.IfScenarios, "Delete", name) }

func (a *App) DeactivateScenario() error { return a.call(client.IfScenarios, "Deactivate") }

func (a *App) SetAppSync(on bool) error { return a.call(client.IfScenarios, "SetAppSync", on) }

func (a *App) Reload() error { return a.call(client.IfSystem, "Reload") }

// ApplySetup makes the system changes listed in System.Setup (polkit asks
// for the password) and returns the one-time code of the firmware's key
// enrollment screen, or "" when no key was enrolled.
func (a *App) ApplySetup(ids []string) (string, error) {
	daemonClient, err := a.client()
	if err != nil {
		return "", err
	}
	var code string
	if err := daemonClient.Call(client.IfSystem, "ApplySetup", []interface{}{&code}, ids); err != nil {
		return "", toUIError(err)
	}
	return code, nil
}

// Reboot asks logind to restart the machine, for the setup to take effect.
// Against a development daemon (session bus) it only logs.
func (a *App) Reboot() error {
	if a.isSession {
		runtime.LogInfo(a.ctx, "session bus: not rebooting")
		return nil
	}
	conn, err := dbus.ConnectSystemBus()
	if err != nil {
		return toUIError(err)
	}
	defer conn.Close()
	call := conn.Object("org.freedesktop.login1", "/org/freedesktop/login1").
		Call("org.freedesktop.login1.Manager.Reboot", dbus.FlagAllowInteractiveAuthorization, true)
	return toUIError(call.Err)
}

// CheckUpdate asks acerd to look for a new release now.
func (a *App) CheckUpdate() error { return a.call(client.IfUpdate, "Check") }

// ApplyUpdate installs the newest release (polkit asks for the password);
// Update.State follows the download and the install.
func (a *App) ApplyUpdate() error { return a.call(client.IfUpdate, "Apply") }

func (a *App) SetUpdateAutoCheck(on bool) error { return a.call(client.IfUpdate, "SetAutoCheck", on) }

// ApplyUpdateVersion installs one release, older or newer than the running
// one (polkit asks for the password); Update.State follows it.
func (a *App) ApplyUpdateVersion(version string) error {
	return a.call(client.IfUpdate, "ApplyVersion", version)
}

// UpdateReleases lists the newest releases on GitHub, pre-releases included
// (Version, URL, Published, Prerelease, Signed), newest first.
func (a *App) UpdateReleases() ([]map[string]interface{}, error) {
	daemonClient, err := a.client()
	if err != nil {
		return nil, err
	}
	var releases []map[string]dbus.Variant
	if err := daemonClient.Call(client.IfUpdate, "Releases", []interface{}{&releases}); err != nil {
		return nil, toUIError(err)
	}
	plainReleases := make([]map[string]interface{}, 0, len(releases))
	for _, release := range releases {
		plainReleases = append(plainReleases, client.PlainMap(release))
	}
	return plainReleases, nil
}

// Relaunch starts the app again once this instance has quit (the single
// instance lock goes with it), for an update to take effect.
func (a *App) Relaunch() error {
	exe, err := os.Executable()
	if err != nil {
		return toUIError(err)
	}
	command := exec.Command("/bin/sh", "-c", `while kill -0 "$1" 2>/dev/null; do sleep 0.2; done; exec "$0"`,
		exe, strconv.Itoa(os.Getpid()))
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		return toUIError(err)
	}
	go func() { _ = command.Wait() }()
	runtime.Quit(a.ctx)
	return nil
}

// FanSetting is one fan inside a scenario.
type FanSetting struct {
	Mode  string `json:"mode"`
	Speed uint32 `json:"speed,omitempty"`
}

// Scenario mirrors the daemon format (api-dbus.md §9); empty fields are left
// out so the scenario does not touch them.
type Scenario struct {
	Name        string                `json:"name"`
	ModeAC      string                `json:"mode_ac,omitempty"`
	ModeBattery string                `json:"mode_battery,omitempty"`
	Fans        map[string]FanSetting `json:"fans,omitempty"`
	KbdTimeout  *uint32               `json:"kbd_timeout_s,omitempty"`
	Apps        []string              `json:"apps,omitempty"`
}

func (a *App) SaveScenario(sc Scenario) error {
	variantsByField := map[string]dbus.Variant{"name": dbus.MakeVariant(strings.TrimSpace(sc.Name))}
	if sc.ModeAC != "" {
		variantsByField["mode_ac"] = dbus.MakeVariant(sc.ModeAC)
	}
	if sc.ModeBattery != "" {
		variantsByField["mode_battery"] = dbus.MakeVariant(sc.ModeBattery)
	}
	if len(sc.Fans) > 0 {
		fans := map[string]map[string]dbus.Variant{}
		for fanID, fan := range sc.Fans {
			fanVariants := map[string]dbus.Variant{"mode": dbus.MakeVariant(fan.Mode)}
			if fan.Mode == "manual" {
				fanVariants["speed"] = dbus.MakeVariant(fan.Speed)
			}
			fans[fanID] = fanVariants
		}
		variantsByField["fans"] = dbus.MakeVariant(fans)
	}
	if sc.KbdTimeout != nil {
		variantsByField["kbd_timeout_s"] = dbus.MakeVariant(*sc.KbdTimeout)
	}
	if len(sc.Apps) > 0 {
		variantsByField["apps"] = dbus.MakeVariant(sc.Apps)
	}
	return a.call(client.IfScenarios, "Save", variantsByField)
}

// Autostart reports whether the app starts with the desktop session.
func (a *App) Autostart() bool {
	_, err := os.Stat(autostartPath())
	return err == nil
}

// SetAutostart writes or removes the XDG autostart entry (minimized start).
func (a *App) SetAutostart(on bool) error {
	path := autostartPath()
	if !on {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return toUIError(err)
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return toUIError(err)
	}
	entry := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=%s
Exec=%s --minimized
Icon=%s
X-GNOME-Autostart-enabled=true
`, brand.Name, exe, brand.AppID)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return toUIError(err)
	}
	return toUIError(os.WriteFile(path, []byte(entry), 0o644))
}

func autostartPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "autostart", brand.AppID+".desktop")
}
