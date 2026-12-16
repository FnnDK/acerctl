package service

import (
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

// turboKeyPress is one System.TurboKeyPressed signal.
type turboKeyPress struct{ action, mode, refused string }

// watchTurboKey collects System.TurboKeyPressed signals.
func watchTurboKey(t *testing.T, conn *dbus.Conn) <-chan turboKeyPress {
	t.Helper()
	if err := conn.AddMatchSignal(dbus.WithMatchInterface(ifSystem), dbus.WithMatchMember("TurboKeyPressed")); err != nil {
		t.Fatal(err)
	}
	signals := make(chan *dbus.Signal, 8)
	conn.Signal(signals)
	presses := make(chan turboKeyPress, 8)
	go func() {
		for signal := range signals {
			if signal.Name != ifSystem+".TurboKeyPressed" || len(signal.Body) != 3 {
				continue
			}
			action, _ := signal.Body[0].(string)
			mode, _ := signal.Body[1].(string)
			refused, _ := signal.Body[2].(string)
			presses <- turboKeyPress{action, mode, refused}
		}
	}()
	return presses
}

func callDaemon(conn *dbus.Conn, method string, args ...interface{}) error {
	return conn.Object(busName, objectPath).Call(method, 0, args...).Err
}

// pressTurboKey presses the simulated key and returns what acerd announced.
func pressTurboKey(t *testing.T, conn *dbus.Conn, presses <-chan turboKeyPress) turboKeyPress {
	t.Helper()
	if err := callDaemon(conn, ifSimulation+".PressTurboKey"); err != nil {
		t.Fatal(err)
	}
	select {
	case press := <-presses:
		return press
	case <-time.After(5 * time.Second):
		t.Fatal("no TurboKeyPressed after a press")
		return turboKeyPress{}
	}
}

func hasTurboKeyCapability(conn *dbus.Conn) bool {
	variant, err := conn.Object(busName, objectPath).GetProperty(ifSystem + ".Capabilities")
	if err != nil {
		return false
	}
	capabilities, _ := variant.Value().(map[string]dbus.Variant)
	isSeen, _ := capabilities["turbo_key"].Value().(bool)
	return isSeen
}

func TestTurboKeyTogglesTurbo(t *testing.T) {
	startPrivateBus(t)
	_, conn := startSimulatedDaemon(t, "PH16-71")
	presses := watchTurboKey(t, conn)
	if hasTurboKeyCapability(conn) {
		t.Fatal("turbo_key before any press")
	}
	if err := callDaemon(conn, ifMode+".Set", "quiet"); err != nil {
		t.Fatal(err)
	}

	// acer_wmi moves quiet to balanced; acerd turns Turbo on instead
	if press := pressTurboKey(t, conn, presses); press != (turboKeyPress{"turbo", "performance", ""}) {
		t.Fatalf("first press: %+v", press)
	}
	if mode := currentMode(conn); mode != "performance" {
		t.Fatalf("mode after the first press: %s", mode)
	}
	if !hasTurboKeyCapability(conn) {
		t.Error("turbo_key missing after a press")
	}
	// acer_wmi wraps to low-power; acerd goes back to the mode before Turbo
	if press := pressTurboKey(t, conn, presses); press != (turboKeyPress{"turbo", "quiet", ""}) {
		t.Fatalf("second press: %+v", press)
	}

	// below 40 % on AC: Turbo refused, the mode stays
	if err := callDaemon(conn, ifSimulation+".SetPower", "ac", uint32(30)); err != nil {
		t.Fatal(err)
	}
	if press := pressTurboKey(t, conn, presses); press != (turboKeyPress{"turbo", "quiet", "charge"}) {
		t.Fatalf("low charge: %+v", press)
	}
	// on battery: refused too, from the mode the daemon keeps there
	if err := callDaemon(conn, ifSimulation+".SetPower", "battery", uint32(80)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "battery mode", func() bool { return currentMode(conn) == "balanced" })
	time.Sleep(2*turboKeyWindow + 100*time.Millisecond) // a press right after the switch is the firmware's
	if press := pressTurboKey(t, conn, presses); press != (turboKeyPress{"turbo", "balanced", "battery"}) {
		t.Fatalf("battery: %+v", press)
	}

	// cycle: the next allowed mode, not acer_wmi's next choice
	if err := callDaemon(conn, ifSystem+".SetTurboKey", "cycle"); err != nil {
		t.Fatal(err)
	}
	if press := pressTurboKey(t, conn, presses); press != (turboKeyPress{"cycle", "balanced-performance", ""}) {
		t.Fatalf("cycle: %+v", press)
	}
	if err := callDaemon(conn, ifSystem+".SetTurboKey", "boost"); err == nil {
		t.Error("SetTurboKey accepted an unknown action")
	}
}

func TestTurboKeyWithoutTurboCycles(t *testing.T) {
	startPrivateBus(t)
	_, conn := startSimulatedDaemon(t, "ANV15-52")
	presses := watchTurboKey(t, conn)
	if err := callDaemon(conn, ifSystem+".SetTurboKey", "cycle"); err == nil {
		t.Error("SetTurboKey accepted before the first press")
	}
	if press := pressTurboKey(t, conn, presses); press != (turboKeyPress{"cycle", "balanced-performance", ""}) {
		t.Fatalf("press: %+v", press)
	}
	if err := callDaemon(conn, ifSystem+".SetTurboKey", "turbo"); err == nil {
		t.Error("SetTurboKey(turbo) accepted without Turbo in the firmware")
	}
}

// A profile change without a WMI event is someone else's write, not a press.
func TestProfileWriteIsNotTurboKey(t *testing.T) {
	startPrivateBus(t)
	daemon, conn := startSimulatedDaemon(t, "PH16-71")
	presses := watchTurboKey(t, conn)
	if err := daemon.hw.Profiles.Set("performance"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the external write", func() bool { return currentMode(conn) == "performance" })
	select {
	case press := <-presses:
		t.Fatalf("external write announced as a press: %+v", press)
	case <-time.After(300 * time.Millisecond):
	}
	if hasTurboKeyCapability(conn) {
		t.Error("turbo_key after an external write")
	}
}
