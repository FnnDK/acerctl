package devicetest

import (
	"context"
	"fmt"
	"reflect"
	"time"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/client"
)

// setting is something the checks change: how to read it and write it, and
// what it was before the test.
type setting struct {
	name   string // key of settingNames
	read   func() (interface{}, error)
	write  func(value interface{}) error
	before interface{}
	isHeld bool // left as the test set it, for the power-off step
}

// fanSetting is a fan's mode, and its speed only when it is manual.
type fanSetting struct {
	mode    string
	percent uint32
}

// neutralLight is what a device that cannot be read, and that acerd never
// set, is left with: nobody knows what it showed.
var neutralLight = map[string]interface{}{"effect": "static", "brightness": uint32(50), "colors": []string{"#ffffff"}}

func (t *Test) property(interfaceName, name string) (interface{}, error) {
	property, err := t.daemon.Property(interfaceName, name)
	return client.Plain(property), err
}

// propertySetting is a setting that is one property of acerd, written by a
// method that takes its value.
func (t *Test) propertySetting(name, interfaceName, propertyName, method string) *setting {
	return &setting{
		name:  name,
		read:  func() (interface{}, error) { return t.property(interfaceName, propertyName) },
		write: func(value interface{}) error { return t.daemon.Call(interfaceName, method, nil, value) },
	}
}

// addSettings lists the settings of this laptop.
func (t *Test) addSettings() {
	if t.has("profiles") {
		t.settings = append(t.settings, t.propertySetting("mode", client.IfMode, "Current", "Set"))
	}
	for _, fan := range t.fanIDs() {
		t.settings = append(t.settings, t.fanSetting(fan))
	}
	if t.has("kbd_backlight") {
		t.settings = append(t.settings, &setting{
			name: "keyboard_timeout",
			read: func() (interface{}, error) {
				keyboard, err := t.property(client.IfLighting, "Keyboard")
				return client.PlainMap(keyboard)["timeout_s"], err
			},
			write: func(value interface{}) error {
				return t.daemon.Call(client.IfLighting, "SetKeyboardTimeout", nil, value)
			},
		})
	}
	if t.batteryHas("charge_limit") {
		t.settings = append(t.settings, t.propertySetting("charge_limit", client.IfBattery, "ChargeLimit", "SetChargeLimit"))
	}
	if t.has("usb_charging") {
		t.settings = append(t.settings, t.propertySetting("usb_charging", client.IfBattery, "UsbCharging", "SetUsbCharging"))
	}
	if t.has("lcd_overdrive") {
		t.settings = append(t.settings, t.propertySetting("lcd_overdrive", client.IfSystem, "LcdOverdrive", "SetLcdOverdrive"))
	}
	if t.has("boot_sound") {
		t.settings = append(t.settings, t.propertySetting("boot_sound", client.IfSystem, "BootSound", "SetBootSound"))
	}
	for _, device := range t.lightIDs() {
		if !t.isLightLocked(device) {
			t.settings = append(t.settings, t.lightSetting(device))
		}
	}
}

func (t *Test) fanSetting(fan string) *setting {
	return &setting{
		name: "fan/" + fan,
		read: func() (interface{}, error) {
			fans, err := t.property(client.IfFans, "State")
			state := client.PlainMap(client.PlainMap(fans)[fan])
			current := fanSetting{}
			current.mode, _ = state["mode"].(string)
			if current.mode == "manual" {
				current.percent, _ = state["speed"].(uint32)
			}
			return current, err
		},
		write: func(value interface{}) error {
			target := value.(fanSetting)
			if target.mode == "manual" {
				return t.daemon.Call(client.IfFans, "SetSpeed", nil, fan, target.percent)
			}
			return t.daemon.Call(client.IfFans, "SetMode", nil, fan, target.mode)
		},
	}
}

func (t *Test) lightSetting(device string) *setting {
	return &setting{
		name: "light/" + device,
		read: func() (interface{}, error) {
			devices, err := t.property(client.IfLighting, "Devices")
			state, isKnown := client.PlainMap(devices)[device].(map[string]interface{})
			if err != nil || !isKnown {
				return nil, err
			}
			delete(state, "readback")
			return state, nil
		},
		write: func(value interface{}) error {
			state, isKnown := value.(map[string]interface{})
			if !isKnown {
				state = neutralLight
			}
			return t.setLight(device, state)
		},
	}
}

func (t *Test) setLight(device string, state map[string]interface{}) error {
	fields := map[string]dbus.Variant{}
	for name, value := range state {
		fields[name] = dbus.MakeVariant(value)
	}
	return t.daemon.Call(client.IfLighting, "SetLight", nil, device, fields)
}

// setting returns the one with that name; the checks only ask for those of
// their own capability.
func (t *Test) setting(name string) *setting {
	for _, setting := range t.settings {
		if setting.name == name {
			return setting
		}
	}
	panic("devicetest: no setting " + name)
}

// remember notes what every setting is before the test.
func (t *Test) remember() error {
	for _, setting := range t.settings {
		value, err := setting.read()
		if err != nil {
			return fmt.Errorf("read the %s: %w", settingNames[setting.name], err)
		}
		setting.before = value
	}
	t.followPowerSource()
	return nil
}

// putBack writes back the settings that changed and returns the names of
// those that did not go back.
func (t *Test) putBack() []string {
	t.followPowerSource()
	names := []string{}
	for _, setting := range t.settings {
		if setting.isHeld {
			continue
		}
		// an unknown light reads as unknown again only if no check changed it
		if value, err := setting.read(); err == nil && reflect.DeepEqual(value, setting.before) {
			continue
		}
		if err := setting.write(setting.before); err != nil {
			names = append(names, setting.name)
			continue
		}
		// a light that could not be read has nothing to be compared with
		if setting.before != nil && !t.reads(context.Background(), setting, setting.before) {
			names = append(names, setting.name)
		}
	}
	return names
}

// unknownBefore names the lights whose state before the test nobody knows:
// they are left with neutralLight.
func (t *Test) unknownBefore() []string {
	names := []string{}
	for _, setting := range t.settings {
		if setting.before != nil {
			continue
		}
		if value, err := setting.read(); err == nil && value != nil {
			names = append(names, setting.name)
		}
	}
	return names
}

// keeps writes value and says whether the setting reads back as it.
func (t *Test) keeps(ctx context.Context, target *setting, value interface{}) (bool, error) {
	if err := target.write(value); err != nil {
		return false, err
	}
	return t.reads(ctx, target, value), nil
}

// reads waits for the setting to read as value.
func (t *Test) reads(ctx context.Context, target *setting, value interface{}) bool {
	for deadline := time.Now().Add(t.waits.keep); ; pause(ctx, t.waits.poll) {
		if current, err := target.read(); err == nil && reflect.DeepEqual(current, value) {
			return true
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return false
		}
	}
}
