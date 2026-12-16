package main

import (
	"bytes"
	"embed"
	"image"
	"image/color"
	"image/png"
	"log/slog"
	"math"
	"os"
	"strings"

	"acerctl/daemon/flavor"
)

// The modes carry the GUI's own icons (gui/frontend/src/icons.ts), rendered
// as white masks and painted here in the colours of the menu's text.
//go:generate sh ../../../tools/tray-mode-icons.sh modeicons

//go:embed modeicons/*.png
var modeIconMasks embed.FS

// Menu item icons are bitmaps the panel does not recolour, so the accent
// (and the grey for menus of unknown style) has to read on light and dark
// menus. Between these luminances a colour keeps a 3:1 contrast on GNOME's
// (#fafafb, #36363a) and Breeze's (#eff0f1, #292c30).
const (
	minIconLuminance = 0.215
	maxIconLuminance = 0.25
)

// modeIconColors are the colours of the mode icons, which follow the menu's
// text: its colour for a mode, the accent for the active one, and the
// disabled text's opacity for a mode that cannot be chosen now (the panel
// greys a disabled item's label but not its bitmap icon).
type modeIconColors struct {
	text, active color.NRGBA
	dimmedAlpha  uint8
}

type menuStyle int

const (
	unknownMenu menuStyle = iota
	darkMenu
	lightMenu
)

// menuStyleOf tells light from dark menus by the portal's color-scheme. GNOME
// Shell is dark unless the user prefers light; elsewhere "no preference"
// says nothing about the menus.
func menuStyleOf(colorScheme uint32, hasColorScheme, isGnome bool) menuStyle {
	switch {
	case !hasColorScheme:
		return unknownMenu
	case colorScheme == prefersLight:
		return lightMenu
	case colorScheme == prefersDark || isGnome:
		return darkMenu
	}
	return unknownMenu
}

// iconColorsFor gives GNOME Shell's menu text (gnome-shell-{dark,light}.css:
// .popup-menu and .popup-menu-item:insensitive) and, when the style is not
// known, a grey that reads on both.
func iconColorsFor(style menuStyle, accent color.NRGBA) modeIconColors {
	colors := modeIconColors{text: menuTone(color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}), active: menuTone(accent), dimmedAlpha: 0x80}
	switch style {
	case darkMenu:
		colors.text = color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	case lightMenu:
		colors.text = color.NRGBA{R: 0x22, G: 0x22, B: 0x26, A: 0xff}
		colors.dimmedAlpha = 0x66
	}
	return colors
}

// followAppearance reads the desktop's accent and style and has the menu
// repainted with them.
func (a *agent) followAppearance() {
	accent, hasAccent := desktopAccent(a.sessionBus)
	if !hasAccent {
		accent = flavorAccent()
	}
	colorScheme, hasColorScheme := desktopColorScheme(a.sessionBus)
	isGnome := strings.Contains(os.Getenv("XDG_CURRENT_DESKTOP"), "GNOME")
	colors := iconColorsFor(menuStyleOf(colorScheme, hasColorScheme, isGnome), accent)
	a.mu.Lock()
	a.iconColors = colors
	a.mu.Unlock()
	a.poke()
}

func (a *agent) currentIconColors() modeIconColors {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.iconColors
}

// setModeState shows a mode's item as the active one or not and as
// available or not, its icon in the matching colour; the icon is sent again
// only when it changes.
func (m *menu) setModeState(profile string, isActive, isEnabled bool, colors modeIconColors) {
	item := m.modes[profile]
	setChecked(item, isActive)
	if isEnabled {
		item.Enable()
	} else {
		item.Disable()
	}
	tint := colors.text
	if isActive {
		tint = colors.active
	}
	if !isEnabled {
		tint.A = colors.dimmedAlpha
	}
	if m.modeIconPaints[profile] == tint {
		return
	}
	m.modeIconPaints[profile] = tint
	if icon := modeIcon(profile, tint); icon != nil {
		item.SetIcon(icon)
	}
}

// flavorAccent is the app's accent (--g1 in gui/frontend/src/style.css).
func flavorAccent() color.NRGBA {
	switch brand.ID {
	case flavor.Acer.ID:
		return color.NRGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 0xff}
	case flavor.Predator.ID:
		return color.NRGBA{R: 0x5a, G: 0x95, B: 0xd8, A: 0xff}
	}
	return color.NRGBA{R: 0xff, G: 0x1b, B: 0x19, A: 0xff}
}

// menuTone brings a colour's luminance into the icons' range, keeping its
// hue: a dark one is mixed with white, a light one scaled towards black.
func menuTone(base color.NRGBA) color.NRGBA {
	linear := [3]float64{toLinear(base.R), toLinear(base.G), toLinear(base.B)}
	luminance := 0.2126*linear[0] + 0.7152*linear[1] + 0.0722*linear[2]
	for i := range linear {
		switch {
		case luminance < minIconLuminance:
			linear[i] += (1 - linear[i]) * (minIconLuminance - luminance) / (1 - luminance)
		case luminance > maxIconLuminance:
			linear[i] *= maxIconLuminance / luminance
		}
	}
	return color.NRGBA{R: fromLinear(linear[0]), G: fromLinear(linear[1]), B: fromLinear(linear[2]), A: 0xff}
}

// toLinear and fromLinear convert an sRGB level to linear light and back.
func toLinear(level uint8) float64 {
	value := float64(level) / 255
	if value <= 0.04045 {
		return value / 12.92
	}
	return math.Pow((value+0.055)/1.055, 2.4)
}

func fromLinear(value float64) uint8 {
	if value <= 0.0031308 {
		value *= 12.92
	} else {
		value = 1.055*math.Pow(value, 1/2.4) - 0.055
	}
	return uint8(math.Round(math.Max(0, math.Min(1, value)) * 255))
}

// modeIcon is the PNG of a mode's menu item in one colour (its alpha an
// opacity), nil for a mode without an icon.
func modeIcon(profile string, tint color.NRGBA) []byte {
	mask, err := modeIconMasks.ReadFile("modeicons/" + profile + ".png")
	if err != nil {
		return nil
	}
	icon, err := tinted(mask, tint)
	if err != nil {
		slog.Warn("mode icon", "profile", profile, "err", err)
		return nil
	}
	return icon
}

// tinted paints a PNG mask in one colour, its alpha scaling the mask's.
func tinted(mask []byte, tint color.NRGBA) ([]byte, error) {
	source, err := png.Decode(bytes.NewReader(mask))
	if err != nil {
		return nil, err
	}
	bounds := source.Bounds()
	painted := image.NewNRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, alpha := source.At(x, y).RGBA()
			painted.SetNRGBA(x, y, color.NRGBA{R: tint.R, G: tint.G, B: tint.B, A: uint8(alpha >> 8 * uint32(tint.A) / 0xff)})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, painted); err != nil {
		return nil, err
	}
	return encoded.Bytes(), nil
}
