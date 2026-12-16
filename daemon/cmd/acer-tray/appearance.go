package main

import (
	"context"
	"image/color"
	"math"
	"time"

	"github.com/godbus/dbus/v5"
)

// The desktop's appearance comes from the Settings portal (GNOME 47+,
// Plasma 6), namespace org.freedesktop.appearance: accent-color, an sRGB
// (ddd) in [0, 1] (a component out of that range means the user set none),
// and color-scheme, u: 0 no preference, 1 prefers dark, 2 prefers light.
const (
	portalName          = "org.freedesktop.portal.Desktop"
	portalPath          = dbus.ObjectPath("/org/freedesktop/portal/desktop")
	portalSettings      = "org.freedesktop.portal.Settings"
	appearanceNamespace = "org.freedesktop.appearance"
	accentKey           = "accent-color"
	colorSchemeKey      = "color-scheme"
)

const (
	noColorPreference = 0
	prefersDark       = 1
	prefersLight      = 2
)

// readAppearance reads one appearance setting; false without it or without the portal.
func readAppearance(conn *dbus.Conn, key string) (interface{}, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var value dbus.Variant
	err := conn.Object(portalName, portalPath).CallWithContext(ctx, portalSettings+".ReadOne", 0, appearanceNamespace, key).Store(&value)
	if err != nil {
		return nil, false
	}
	return value.Value(), true
}

// desktopAccent reads the accent colour; false when the desktop has none.
func desktopAccent(conn *dbus.Conn) (color.NRGBA, bool) {
	value, ok := readAppearance(conn, accentKey)
	if !ok {
		return color.NRGBA{}, false
	}
	return accentFromValue(value)
}

// desktopColorScheme reads the light or dark preference; false without the portal.
func desktopColorScheme(conn *dbus.Conn) (uint32, bool) {
	value, ok := readAppearance(conn, colorSchemeKey)
	if !ok {
		return noColorPreference, false
	}
	colorScheme, ok := value.(uint32)
	return colorScheme, ok
}

// watchAppearance calls onChange whenever the accent colour or the colour
// scheme changes.
func watchAppearance(conn *dbus.Conn, onChange func()) {
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	_ = conn.AddMatchSignal(dbus.WithMatchObjectPath(portalPath), dbus.WithMatchInterface(portalSettings),
		dbus.WithMatchMember("SettingChanged"), dbus.WithMatchArg(0, appearanceNamespace))
	for dbusSignal := range signals {
		if dbusSignal.Name != portalSettings+".SettingChanged" || len(dbusSignal.Body) != 3 || dbusSignal.Body[0] != appearanceNamespace {
			continue
		}
		if key := dbusSignal.Body[1]; key == accentKey || key == colorSchemeKey {
			onChange()
		}
	}
}

// accentFromValue reads the portal's (ddd), which D-Bus decodes as three float64.
func accentFromValue(value interface{}) (color.NRGBA, bool) {
	components, ok := value.([]interface{})
	if !ok || len(components) != 3 {
		return color.NRGBA{}, false
	}
	var levels [3]uint8
	for i, component := range components {
		level, ok := component.(float64)
		if !ok || level < 0 || level > 1 {
			return color.NRGBA{}, false
		}
		levels[i] = uint8(math.Round(level * 255))
	}
	return color.NRGBA{R: levels[0], G: levels[1], B: levels[2], A: 0xff}, true
}
