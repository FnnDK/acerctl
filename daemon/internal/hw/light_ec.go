package hw

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// The firmware's lighting through acer-wmi-extras (docs/firmware-wmi.md §11):
// kbd_rgb and lightbar_rgb are method 20/21 on targets 1 and 2, as
// "<effect> <speed> <brightness> <direction> <rrggbb>"; kbd_rgb_zones is
// methods 6/7 on the four keyboard zones; logo_rgb is methods 12/13,
// "<brightness> <rrggbb>". Each attribute exists only where the firmware
// answers its Get call.
const (
	kbdRGBAttr      = "kbd_rgb"
	kbdZonesAttr    = "kbd_rgb_zones"
	lightBarRGBAttr = "lightbar_rgb"
	logoRGBAttr     = "logo_rgb"
)

var leftRight = []string{"left", "right"}

// ecKeyboardEffects are method 20's effects on the keyboard, in the order of
// their numbers 0-7 (Linuwu-Sense).
var ecKeyboardEffects = []string{"static", "breathing", "neon", "wave", "shifting", "zoom", "meteor", "twinkling"}

// lightBarEffectCodes are method 20's effects on the PH16-71's light bar
// (predator-sense, measured there): static is 0xFF and reads back as 0;
// 6 and 7 (scanner, strobe) are left out until the app has them.
var lightBarEffectCodes = map[string]byte{"static": 0xff, "breathing": 1, "neon": 2, "rainbow": 3, "wave": 4, "ripple": 5}

func ecKeyboardDevice(zones uint32) LightDevice {
	return LightDevice{ID: "keyboard", Effects: ecKeyboardEffects, Zones: zones, Speed: Range{1, 9}, Directions: leftRight, Readback: true}
}

var lightBarDevice = LightDevice{ID: "lightbar", Effects: []string{"static", "breathing", "neon", "rainbow", "wave", "ripple"},
	Speed: Range{1, 5}, Params: map[string]EffectParams{"wave": {Color: true, Speed: true}}, Readback: true, NeedsWake: true}

// logoDevice is the PHN16-72's lid logo (nekro-sense): a colour and a
// brightness, no effects.
var logoDevice = LightDevice{ID: "logo", Effects: []string{"static"}, Readback: true}

// ecFrame is one kbd_rgb or lightbar_rgb line.
type ecFrame struct {
	effect, speed, brightness, direction uint32
	color                                string // rrggbb
}

func (f ecFrame) String() string {
	return fmt.Sprintf("%d %d %d %d %s", f.effect, f.speed, f.brightness, f.direction, f.color)
}

func parseECFrame(text string) (ecFrame, error) {
	fields := strings.Fields(text)
	if len(fields) != 5 {
		return ecFrame{}, fmt.Errorf("lighting line %q is not <effect> <speed> <brightness> <direction> <rrggbb>", text)
	}
	var numbers [4]uint32
	for i := range numbers {
		number, err := strconv.ParseUint(fields[i], 10, 8)
		if err != nil {
			return ecFrame{}, fmt.Errorf("lighting line %q: %w", text, err)
		}
		numbers[i] = uint32(number)
	}
	return ecFrame{numbers[0], numbers[1], numbers[2], numbers[3], fields[4]}, nil
}

// wireColor is a state's colour as the attributes take it, black when the
// effect has none.
func wireColor(state LightState) string {
	if len(state.Colors) == 0 {
		return "000000"
	}
	return strings.TrimPrefix(state.Colors[0], "#")
}

// ecChannel is one target of methods 20/21: the keyboard or the light bar.
type ecChannel struct {
	dev            LightDevice
	attr           string
	zonesAttr      string // kbd_rgb_zones when the keyboard has zones
	effectCodes    map[string]byte
	directionCodes map[string]byte
	idleDirection  uint32                         // sent when the effect has no direction
	writeAttr      func(path, value string) error // writeStr; tests record the writes
}

func newECKeyboard(zonesAttr string) *ecChannel {
	codes := map[string]byte{}
	for i, effect := range ecKeyboardEffects {
		codes[effect] = byte(i)
	}
	zones := uint32(0)
	if zonesAttr != "" {
		zones = 4
	}
	return &ecChannel{dev: ecKeyboardDevice(zones), attr: kbdRGBAttr, zonesAttr: zonesAttr, effectCodes: codes,
		directionCodes: map[string]byte{"left": 1, "right": 2}, writeAttr: writeStr}
}

// newECLightBar is the light bar, whose frames always carry direction 1, as
// predator-sense sends them.
func newECLightBar() *ecChannel {
	return &ecChannel{dev: lightBarDevice, attr: lightBarRGBAttr, effectCodes: lightBarEffectCodes, idleDirection: 1, writeAttr: writeStr}
}

func (c *ecChannel) device() LightDevice { return c.dev }

func (c *ecChannel) effectName(code uint32) (string, bool) {
	for effect, effectCode := range c.effectCodes {
		if uint32(effectCode) == code {
			return effect, true
		}
	}
	if code == 0 && c.effectCodes["static"] == 0xff {
		return "static", true // the light bar reads its static back as 0
	}
	return "", false
}

func (c *ecChannel) directionName(code uint32) string {
	for direction, directionCode := range c.directionCodes {
		if uint32(directionCode) == code {
			return direction
		}
	}
	return ""
}

func (c *ecChannel) get() (LightState, error) {
	text, err := readStr(filepath.Join(extrasDir, c.attr))
	if err != nil {
		return LightState{}, err
	}
	frame, err := parseECFrame(text)
	if err != nil {
		return LightState{}, err
	}
	effect, ok := c.effectName(frame.effect)
	if !ok {
		return LightState{}, fmt.Errorf("%s reports effect %d, which has no name here", c.dev.ID, frame.effect)
	}
	state := LightState{Effect: effect, Speed: frame.speed, Brightness: frame.brightness,
		Direction: c.directionName(frame.direction), Colors: []string{"#" + frame.color}}
	if effect == "static" && c.zonesAttr != "" {
		zones, err := readStr(filepath.Join(extrasDir, c.zonesAttr))
		if err != nil {
			return LightState{}, err
		}
		state.Colors = nil
		for _, zone := range strings.Fields(zones) {
			state.Colors = append(state.Colors, "#"+zone)
		}
	}
	return c.dev.Normalize(state)
}

func (c *ecChannel) frame(state LightState) ecFrame {
	direction := c.idleDirection
	if code, ok := c.directionCodes[state.Direction]; ok {
		direction = uint32(code)
	}
	return ecFrame{uint32(c.effectCodes[state.Effect]), state.Speed, state.Brightness, direction, wireColor(state)}
}

func (c *ecChannel) write(frame ecFrame) error {
	return c.writeAttr(filepath.Join(extrasDir, c.attr), frame.String())
}

// set writes one frame. A zoned static writes the zone colours first, then
// static at the brightness: the order RaptorSense confirmed on an AN515-57
// (and an owner on a PHN16-71), where a static frame sent first left the
// colours stored but unseen on some firmware. A device that needs waking
// gets a breathing frame first when it may be dark: at a restore, or when
// it reads back at brightness 0.
func (c *ecChannel) set(state LightState, isRestore bool) error {
	if c.dev.NeedsWake && state.Effect != "breathing" && state.Brightness > 0 && (isRestore || c.isDark()) {
		wake := state
		wake.Effect, wake.Speed = "breathing", c.dev.Speed.Min
		if len(wake.Colors) == 0 {
			wake.Colors = []string{"#ffffff"}
		}
		if err := c.write(c.frame(wake)); err != nil {
			return err
		}
	}
	if state.Effect == "static" && c.zonesAttr != "" {
		zones := make([]string, len(state.Colors))
		for i, color := range state.Colors {
			zones[i] = strings.TrimPrefix(color, "#")
		}
		if err := c.writeAttr(filepath.Join(extrasDir, c.zonesAttr), strings.Join(zones, " ")); err != nil {
			return err
		}
		return c.write(ecFrame{effect: uint32(c.effectCodes["static"]), brightness: state.Brightness, color: "000000"})
	}
	return c.write(c.frame(state))
}

// isDark is true when the device reads back at brightness 0, or cannot be read.
func (c *ecChannel) isDark() bool {
	state, err := c.get()
	return err != nil || state.Brightness == 0
}

// ecLogo is the lid logo of logo_rgb.
type ecLogo struct{}

func (ecLogo) device() LightDevice { return logoDevice }

func (ecLogo) get() (LightState, error) {
	text, err := readStr(filepath.Join(extrasDir, logoRGBAttr))
	if err != nil {
		return LightState{}, err
	}
	fields := strings.Fields(text)
	if len(fields) != 2 {
		return LightState{}, fmt.Errorf("logo line %q is not <brightness> <rrggbb>", text)
	}
	brightness, err := strconv.ParseUint(fields[0], 10, 8)
	if err != nil {
		return LightState{}, fmt.Errorf("logo line %q: %w", text, err)
	}
	return logoDevice.Normalize(LightState{Effect: "static", Brightness: uint32(brightness), Colors: []string{"#" + fields[1]}})
}

func (ecLogo) set(state LightState, _ bool) error {
	return writeStr(filepath.Join(extrasDir, logoRGBAttr), fmt.Sprintf("%d %s", state.Brightness, wireColor(state)))
}

// ecLightBackends are the devices whose attributes acer-wmi-extras created.
// Where the firmware answers the logo's methods, the light bar target is the
// logo's on/off switch (nekro-sense, PHN16-72), not a light bar of its own.
func ecLightBackends() []lightBackend {
	var backends []lightBackend
	if exists(filepath.Join(extrasDir, kbdRGBAttr)) {
		zonesAttr := ""
		if exists(filepath.Join(extrasDir, kbdZonesAttr)) {
			zonesAttr = kbdZonesAttr
		}
		backends = append(backends, newECKeyboard(zonesAttr))
	}
	if exists(filepath.Join(extrasDir, logoRGBAttr)) {
		backends = append(backends, ecLogo{})
	} else if exists(filepath.Join(extrasDir, lightBarRGBAttr)) {
		backends = append(backends, newECLightBar())
	}
	return backends
}
