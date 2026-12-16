package main

import (
	"os/exec"
	"syscall"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
	"acerctl/daemon/usercfg"
)

// The session agent (acer-tray) shows the tray icon, opens this app on the
// Sense key and announces the Turbo key. It starts at login (XDG autostart)
// and exits when none is wanted; the GUI tells it about changes and starts
// it when needed.

const (
	agentName   = "io.github.fnndk.AcerTray"
	agentPath   = dbus.ObjectPath("/io/github/fnndk/AcerTray")
	agentBinary = "acer-tray"
)

// TrayShown tells whether the tray icon is on (user setting).
func (a *App) TrayShown() bool { return !usercfg.Load().TrayHidden }

// SetTrayShown turns the tray icon on or off.
func (a *App) SetTrayShown(on bool) error {
	config := usercfg.Load()
	config.TrayHidden = !on
	if err := usercfg.Save(config); err != nil {
		return toUIError(err)
	}
	a.ensureAgent()
	return nil
}

// Lang is the language chosen in Settings ("" follows the system).
func (a *App) Lang() string { return usercfg.Load().Lang }

// SetLang saves the language for the GUI and the tray agent.
func (a *App) SetLang(lang string) error {
	if lang != "pt" && lang != "en" {
		lang = ""
	}
	config := usercfg.Load()
	config.Lang = lang
	if err := usercfg.Save(config); err != nil {
		return toUIError(err)
	}
	a.ensureAgent()
	return nil
}

// SetSenseKey chooses what the Sense key does: "app" or "cycle" (daemon).
func (a *App) SetSenseKey(action string) error {
	if err := a.call(client.IfSystem, "SetSenseKey", action); err != nil {
		return err
	}
	a.ensureAgent()
	return nil
}

// SetTurboKey chooses what the Turbo key does: "turbo" or "cycle" (daemon).
func (a *App) SetTurboKey(action string) error {
	return a.call(client.IfSystem, "SetTurboKey", action)
}

// ensureAgent reloads a running agent or starts one when it has a job.
func (a *App) ensureAgent() {
	conn := a.sessionBus // opened for the title bar; not on desktops with a system frame
	if conn == nil {
		var err error
		if conn, err = dbus.SessionBus(); err != nil {
			return
		}
	}
	var isRunning bool
	_ = conn.BusObject().Call("org.freedesktop.DBus.NameHasOwner", 0, agentName).Store(&isRunning)
	if isRunning {
		conn.Object(agentName, agentPath).Go(agentName+".Reload", 0, nil)
		return
	}
	isNeeded := !usercfg.Load().TrayHidden
	if daemonClient, err := a.client(); err == nil {
		if senseKey, err := daemonClient.Property(client.IfSystem, "SenseKey"); err == nil && senseKey.Value() == "app" {
			isNeeded = true
		}
		if capabilities, err := daemonClient.Property(client.IfSystem, "Capabilities"); err == nil && client.PlainMap(capabilities)["turbo_key"] == true {
			isNeeded = true // it announces the Turbo key's presses
		}
	}
	if !isNeeded {
		return
	}
	binaryPath, err := exec.LookPath(agentBinary)
	if err != nil {
		binaryPath = "/usr/local/bin/" + agentBinary
	}
	command := exec.Command(binaryPath)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := command.Start(); err == nil {
		go func() { _ = command.Wait() }()
	}
}
