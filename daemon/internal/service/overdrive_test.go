package service

import (
	"errors"
	"strings"
	"testing"

	"github.com/godbus/dbus/v5"
)

func lcdOverdriveProp(t *testing.T, conn *dbus.Conn) bool {
	t.Helper()
	variant, err := conn.Object(busName, objectPath).GetProperty(ifSystem + ".LcdOverdrive")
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

// The switch follows the firmware: offered and written where the simulated
// model has it, refused as not supported where it does not (the ANV15-52,
// whose firmware answers 0xFF).
func TestLcdOverdrive(t *testing.T) {
	t.Run("PHN16-72", func(t *testing.T) {
		startPrivateBus(t)
		_, conn := startSimulatedDaemon(t, "PHN16-72")
		if !hasCapability(t, conn, "lcd_overdrive") || lcdOverdriveProp(t, conn) {
			t.Fatal("want the lcd_overdrive capability with the overdrive off at start")
		}
		for _, isOn := range []bool{true, false} {
			if err := conn.Object(busName, objectPath).Call(ifSystem+".SetLcdOverdrive", 0, isOn).Err; err != nil {
				t.Fatal(err)
			}
			if got := lcdOverdriveProp(t, conn); got != isOn {
				t.Fatalf("LcdOverdrive = %v after setting %v", got, isOn)
			}
		}
	})
	t.Run("ANV15-52", func(t *testing.T) {
		startPrivateBus(t)
		_, conn := startSimulatedDaemon(t, "ANV15-52")
		if hasCapability(t, conn, "lcd_overdrive") || lcdOverdriveProp(t, conn) {
			t.Fatal("want no lcd_overdrive capability and the property off")
		}
		err := conn.Object(busName, objectPath).Call(ifSystem+".SetLcdOverdrive", 0, true).Err
		var dbusErr dbus.Error
		if !errors.As(err, &dbusErr) || !strings.HasSuffix(dbusErr.Name, ".NotSupported") {
			t.Fatalf("SetLcdOverdrive on a model without it: %v", err)
		}
	})
}
