package hw

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// EffectParams says which LightState fields an effect uses.
type EffectParams struct {
	Color     bool
	Speed     bool
	Direction bool
}

// Effects are the lighting effects the daemon knows. The first eight are the
// ones the gaming WMI interface numbers 0-7 for the EC keyboard and light bar
// (method 20 byte 0, docs/firmware-wmi.md §11); the rest are the other
// effects of the PH16-71's USB keyboard, with the fields predator-sense's
// keyboard_rgb.rs gives them.
var Effects = map[string]EffectParams{
	"static":    {Color: true},
	"breathing": {Color: true, Speed: true},
	"neon":      {Speed: true},
	"wave":      {Speed: true, Direction: true},
	"shifting":  {Color: true, Speed: true, Direction: true},
	"zoom":      {Color: true, Speed: true},
	"meteor":    {Color: true, Speed: true},
	"twinkling": {Color: true, Speed: true},
	"snake":     {Color: true, Speed: true},
	"ripple":    {Color: true, Speed: true},
	"rainbow":   {Speed: true},
	"rain":      {Color: true, Speed: true},
	"lightning": {Color: true, Speed: true},
	"spot":      {Color: true, Speed: true},
	"stars":     {Color: true, Speed: true},
	"fireball":  {Color: true, Speed: true},
	"snow":      {Color: true, Speed: true},
	"heartbeat": {Color: true, Speed: true},
}

// LightDevice is one RGB lighting device and what its firmware accepts.
type LightDevice struct {
	ID         string   // keyboard, lightbar, logo
	Effects    []string // keys of Effects, in display order
	Zones      uint32   // "static" takes one colour per zone; 0 = one colour for the device
	Speed      Range    // effect speed steps, higher is faster (1-9 on the keyboards)
	Directions []string // "left", "right"; empty when no effect has a direction
	// Params replaces the Effects entry of an effect that uses other fields
	// on this device (the light bar's wave takes a colour).
	Params map[string]EffectParams
	// Readback is false when the device cannot be read (USB keyboards): the
	// daemon then shows what it last applied.
	Readback bool
	// NeedsWake is a device that stays dark after boot, resume or brightness
	// 0 until it gets a breathing frame, while its readback already shows the
	// new state (the PH16-71's light bar): restores always rewrite it.
	NeedsWake bool
	// Locked is a device whose Set format no hardware test has confirmed yet
	// (§11): it is only read, and Set and Restore answer ErrLightingLocked.
	Locked bool
}

// params is what an effect uses on this device.
func (d LightDevice) params(effect string) EffectParams {
	if params, ok := d.Params[effect]; ok {
		return params
	}
	return Effects[effect]
}

// LightState is the effect of one device. Fields an effect does not use are
// zero (Normalize clears them).
type LightState struct {
	Effect     string   `json:"effect"`
	Speed      uint32   `json:"speed,omitempty"`
	Brightness uint32   `json:"brightness"` // percent
	Direction  string   `json:"direction,omitempty"`
	Colors     []string `json:"colors,omitempty"` // "#rrggbb": one per zone for a zoned "static", else one
}

// Lighting is the RGB keyboard and the other LEDs (light bar, logo).
type Lighting interface {
	Devices() []LightDevice
	// Get reads a device back; ErrNoReadback when Readback is false.
	Get(id string) (LightState, error)
	Set(id string, state LightState) error
	// Restore is Set at boot and on resume: a NeedsWake device gets its
	// breathing frame first.
	Restore(id string, state LightState) error
}

// ErrNoReadback is Lighting.Get on a device that cannot be read.
var ErrNoReadback = errors.New("the device cannot be read back")

// ErrLightingLocked is Set and Restore on a Locked device. Its text is what
// the daemon answers clients, so it says why and what to do.
var ErrLightingLocked = errors.New("changes to this lighting device are off until a lighting test confirms " +
	"its format, so that an untested command cannot hang the embedded controller or leave the lighting " +
	"in an odd state; to turn them on, run tools/lighting-test.sh and send its report in a GitHub issue " +
	"(docs/hardware-reports.md, \"Lighting test\")")

var hexColor = regexp.MustCompile(`^#[0-9a-f]{6}$`)

// Default is the state shown for a device before anything is known: its first
// effect, white, half brightness, middle speed.
func (d LightDevice) Default() LightState {
	state, _ := d.Normalize(LightState{Effect: d.Effects[0], Brightness: 50, Colors: []string{"#ffffff"}})
	return state
}

// Normalize fits a state to the device: it fills a missing speed, direction
// or colour from the defaults, spreads one colour over the zones of a zoned
// "static" and keeps only the first colour elsewhere, clears what the effect
// does not use, and rejects values the firmware would not take.
func (d LightDevice) Normalize(state LightState) (LightState, error) {
	isKnown := false
	for _, effect := range d.Effects {
		isKnown = isKnown || effect == state.Effect
	}
	if !isKnown {
		return state, fmt.Errorf("effect %q not in %v", state.Effect, d.Effects)
	}
	params := d.params(state.Effect)
	if state.Brightness > 100 {
		return state, fmt.Errorf("brightness %d is not a percentage", state.Brightness)
	}

	if !params.Speed {
		state.Speed = 0
	} else if state.Speed == 0 {
		state.Speed = (d.Speed.Min + d.Speed.Max + 1) / 2
	} else if state.Speed < d.Speed.Min || state.Speed > d.Speed.Max {
		return state, fmt.Errorf("speed %d outside %d-%d", state.Speed, d.Speed.Min, d.Speed.Max)
	}

	switch {
	case !params.Direction || len(d.Directions) == 0:
		state.Direction = ""
	case state.Direction == "":
		state.Direction = d.Directions[0]
	default:
		isDirectionKnown := false
		for _, direction := range d.Directions {
			isDirectionKnown = isDirectionKnown || direction == state.Direction
		}
		if !isDirectionKnown {
			return state, fmt.Errorf("direction %q not in %v", state.Direction, d.Directions)
		}
	}

	if !params.Color {
		state.Colors = nil
		return state, nil
	}
	colors := make([]string, 0, len(state.Colors))
	for _, color := range state.Colors {
		color = strings.ToLower(color)
		if !strings.HasPrefix(color, "#") {
			color = "#" + color
		}
		if !hexColor.MatchString(color) {
			return state, fmt.Errorf("colour %q is not #rrggbb", color)
		}
		colors = append(colors, color)
	}
	if len(colors) == 0 {
		colors = []string{"#ffffff"}
	}
	wantedColors := 1
	if state.Effect == "static" && d.Zones > 0 {
		wantedColors = int(d.Zones)
	}
	if len(colors) > wantedColors {
		if wantedColors > 1 {
			return state, fmt.Errorf("%d colours for %d zones", len(colors), wantedColors)
		}
		colors = colors[:1]
	}
	for len(colors) < wantedColors {
		colors = append(colors, colors[len(colors)-1])
	}
	state.Colors = colors
	return state, nil
}

// lightCaps is the System.Capabilities entry of the lighting devices.
func lightCaps(devices []LightDevice) map[string]interface{} {
	out := map[string]interface{}{}
	for _, d := range devices {
		var colorEffects, speedEffects, directionEffects []string
		for _, effect := range d.Effects {
			params := d.params(effect)
			if params.Color {
				colorEffects = append(colorEffects, effect)
			}
			if params.Speed {
				speedEffects = append(speedEffects, effect)
			}
			if params.Direction && len(d.Directions) > 0 {
				directionEffects = append(directionEffects, effect)
			}
		}
		out[d.ID] = map[string]interface{}{
			"effects":        d.Effects,
			"with_color":     nonNilStrings(colorEffects),
			"with_speed":     nonNilStrings(speedEffects),
			"with_direction": nonNilStrings(directionEffects),
			"zones":          d.Zones,
			"speed":          d.Speed,
			"directions":     nonNilStrings(d.Directions),
			"readback":       d.Readback,
			"locked":         d.Locked,
		}
	}
	return out
}

func nonNilStrings(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}
