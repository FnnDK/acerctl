// acer-tray is the session agent of acerctl: the tray icon
// (StatusNotifierItem) with the quick modes, the process that opens the app
// when the Sense key is set to "app" (a system service cannot start desktop
// apps; acerd sends System.SenseKeyPressed) and the notifications of the
// Turbo key. It exits when none is wanted: tray icon hidden in the user
// settings, the Sense key cycling modes and no Turbo key seen.
package main

import (
	_ "embed"
	"flag"
	"fmt"
	"image/color"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"fyne.io/systray"
	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
	"acerctl/daemon/flavor"
	"acerctl/daemon/usercfg"
)

// The tray takes a bitmap, not SVG: the PNGs are rendered from the SVG
// sources in assets/logo (needs rsvg-convert, from librsvg).
//go:generate rsvg-convert -w 64 -h 64 -o icon.png ../../../assets/logo/n-tray.svg
//go:generate rsvg-convert -w 64 -h 64 -o icon-a.png ../../../assets/logo/a-tray.svg
//go:generate rsvg-convert -w 64 -h 64 -o icon-p.png ../../../assets/logo/p-tray.svg

//go:embed icon.png
var iconNitro []byte

//go:embed icon-a.png
var iconAcer []byte

//go:embed icon-p.png
var iconPredator []byte

// brand is the flavor of the installed app (the installer keeps one):
// its name, icon and the executable the Sense key and the menu open.
var brand = flavor.Detect()

const (
	agentName = "io.github.fnndk.AcerTray"
	agentPath = dbus.ObjectPath("/io/github/fnndk/AcerTray")
)

func trayIcon() []byte {
	switch brand.ID {
	case flavor.Acer.ID:
		return iconAcer
	case flavor.Predator.ID:
		return iconPredator
	}
	return iconNitro
}

// Fixed menu order; profiles missing from the capabilities stay hidden.
var allProfiles = []string{"low-power", "quiet", "balanced", "balanced-performance", "performance"}

func main() {
	useSessionBus := flag.Bool("session", os.Getenv("ACERCTL_SESSION") == "1", "talk to a daemon on the session bus (development)")
	flag.Parse()
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, nil)))

	sessionBus, err := dbus.ConnectSessionBus()
	if err != nil {
		slog.Error("session bus", "err", err)
		os.Exit(1)
	}
	// One agent per session: the GUI starts it again whenever it may be needed.
	if reply, err := sessionBus.RequestName(agentName, dbus.NameFlagDoNotQueue); err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		return
	}
	trayAgent := &agent{useSessionBus: *useSessionBus, sessionBus: sessionBus, config: usercfg.Load(), refresh: make(chan struct{}, 1)}
	setLang(trayAgent.config.Lang)
	if err := sessionBus.Export(trayAgent, agentPath, agentName); err != nil {
		slog.Error("export", "err", err)
		os.Exit(1)
	}

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	go func() { <-signals; trayAgent.quit() }()

	if trayAgent.config.TrayHidden {
		trayAgent.daemonLoop() // only for the Sense and Turbo keys
		return
	}
	systray.Run(trayAgent.onReady, nil)
}

type agent struct {
	useSessionBus bool
	sessionBus    *dbus.Conn
	config        usercfg.Settings

	mu           sync.Mutex
	daemonClient *client.Client
	keyMode      string         // System.SenseKey of the daemon, "" until known
	iconColors   modeIconColors // of the mode icons, from the desktop's appearance

	menu    *menu // nil without the tray icon
	refresh chan struct{}

	updateState string // Update.State at the last redraw, "" before the first
	hasTurboKey bool   // acerd has seen the Turbo key: the agent announces its presses
}

// Reload is called by the GUI after it changes the user settings.
func (a *agent) Reload() *dbus.Error {
	config := usercfg.Load()
	go func() {
		time.Sleep(100 * time.Millisecond) // let the reply go out
		if config.TrayHidden != a.config.TrayHidden || config.Lang != a.config.Lang {
			a.restart() // the icon and its texts are set up once, at start
		}
		a.mu.Lock()
		a.config = config
		a.mu.Unlock()
		a.exitIfIdle()
	}()
	return nil
}

func (a *agent) restart() {
	exe, err := os.Executable()
	if err == nil {
		_ = syscall.Exec(exe, os.Args, os.Environ())
	}
	slog.Error("restart", "err", err)
	a.quit()
}

func (a *agent) quit() {
	if a.menu != nil {
		systray.Quit()
		return
	}
	os.Exit(0)
}

// exitIfIdle ends the agent when it has nothing to do.
func (a *agent) exitIfIdle() {
	a.mu.Lock()
	isIdle := a.config.TrayHidden && a.keyMode != "" && a.keyMode != "app" && !a.hasTurboKey
	a.mu.Unlock()
	if isIdle {
		slog.Info("tray hidden, Sense key cycling modes and no Turbo key: nothing to do")
		a.quit()
	}
}

// ---- daemon ----------------------------------------------------------------

// daemonLoop keeps a connection to acerd, reconnecting when it restarts.
// Without the tray icon, giving up after a while is fine: nothing to show.
func (a *agent) daemonLoop() {
	failures := 0
	for {
		daemonClient, err := client.Connect(a.useSessionBus)
		if err != nil {
			a.setClient(nil)
			if failures++; a.menu == nil && failures > 15 {
				slog.Info("acerd unreachable, exiting", "err", err)
				return
			}
			time.Sleep(2 * time.Second)
			continue
		}
		failures = 0
		a.serve(daemonClient)
	}
}

func (a *agent) setClient(daemonClient *client.Client) {
	a.mu.Lock()
	a.daemonClient = daemonClient
	a.mu.Unlock()
	a.poke()
}

func (a *agent) client() *client.Client {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.daemonClient
}

func (a *agent) poke() {
	select {
	case a.refresh <- struct{}{}:
	default:
	}
}

func (a *agent) serve(daemonClient *client.Client) {
	conn := daemonClient.Conn()
	signals := make(chan *dbus.Signal, 32)
	conn.Signal(signals)
	_ = conn.AddMatchSignal(dbus.WithMatchObjectPath(client.ObjPath),
		dbus.WithMatchInterface("org.freedesktop.DBus.Properties"), dbus.WithMatchMember("PropertiesChanged"))
	// Only acerd itself may send the key press (the bus resolves the name to its owner).
	_ = conn.AddMatchSignal(dbus.WithMatchSender(client.BusName), dbus.WithMatchObjectPath(client.ObjPath),
		dbus.WithMatchInterface(client.IfSystem), dbus.WithMatchMember("SenseKeyPressed"))
	_ = conn.AddMatchSignal(dbus.WithMatchSender(client.BusName), dbus.WithMatchObjectPath(client.ObjPath),
		dbus.WithMatchInterface(client.IfSystem), dbus.WithMatchMember("TurboKeyPressed"))
	_ = conn.AddMatchSignal(dbus.WithMatchSender("org.freedesktop.DBus"),
		dbus.WithMatchMember("NameOwnerChanged"), dbus.WithMatchArg(0, client.BusName))
	owner := ""
	_ = conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, client.BusName).Store(&owner)

	a.setClient(daemonClient)
	a.update()
	var pendingUpdate <-chan time.Time
	for {
		select {
		case <-pendingUpdate:
			pendingUpdate = nil
			a.update()
		case dbusSignal, ok := <-signals:
			if !ok {
				a.setClient(nil)
				return
			}
			switch dbusSignal.Name {
			case "org.freedesktop.DBus.Properties.PropertiesChanged":
				if pendingUpdate == nil {
					pendingUpdate = time.After(80 * time.Millisecond)
				}
			case client.IfSystem + ".SenseKeyPressed":
				if dbusSignal.Sender == owner && len(dbusSignal.Body) == 1 && dbusSignal.Body[0] == "app" {
					openApp()
				}
			case client.IfSystem + ".TurboKeyPressed":
				if dbusSignal.Sender == owner {
					a.announceTurboKey(dbusSignal.Body)
				}
			case "org.freedesktop.DBus.NameOwnerChanged":
				if len(dbusSignal.Body) == 3 && dbusSignal.Body[2] == "" {
					conn.RemoveSignal(signals)
					daemonClient.Close()
					a.setClient(nil)
					return
				}
			}
		}
	}
}

// update reads what the agent needs and refreshes the menu.
func (a *agent) update() {
	daemonClient := a.client()
	if daemonClient == nil {
		return
	}
	if property, err := daemonClient.Property(client.IfSystem, "SenseKey"); err == nil {
		senseKey, _ := property.Value().(string)
		a.mu.Lock()
		a.keyMode = senseKey
		a.mu.Unlock()
	}
	isTurboKeySeen := hasTurboKey(daemonClient)
	a.mu.Lock()
	a.hasTurboKey = isTurboKeySeen
	a.mu.Unlock()
	a.exitIfIdle()
	a.poke()
}

// openApp starts the GUI; a running instance just comes to the front.
func openApp() {
	command := exec.Command(brand.Path())
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err != nil {
		slog.Warn("open app", "err", err)
		return
	}
	go func() { _ = command.Wait() }()
}

// notify shows a desktop notification (daemon refusals).
func (a *agent) notify(title, body string) {
	object := a.sessionBus.Object("org.freedesktop.Notifications", "/org/freedesktop/Notifications")
	object.Call("org.freedesktop.Notifications.Notify", 0, brand.Name, uint32(0),
		brand.AppID, title, body, []string{}, map[string]dbus.Variant{}, int32(5000))
}

func (a *agent) reportError(err error) {
	if err == nil {
		return
	}
	title, message := translate("error"), err.Error()
	if clientError, ok := err.(*client.Error); ok {
		title, message = errTitle(clientError.Kind), clientError.Msg
	}
	a.notify(title, message)
}

// ---- menu ------------------------------------------------------------------

// layout is which sections the machine's menu has. The menu is built once
// with it; when the daemon later reports another one (a module loaded after
// login, a different daemon) the agent restarts to rebuild it.
type layout struct{ hasModes, hasFans, hasScenarios bool }

func layoutOf(capabilities map[string]interface{}) layout {
	_, hasFans := capabilities["fans"]
	_, hasKeyboardBacklight := capabilities["kbd_backlight"]
	hasProfiles := len(asStringList(capabilities["profiles"])) > 0
	// a scenario combines mode, fans and keyboard
	return layout{hasModes: hasProfiles, hasFans: hasFans, hasScenarios: hasProfiles || hasFans || hasKeyboardBacklight}
}

// probeLayout asks the daemon what the machine has; without a daemon the
// menu starts minimal and is rebuilt once it shows up.
func (a *agent) probeLayout() layout {
	daemonClient, err := client.Connect(a.useSessionBus)
	if err != nil {
		return layout{}
	}
	defer daemonClient.Close()
	property, err := daemonClient.Property(client.IfSystem, "Capabilities")
	if err != nil {
		return layout{}
	}
	return layoutOf(client.PlainMap(property))
}

type menu struct {
	layout                                                     layout
	status, open, update, fansMax, scenarioItem, appSync, quit *systray.MenuItem
	activeScenario, leaveScenario                              *systray.MenuItem // shown while a scenario is active
	modes                                                      map[string]*systray.MenuItem
	modeIconPaints                                             map[string]color.NRGBA // the colour each mode icon has

	scenarioNames []string
	scenarioItems map[string]*systray.MenuItem
}

func (a *agent) onReady() {
	systray.SetIcon(trayIcon())
	systray.SetTooltip(brand.Name)
	trayMenu := &menu{layout: a.probeLayout(), modes: map[string]*systray.MenuItem{}, modeIconPaints: map[string]color.NRGBA{}, scenarioItems: map[string]*systray.MenuItem{}}
	trayMenu.status = systray.AddMenuItem(brand.Name, "")
	trayMenu.status.Disable()
	if trayMenu.layout.hasScenarios {
		trayMenu.activeScenario = systray.AddMenuItem("", "")
		trayMenu.activeScenario.Disable()
		trayMenu.activeScenario.Hide()
	}
	trayMenu.open = systray.AddMenuItem(fmt.Sprintf(translate("open"), brand.Name), "")
	trayMenu.update = systray.AddMenuItem("", "")
	trayMenu.update.Hide()
	if trayMenu.layout.hasModes {
		systray.AddSeparator()
		for _, profile := range allProfiles {
			item := systray.AddMenuItemCheckbox(profileName(profile), "", false)
			item.Hide()
			trayMenu.modes[profile] = item
			go a.onClick(item, func() error { return a.call(client.IfMode, "Set", profile) })
		}
		a.followAppearance()
		go watchAppearance(a.sessionBus, a.followAppearance)
	}
	if trayMenu.layout.hasFans || trayMenu.layout.hasScenarios {
		systray.AddSeparator()
	}
	if trayMenu.layout.hasFans {
		trayMenu.fansMax = systray.AddMenuItemCheckbox(translate("fans_max"), "", false)
		go a.onClick(trayMenu.fansMax, func() error {
			mode := "max"
			if trayMenu.fansMax.Checked() {
				mode = "auto"
			}
			return a.call(client.IfFans, "SetMode", "all", mode)
		})
	}
	if trayMenu.layout.hasScenarios {
		trayMenu.scenarioItem = systray.AddMenuItem(translate("scenarios"), "")
		trayMenu.appSync = trayMenu.scenarioItem.AddSubMenuItemCheckbox("App Sync", translate("appsync_hint"), false)
		trayMenu.scenarioItem.AddSeparator()
		go a.onClick(trayMenu.appSync, func() error { return a.call(client.IfScenarios, "SetAppSync", !trayMenu.appSync.Checked()) })
		trayMenu.leaveScenario = systray.AddMenuItem(translate("leave_scenario"), translate("leave_scenario_hint"))
		trayMenu.leaveScenario.Hide()
		go a.onClick(trayMenu.leaveScenario, func() error { return a.call(client.IfScenarios, "Deactivate") })
	}
	systray.AddSeparator()
	trayMenu.quit = systray.AddMenuItem(translate("quit"), "")
	a.menu = trayMenu

	go a.onClick(trayMenu.open, func() error { openApp(); return nil })
	go a.onClick(trayMenu.update, func() error { return a.call(client.IfUpdate, "Apply") })
	go func() {
		for range trayMenu.quit.ClickedCh {
			systray.Quit()
		}
	}()
	go a.menuLoop()
	go a.daemonLoop()
}

func (a *agent) onClick(item *systray.MenuItem, action func() error) {
	for range item.ClickedCh {
		a.reportError(action())
	}
}

func (a *agent) call(interfaceName, method string, args ...interface{}) error {
	daemonClient := a.client()
	if daemonClient == nil {
		return &client.Error{Kind: "Disconnected"}
	}
	return daemonClient.Call(interfaceName, method, nil, args...)
}

// menuLoop redraws the menu from the daemon's properties.
func (a *agent) menuLoop() {
	for range a.refresh {
		a.redraw()
	}
}

func (a *agent) redraw() {
	menu := a.menu
	iconColors := a.currentIconColors()
	daemonClient := a.client()
	if daemonClient == nil {
		menu.status.SetTitle(translate("disconnected"))
		systray.SetTooltip(brand.Name + " — " + translate("disconnected"))
		for profile, item := range menu.modes {
			menu.setModeState(profile, item.Checked(), false, iconColors)
		}
		if menu.fansMax != nil {
			menu.fansMax.Disable()
		}
		if menu.scenarioItem != nil {
			menu.scenarioItem.Disable()
			menu.activeScenario.Hide() // unknown until acerd is back
			menu.leaveScenario.Hide()
		}
		menu.update.Disable()
		return
	}
	system, _ := daemonClient.Properties(client.IfSystem)
	mode, _ := daemonClient.Properties(client.IfMode)
	capabilities := client.PlainMap(system["Capabilities"])
	if layoutOf(capabilities) != menu.layout {
		slog.Info("menu sections changed, rebuilding")
		a.restart()
		return
	}
	plainMode := client.PlainMap(mode)

	current, _ := plainMode["Current"].(string)
	allowed := asStringList(plainMode["Allowed"])
	extras := asStringList(plainMode["Extras"])
	supported := asStringList(capabilities["profiles"])
	for _, profile := range allProfiles {
		item, ok := menu.modes[profile]
		if !ok {
			continue
		}
		if !contains(supported, profile) {
			item.Hide()
			continue
		}
		title := profileName(profile)
		if contains(extras, profile) {
			title += " · " + translate("extra")
		}
		item.SetTitle(title)
		item.Show()
		menu.setModeState(profile, profile == current, contains(allowed, profile), iconColors)
	}

	percentText := fmt.Sprint(plainMode["BatteryPercent"])
	powerSource := translate("ac")
	if plainMode["PowerSource"] == "battery" {
		powerSource = translate("battery")
	}
	status := fmt.Sprintf("%s %% · %s", percentText, powerSource)
	if current != "" {
		status = profileName(current) + " · " + status
	}
	menu.status.SetTitle(status)
	systray.SetTooltip(brand.Name + " — " + status)
	a.redrawUpdate(daemonClient)

	if menu.fansMax != nil {
		fansProperty, _ := daemonClient.Property(client.IfFans, "State")
		fans := client.PlainMap(fansProperty)
		isAllMax := len(fans) > 0
		for _, fan := range fans {
			if fanState, _ := fan.(map[string]interface{}); fanState["mode"] != "max" {
				isAllMax = false
			}
		}
		setChecked(menu.fansMax, isAllMax)
		menu.fansMax.Enable()
	}

	if menu.scenarioItem == nil {
		return
	}
	scenarioVariants, _ := daemonClient.Properties(client.IfScenarios)
	scenarioProperties := client.PlainMap(scenarioVariants)
	active, _ := scenarioProperties["Active"].(string)
	activeApp, _ := scenarioProperties["ActiveApp"].(string)
	menu.scenarioItem.SetTitle(scenariosTitle(active))
	if active == "" {
		menu.activeScenario.Hide()
		menu.leaveScenario.Hide()
	} else {
		menu.activeScenario.SetTitle(activeScenarioText(active, activeApp))
		menu.activeScenario.Show()
		menu.leaveScenario.Show()
	}
	setChecked(menu.appSync, scenarioProperties["AppSync"] == true)
	var names []string
	if scenarioEntries, ok := scenarioProperties["List"].([]interface{}); ok {
		for _, entry := range scenarioEntries {
			if scenario, ok := entry.(map[string]interface{}); ok {
				if name, ok := scenario["name"].(string); ok {
					names = append(names, name)
				}
			}
		}
	}
	if strings.Join(names, "\x00") != strings.Join(menu.scenarioNames, "\x00") {
		for _, item := range menu.scenarioItems {
			item.Remove()
		}
		menu.scenarioItems = map[string]*systray.MenuItem{}
		for _, name := range names {
			item := menu.scenarioItem.AddSubMenuItemCheckbox(menuLabel(name), "", false)
			menu.scenarioItems[name] = item
			go a.onClick(item, func() error { // the checked one: leave it
				if item.Checked() {
					return a.call(client.IfScenarios, "Deactivate")
				}
				return a.call(client.IfScenarios, "Apply", name)
			})
		}
		menu.scenarioNames = names
	}
	for name, item := range menu.scenarioItems {
		setChecked(item, name == active)
	}
	menu.scenarioItem.Enable()
}

// redrawUpdate shows the update item and announces what changed: a new
// release (once per version) and the end of an update started here or in
// the app. After an update with dnf or apt the agent restarts into the new
// binary; rpm-ostree updates wait for the reboot.
func (a *agent) redrawUpdate(daemonClient *client.Client) {
	menu := a.menu
	variants, err := daemonClient.Properties(client.IfUpdate)
	if err != nil { // a daemon without updates
		menu.update.Hide()
		return
	}
	update := client.PlainMap(variants)
	state, _ := update["State"].(string)
	latest, _ := update["Latest"].(string)
	detail, _ := update["Detail"].(string)
	manager, _ := update["Manager"].(string)
	target, _ := update["Target"].(string)
	if target == "" { // an acerd from before ApplyVersion
		target = latest
	}
	isAvailable := update["Available"] == true
	switch {
	case state == "downloading":
		menu.update.SetTitle(fmt.Sprintf(translate("updating"), target))
		menu.update.Disable()
		menu.update.Show()
	case state == "installing":
		menu.update.SetTitle(fmt.Sprintf(translate("updating"), detail))
		menu.update.Disable()
		menu.update.Show()
	case state == "reboot":
		menu.update.SetTitle(fmt.Sprintf(translate("update_reboot"), detail))
		menu.update.Disable()
		menu.update.Show()
	case isAvailable && manager != "" && state != "checking":
		menu.update.SetTitle(fmt.Sprintf(translate("update_to"), latest))
		menu.update.Enable()
		menu.update.Show()
	case state != "checking":
		menu.update.Hide()
	}

	a.mu.Lock()
	previousState := a.updateState
	a.updateState = state
	notifiedVersion := a.config.UpdateNotified
	a.mu.Unlock()
	isBusy := previousState == "downloading" || previousState == "installing"
	switch {
	case isBusy && state == "done":
		a.notify(translate("updated"), fmt.Sprintf(translate("updated_body"), detail))
		go func() { time.Sleep(3 * time.Second); a.restart() }()
	case isBusy && state == "reboot":
		a.notify(fmt.Sprintf(translate("update_reboot"), detail), translate("update_reboot_body"))
	case isBusy && state == "failed":
		a.notify(translate("update_failed"), strings.SplitN(detail, "\n", 2)[0])
	case isAvailable && state == "idle" && latest != notifiedVersion:
		body := translate("update_available_body")
		if manager == "" {
			body = translate("update_available_script")
		}
		a.notify(fmt.Sprintf(translate("update_available"), latest), body)
		config := usercfg.Load()
		config.UpdateNotified = latest
		if err := usercfg.Save(config); err != nil {
			slog.Warn("settings", "err", err)
		}
		a.mu.Lock()
		a.config.UpdateNotified = latest
		a.mu.Unlock()
	}
}

func setChecked(item *systray.MenuItem, isChecked bool) {
	if isChecked != item.Checked() {
		if isChecked {
			item.Check()
		} else {
			item.Uncheck()
		}
	}
}

func asStringList(value interface{}) []string {
	list, _ := value.([]string)
	return list
}

func contains(list []string, item string) bool {
	for _, element := range list {
		if element == item {
			return true
		}
	}
	return false
}

// ---- texts -------------------------------------------------------------------

var isPortuguese bool

// setLang picks the texts: the language chosen in the GUI, else the locale.
func setLang(lang string) {
	if lang == "" {
		lang = firstEnv("LC_ALL", "LC_MESSAGES", "LANG")
	}
	isPortuguese = strings.HasPrefix(lang, "pt")
}

func firstEnv(keys ...string) string {
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			return value
		}
	}
	return ""
}

var texts = map[string][2]string{ // en, pt
	"open":         {"Open %s", "Abrir o %s"},
	"fans_max":     {"Fans at maximum", "Ventoinhas no máximo"},
	"scenarios":    {"Scenarios", "Cenários"},
	"appsync_hint": {"Apply scenarios when their apps run", "Aplicar cenários quando os apps deles abrirem"},
	"quit":         {"Hide until next login", "Ocultar até o próximo login"},
	"disconnected": {"acerd is not running", "acerd não está rodando"},
	"extra":        {"extra", "extra"},
	"ac":           {"on AC", "na tomada"},
	"battery":      {"on battery", "na bateria"},
	"error":        {"Error", "Erro"},

	"scenarios_active":    {"Scenarios: %s", "Cenários: %s"},
	"scenario_by_hand":    {"Scenario: %s · applied by hand", "Cenário: %s · aplicado manualmente"},
	"scenario_by_app":     {"Scenario: %s · App Sync, %s running", "Cenário: %s · App Sync, %s aberto"},
	"leave_scenario":      {"Deactivate scenario", "Desativar cenário"},
	"leave_scenario_hint": {"Go back to the settings from before the scenario", "Voltar às configurações de antes do cenário"},

	"update_to":               {"Update to %s…", "Atualizar para %s…"},
	"updating":                {"Updating to %s…", "Atualizando para %s…"},
	"update_reboot":           {"Restart to use acerctl %s", "Reinicie para usar o acerctl %s"},
	"update_reboot_body":      {"The update is installed and takes effect after the restart.", "A atualização está instalada e vale depois de reiniciar."},
	"update_available":        {"acerctl %s is available", "acerctl %s disponível"},
	"update_available_body":   {"Update from this menu or in the app's settings.", "Atualize por este menu ou nas configurações do app."},
	"update_available_script": {"This install came from the scripts: update it with install.sh.", "Esta instalação veio dos scripts: atualize com o install.sh."},
	"updated":                 {"acerctl updated", "acerctl atualizado"},
	"updated_body":            {"Version %s is installed.", "Versão %s instalada."},
	"update_failed":           {"The update failed", "A atualização falhou"},

	"low-power": {"Eco", "Eco"}, "quiet": {"Quiet", "Silencioso"}, "balanced": {"Balanced", "Equilibrado"},
	"balanced-performance": {"Performance", "Desempenho"}, "performance": {"Turbo", "Turbo"},

	"err.NotSupported":    {"Not supported on this laptop", "Não suportado neste notebook"},
	"err.NotAllowed":      {"Not allowed right now", "Não permitido agora"},
	"err.InvalidArgument": {"Invalid value", "Valor inválido"},
	"err.Hardware":        {"Hardware error", "Erro do hardware"},
	"err.AccessDenied":    {"Not authorized", "Não autorizado"},
	"err.Disconnected":    {"acerd is not running", "acerd não está rodando"},
	"err.Failed":          {"Failed", "Falhou"},
}

func translate(key string) string {
	pair, ok := texts[key]
	if !ok {
		return key
	}
	if isPortuguese {
		return pair[1]
	}
	return pair[0]
}

func profileName(profile string) string {
	if _, ok := texts[profile]; ok {
		return translate(profile)
	}
	return profile
}

// scenariosTitle labels the scenarios submenu, naming the active one.
func scenariosTitle(active string) string {
	if active == "" {
		return translate("scenarios")
	}
	return fmt.Sprintf(translate("scenarios_active"), menuLabel(active))
}

// activeScenarioText is the status line of the active scenario and what
// applied it: App Sync, for the app that is running, or the user.
func activeScenarioText(active, activeApp string) string {
	if activeApp == "" {
		return fmt.Sprintf(translate("scenario_by_hand"), menuLabel(active))
	}
	return fmt.Sprintf(translate("scenario_by_app"), menuLabel(active), menuLabel(activeApp))
}

// menuLabel escapes a name for a menu label: dbusmenu reads a single
// underscore as an access key and "__" as the underscore itself.
func menuLabel(text string) string {
	return strings.ReplaceAll(text, "_", "__")
}

func errTitle(kind string) string {
	if _, ok := texts["err."+kind]; ok {
		return translate("err." + kind)
	}
	return kind
}
