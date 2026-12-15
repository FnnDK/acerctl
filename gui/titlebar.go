package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/godbus/dbus/v5"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Where apps draw their own title bar (GNOME and other GTK desktops) the
// window is frameless; the frontend draws the title bar and takes from the
// desktop what a native GNOME title bar would use: the button layout
// (org.gnome.desktop.wm.preferences button-layout) and the window-*-symbolic
// icons of the current icon theme, read at runtime. Where the compositor
// decorates windows (KDE, LXQt) the window keeps its system frame, which
// brings the desktop's own theme, button order and window snapping.

const (
	eventTitlebar = "titlebar"

	portalDest             = "org.freedesktop.portal.Desktop"
	portalPath             = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalInterface        = "org.freedesktop.portal.Settings"
	windowManagerNamespace = "org.gnome.desktop.wm.preferences"
	interfaceNamespace     = "org.gnome.desktop.interface"
)

// shouldUseClientDecorations tells whether the app draws its own title bar.
// ACERCTL_DECORATIONS=client|server overrides the guess from
// XDG_CURRENT_DESKTOP (a colon-separated list, e.g. "KDE" or "ubuntu:GNOME").
func shouldUseClientDecorations() bool {
	switch value := os.Getenv("ACERCTL_DECORATIONS"); value {
	case "client":
		return true
	case "server":
		return false
	case "":
	default:
		fmt.Fprintf(os.Stderr, "%s: ignoring ACERCTL_DECORATIONS=%q (client or server)\n", brand.Binary, value)
	}
	for _, desktop := range strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":") {
		switch strings.ToUpper(strings.TrimSpace(desktop)) {
		case "KDE", "LXQT":
			return false
		}
	}
	return true
}

// Titlebar is the button layout (left and right of the title) and the SVG
// of each button icon found in the icon theme (missing ones are left out;
// the frontend has its own fallback).
type Titlebar struct {
	Client bool              `json:"client"` // false: system frame, no own title bar
	Left   []string          `json:"left"`
	Right  []string          `json:"right"`
	Icons  map[string]string `json:"icons"`
}

// Titlebar reads the layout and icons now.
func (a *App) Titlebar() Titlebar {
	if !a.hasClientDecorations {
		return Titlebar{}
	}
	left, right := parseLayout(a.readSetting(windowManagerNamespace, "button-layout"))
	theme := a.readSetting(interfaceNamespace, "icon-theme")
	icons := map[string]string{}
	for _, name := range []string{"window-minimize", "window-maximize", "window-restore", "window-close"} {
		if svg := findIcon(theme, name+"-symbolic"); svg != "" {
			icons[name] = svg
		}
	}
	return Titlebar{Client: true, Left: left, Right: right, Icons: icons}
}

// watchTitlebar re-sends the title bar when the desktop setting changes.
func (a *App) watchTitlebar() {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return
	}
	a.sessionBus = conn
	if err := conn.AddMatchSignal(
		dbus.WithMatchObjectPath(portalPath),
		dbus.WithMatchInterface(portalInterface),
		dbus.WithMatchMember("SettingChanged"),
	); err != nil {
		return
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	go func() {
		for signal := range signals {
			if len(signal.Body) < 2 {
				continue
			}
			namespace, _ := signal.Body[0].(string)
			key, _ := signal.Body[1].(string)
			if (namespace == windowManagerNamespace && key == "button-layout") || (namespace == interfaceNamespace && key == "icon-theme") {
				runtime.EventsEmit(a.ctx, eventTitlebar, a.Titlebar())
			}
		}
	}()
}

// readSetting reads a desktop setting through the settings portal (works on the
// host and inside a Flatpak), falling back to gsettings.
func (a *App) readSetting(namespace, key string) string {
	if conn := a.sessionBus; conn != nil {
		portalObject := conn.Object(portalDest, portalPath)
		var variant dbus.Variant
		if err := portalObject.Call(portalInterface+".ReadOne", 0, namespace, key).Store(&variant); err == nil {
			if value, ok := variant.Value().(string); ok {
				return value
			}
		}
		// Portal version 1 only has Read, which nests the value in one more variant.
		if err := portalObject.Call(portalInterface+".Read", 0, namespace, key).Store(&variant); err == nil {
			if inner, ok := variant.Value().(dbus.Variant); ok {
				variant = inner
			}
			if value, ok := variant.Value().(string); ok {
				return value
			}
		}
	}
	output, err := exec.Command("gsettings", "get", namespace, key).Output()
	if err != nil {
		return ""
	}
	return strings.Trim(strings.TrimSpace(string(output)), "'")
}

// parseLayout turns "appmenu:minimize,maximize,close" into the window buttons
// on each side. Without a readable setting all three go on the right.
func parseLayout(layout string) (left, right []string) {
	if layout == "" {
		return nil, []string{"minimize", "maximize", "close"}
	}
	leftPart, rightPart, _ := strings.Cut(layout, ":")
	pick := func(part string) []string {
		buttons := []string{} // empty, not nil: the frontend gets [] rather than null
		for _, button := range strings.Split(part, ",") {
			switch button = strings.TrimSpace(button); button {
			case "minimize", "maximize", "close":
				buttons = append(buttons, button)
			}
		}
		return buttons
	}
	return pick(leftPart), pick(rightPart)
}

// findIcon looks for a symbolic icon in the theme and then in Adwaita, in the
// XDG data directories (GNOME ≥ 46 keeps them in symbolic/ui, older Adwaita
// in scalable/ui or scalable/actions).
func findIcon(theme, name string) string {
	var bases []string
	if dataHome := os.Getenv("XDG_DATA_HOME"); dataHome != "" {
		bases = append(bases, dataHome)
	} else if home, err := os.UserHomeDir(); err == nil {
		bases = append(bases, filepath.Join(home, ".local/share"))
	}
	dataDirs := os.Getenv("XDG_DATA_DIRS")
	if dataDirs == "" {
		dataDirs = "/usr/local/share:/usr/share"
	}
	bases = append(bases, filepath.SplitList(dataDirs)...)
	themes := []string{"Adwaita"}
	if theme != "" && theme != "Adwaita" {
		themes = []string{theme, "Adwaita"}
	}
	for _, themeName := range themes {
		for _, base := range bases {
			for _, sub := range []string{"symbolic/ui", "scalable/ui", "scalable/actions"} {
				content, err := os.ReadFile(filepath.Join(base, "icons", themeName, sub, name+".svg"))
				if err == nil && len(content) < 64<<10 {
					return string(content)
				}
			}
		}
	}
	return ""
}

func (a *App) Minimise()       { runtime.WindowMinimise(a.ctx) }
func (a *App) ToggleMaximise() { runtime.WindowToggleMaximise(a.ctx) }
func (a *App) Close()          { runtime.Quit(a.ctx) }

// IsMaximised tells the frontend whether to show the restore icon and drop
// the rounded corners.
func (a *App) IsMaximised() bool { return runtime.WindowIsMaximised(a.ctx) }
