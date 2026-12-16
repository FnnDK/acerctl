package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func systemBoolProp(t *testing.T, conn *dbus.Conn, name string) bool {
	t.Helper()
	variant, err := conn.Object(busName, objectPath).GetProperty(ifSystem + "." + name)
	if err != nil {
		t.Fatal(err)
	}
	isOn, _ := variant.Value().(bool)
	return isOn
}

func hasCapability(t *testing.T, conn *dbus.Conn, name string) bool {
	t.Helper()
	variant, err := conn.Object(busName, objectPath).GetProperty(ifSystem + ".Capabilities")
	if err != nil {
		t.Fatal(err)
	}
	capabilities, _ := variant.Value().(map[string]dbus.Variant)
	_, ok := capabilities[name]
	return ok
}

// Each firmware switch follows the firmware: offered and written where the
// simulated model has it, refused as not supported where it does not (the
// ANV15-52, whose firmware answers 0xFF for overdrive and status 1 for the
// boot sound).
func TestFirmwareSwitches(t *testing.T) {
	for _, tc := range []struct {
		setting     firmwareSwitch
		capability  string
		isOnAtStart bool // on the simulated PHN16-72
	}{
		{lcdOverdrive, "lcd_overdrive", false},
		{bootSound, "boot_sound", true},
	} {
		setter := ifSystem + ".Set" + tc.setting.property
		t.Run(tc.setting.property+"/PHN16-72", func(t *testing.T) {
			startPrivateBus(t)
			_, conn := startSimulatedDaemon(t, "PHN16-72")
			if !hasCapability(t, conn, tc.capability) || systemBoolProp(t, conn, tc.setting.property) != tc.isOnAtStart {
				t.Fatalf("want the %s capability with %s %v at start", tc.capability, tc.setting.property, tc.isOnAtStart)
			}
			for _, isOn := range []bool{!tc.isOnAtStart, tc.isOnAtStart} {
				if err := conn.Object(busName, objectPath).Call(setter, 0, isOn).Err; err != nil {
					t.Fatal(err)
				}
				if got := systemBoolProp(t, conn, tc.setting.property); got != isOn {
					t.Fatalf("%s = %v after setting %v", tc.setting.property, got, isOn)
				}
			}
		})
		t.Run(tc.setting.property+"/ANV15-52", func(t *testing.T) {
			startPrivateBus(t)
			_, conn := startSimulatedDaemon(t, "ANV15-52")
			if hasCapability(t, conn, tc.capability) || systemBoolProp(t, conn, tc.setting.property) {
				t.Fatalf("want no %s capability and %s off", tc.capability, tc.setting.property)
			}
			err := conn.Object(busName, objectPath).Call(setter, 0, true).Err
			var dbusErr dbus.Error
			if !errors.As(err, &dbusErr) || !strings.HasSuffix(dbusErr.Name, ".NotSupported") {
				t.Fatalf("%s on a model without it: %v", setter, err)
			}
		})
	}
}
