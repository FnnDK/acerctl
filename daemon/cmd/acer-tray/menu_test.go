package main

import (
	"bytes"
	"image/color"
	"image/png"
	"testing"
)

func TestEveryModeHasATintedIcon(t *testing.T) {
	tint := color.NRGBA{R: 0x35, G: 0x84, B: 0xe4, A: 0xff}
	for _, profile := range allProfiles {
		icon := modeIcon(profile, tint)
		if icon == nil {
			t.Fatalf("%s: no icon (go generate ./cmd/acer-tray)", profile)
		}
		decoded, err := png.Decode(bytes.NewReader(icon))
		if err != nil {
			t.Fatalf("%s: %v", profile, err)
		}
		bounds := decoded.Bounds()
		hasStroke := false
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				pixel := color.NRGBAModel.Convert(decoded.At(x, y)).(color.NRGBA)
				if pixel.A == 0 {
					continue
				}
				hasStroke = true
				if pixel.R != tint.R || pixel.G != tint.G || pixel.B != tint.B {
					t.Fatalf("%s: pixel %d,%d is %v, want the tint %v", profile, x, y, pixel, tint)
				}
			}
		}
		if !hasStroke {
			t.Errorf("%s: the icon is empty", profile)
		}
	}
	if modeIcon("unknown", tint) != nil {
		t.Error("a mode without an icon got one")
	}
}

func TestAccentFromPortalValue(t *testing.T) {
	cases := []struct {
		value     interface{}
		want      color.NRGBA
		hasAccent bool
	}{
		{[]interface{}{0.207843, 0.517647, 0.894118}, color.NRGBA{R: 0x35, G: 0x84, B: 0xe4, A: 0xff}, true}, // GNOME's blue
		{[]interface{}{-1.0, -1.0, -1.0}, color.NRGBA{}, false},                                              // none set
		{[]interface{}{0.5, 0.5}, color.NRGBA{}, false},
		{"blue", color.NRGBA{}, false},
	}
	for _, testCase := range cases {
		got, hasAccent := accentFromValue(testCase.value)
		if got != testCase.want || hasAccent != testCase.hasAccent {
			t.Errorf("accentFromValue(%v) = %v, %v; want %v, %v", testCase.value, got, hasAccent, testCase.want, testCase.hasAccent)
		}
	}
}

func TestMenuToneKeepsContrastOnLightAndDarkMenus(t *testing.T) {
	menus := []color.NRGBA{
		{R: 0xfa, G: 0xfa, B: 0xfb, A: 0xff}, {R: 0x36, G: 0x36, B: 0x3a, A: 0xff}, // GNOME
		{R: 0xef, G: 0xf0, B: 0xf1, A: 0xff}, {R: 0x29, G: 0x2c, B: 0x30, A: 0xff}, // Breeze
	}
	accents := []color.NRGBA{
		{R: 0x35, G: 0x84, B: 0xe4, A: 0xff}, {R: 0xc8, G: 0x88, B: 0x00, A: 0xff}, {R: 0x91, G: 0x41, B: 0xac, A: 0xff}, // GNOME blue, yellow, purple
		{R: 0xff, G: 0x1b, B: 0x19, A: 0xff}, {R: 0x22, G: 0xc5, B: 0x5e, A: 0xff}, // Nitro, Acer
		{R: 0xff, G: 0xff, B: 0xff, A: 0xff}, {R: 0x00, G: 0x00, B: 0x00, A: 0xff},
	}
	for _, accent := range accents {
		tone := menuTone(accent)
		for _, background := range menus {
			if ratio := contrast(tone, background); ratio < 3 {
				t.Errorf("menuTone(%v) = %v: contrast %.2f on %v, want at least 3", accent, tone, ratio, background)
			}
		}
	}
	if blue := (color.NRGBA{R: 0x35, G: 0x84, B: 0xe4, A: 0xff}); menuTone(blue) != blue {
		t.Errorf("menuTone changed GNOME's blue, already in range: %v", menuTone(blue))
	}
}

func TestMenuStyleFollowsTheColorScheme(t *testing.T) {
	cases := []struct {
		colorScheme             uint32
		hasColorScheme, isGnome bool
		want                    menuStyle
	}{
		{prefersLight, true, true, lightMenu},
		{prefersDark, true, false, darkMenu},
		{noColorPreference, true, true, darkMenu}, // GNOME Shell's default style
		{noColorPreference, true, false, unknownMenu},
		{prefersLight, false, true, unknownMenu}, // no portal
	}
	for _, testCase := range cases {
		if got := menuStyleOf(testCase.colorScheme, testCase.hasColorScheme, testCase.isGnome); got != testCase.want {
			t.Errorf("menuStyleOf(%d, %v, %v) = %d, want %d", testCase.colorScheme, testCase.hasColorScheme, testCase.isGnome, got, testCase.want)
		}
	}
}

func TestModeIconsTakeTheMenuTextColours(t *testing.T) {
	accent := color.NRGBA{R: 0x35, G: 0x84, B: 0xe4, A: 0xff}
	white := color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
	cases := []struct {
		style       menuStyle
		text        color.NRGBA
		dimmedAlpha uint8
	}{
		{darkMenu, white, 0x80},
		{lightMenu, color.NRGBA{R: 0x22, G: 0x22, B: 0x26, A: 0xff}, 0x66},
		{unknownMenu, menuTone(white), 0x80},
	}
	for _, testCase := range cases {
		colors := iconColorsFor(testCase.style, accent)
		if colors.text != testCase.text || colors.dimmedAlpha != testCase.dimmedAlpha || colors.active != accent {
			t.Errorf("iconColorsFor(%d) = %+v, want text %v, dimmed %#x, active %v", testCase.style, colors, testCase.text, testCase.dimmedAlpha, accent)
		}
	}
}

func TestDimmedIconIsTranslucent(t *testing.T) {
	icon := modeIcon("balanced", color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0x80})
	decoded, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		t.Fatal(err)
	}
	var maxAlpha uint8
	bounds := decoded.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if alpha := color.NRGBAModel.Convert(decoded.At(x, y)).(color.NRGBA).A; alpha > maxAlpha {
				maxAlpha = alpha
			}
		}
	}
	if maxAlpha == 0 || maxAlpha > 0x80 {
		t.Errorf("dimmed icon's strongest alpha is %#x, want up to 0x80", maxAlpha)
	}
}

func contrast(first, second color.NRGBA) float64 {
	luminance := func(shade color.NRGBA) float64 {
		return 0.2126*toLinear(shade.R) + 0.7152*toLinear(shade.G) + 0.0722*toLinear(shade.B)
	}
	lighter, darker := luminance(first), luminance(second)
	if lighter < darker {
		lighter, darker = darker, lighter
	}
	return (lighter + 0.05) / (darker + 0.05)
}

func TestActiveScenarioTexts(t *testing.T) {
	defer func(wasPortuguese bool) { isPortuguese = wasPortuguese }(isPortuguese)
	cases := []struct {
		isPortuguese      bool
		active, activeApp string
		line, submenu     string
	}{
		{false, "", "", "", "Scenarios"},
		{false, "Gaming", "", "Scenario: Gaming · applied by hand", "Scenarios: Gaming"},
		{false, "Gaming", "steam", "Scenario: Gaming · App Sync, steam running", "Scenarios: Gaming"},
		{true, "Jogos", "eldenring_x64.exe", "Cenário: Jogos · App Sync, eldenring__x64.exe aberto", "Cenários: Jogos"},
		{true, "Meu_cenário", "", "Cenário: Meu__cenário · aplicado manualmente", "Cenários: Meu__cenário"},
	}
	for _, testCase := range cases {
		isPortuguese = testCase.isPortuguese
		if testCase.active != "" {
			if got := activeScenarioText(testCase.active, testCase.activeApp); got != testCase.line {
				t.Errorf("activeScenarioText(%q, %q) = %q, want %q", testCase.active, testCase.activeApp, got, testCase.line)
			}
		}
		if got := scenariosTitle(testCase.active); got != testCase.submenu {
			t.Errorf("scenariosTitle(%q) = %q, want %q", testCase.active, got, testCase.submenu)
		}
	}
}
