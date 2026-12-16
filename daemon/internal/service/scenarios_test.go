package service

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/godbus/dbus/v5"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/scenarios"
	"acerctl/daemon/internal/state"
)

// startScenarioDaemon is startDaemon keeping the daemon, to drive App Sync.
func startScenarioDaemon(t *testing.T) (*Daemon, *dbus.Conn) {
	t.Helper()
	startPrivateBus(t)
	hardware, err := hw.Simulate("ANV15-52")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	daemon := New(Config{Session: true, NoPolkit: true, Version: "test"}, hardware,
		state.Load(filepath.Join(dir, "state.json")), scenarios.Load(filepath.Join(dir, "scenarios.json")))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { daemon.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	waitFor(t, "acerd exported", func() bool { return currentMode(conn) != "" })
	return daemon, conn
}

func call(t *testing.T, conn *dbus.Conn, method string, args ...interface{}) {
	t.Helper()
	if err := conn.Object(busName, objectPath).Call(ifScenarios+"."+method, 0, args...).Err; err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func propString(conn *dbus.Conn, iface, name string) string {
	variant, err := conn.Object(busName, objectPath).GetProperty(iface + "." + name)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	if text, ok := variant.Value().(string); ok {
		return text
	}
	return variant.String()
}

// What the machine runs: mode, fan modes and speeds (not the RPM reading),
// keyboard timeout, Active and ActiveApp.
func readSetting(conn *dbus.Conn) [5]string {
	fans := ""
	if variant, err := conn.Object(busName, objectPath).GetProperty(ifFans + ".State"); err == nil {
		states, _ := variant.Value().(map[string]map[string]dbus.Variant)
		for _, id := range []string{"cpu", "gpu"} {
			fans += fmt.Sprintf("%s=%v/%v ", id, states[id]["mode"].Value(), states[id]["speed"].Value())
		}
	}
	return [5]string{currentMode(conn), fans, propString(conn, ifLighting, "Keyboard"),
		propString(conn, ifScenarios, "Active"), propString(conn, ifScenarios, "ActiveApp")}
}

func save(t *testing.T, conn *dbus.Conn, name, mode string, keyboardTimeout uint32) {
	t.Helper()
	call(t, conn, "Save", map[string]dbus.Variant{
		"name": dbus.MakeVariant(name), "mode_ac": dbus.MakeVariant(mode), "kbd_timeout_s": dbus.MakeVariant(keyboardTimeout),
		"fans": dbus.MakeVariant(map[string]map[string]dbus.Variant{"cpu": {"mode": dbus.MakeVariant("max")}}),
	})
}

func TestDeactivateGoesBack(t *testing.T) {
	daemon, conn := startScenarioDaemon(t)
	save(t, conn, "Quiet", "quiet", 30)
	save(t, conn, "Perf", "balanced-performance", 0)
	before := readSetting(conn)
	if before[3] != "" || before[0] == "quiet" || before[0] == "balanced-performance" {
		t.Fatalf("unexpected start: %q", before)
	}

	// By hand, from one scenario to another: Deactivate goes back to before the first.
	call(t, conn, "Apply", "Quiet")
	call(t, conn, "Apply", "Perf")
	if current := readSetting(conn); current[0] != "balanced-performance" || current[3] != "Perf" || current[4] != "" {
		t.Fatalf("after Apply: %q", current)
	}
	call(t, conn, "Deactivate")
	if current := readSetting(conn); current != before {
		t.Fatalf("after Deactivate:\n got %q\nwant %q", current, before)
	}
	call(t, conn, "Deactivate") // nothing active: no-op
	if current := readSetting(conn); current != before {
		t.Fatalf("second Deactivate changed %q", current)
	}

	// A manual change drops what Deactivate would go back to.
	call(t, conn, "Apply", "Quiet")
	if err := conn.Object(busName, objectPath).Call(ifMode+".Set", 0, "balanced-performance").Err; err != nil {
		t.Fatal(err)
	}
	var revert *scenarios.Scenario
	daemon.stateStore.View(func(data state.Data) { revert = data.ManualRevert })
	if active := propString(conn, ifScenarios, "Active"); active != "" || revert != nil {
		t.Fatalf("after a manual change: Active %q, revert %+v", active, revert)
	}
	if err := conn.Object(busName, objectPath).Call(ifMode+".Set", 0, before[0]).Err; err != nil {
		t.Fatal(err)
	}

	// App Sync names the app; Deactivate goes back to before it, and the app
	// still running does not bring the scenario back until it exits.
	daemon.syncMu.Lock()
	daemon.syncStop = func() {} // as if the watcher ran
	daemon.syncMu.Unlock()
	before = readSetting(conn)
	daemon.onAppSync("Perf", "eldenring.exe")
	if current := readSetting(conn); current[3] != "Perf" || current[4] != "eldenring.exe" {
		t.Fatalf("after App Sync: %q", current)
	}
	daemon.onAppSync("Perf", "cs2") // another app of the same scenario, newer
	if active := propString(conn, ifScenarios, "ActiveApp"); active != "cs2" {
		t.Fatalf("ActiveApp = %q", active)
	}
	call(t, conn, "Deactivate")
	if current := readSetting(conn); current != before {
		t.Fatalf("after Deactivate of App Sync's scenario:\n got %q\nwant %q", current, before)
	}
	daemon.onAppSync("Perf", "eldenring.exe") // cs2 exits, eldenring.exe still runs
	if active := propString(conn, ifScenarios, "Active"); active != "" {
		t.Fatalf("the scenario came back: Active %q", active)
	}
	daemon.onAppSync("", "") // the last app exits
	daemon.onAppSync("Perf", "eldenring.exe")
	if current := readSetting(conn); current[3] != "Perf" || current[4] != "eldenring.exe" {
		t.Fatalf("App Sync after the apps exited: %q", current)
	}
	// Applied by hand over App Sync's scenario, Deactivate goes back to
	// before App Sync's.
	call(t, conn, "Apply", "Quiet")
	if active := propString(conn, ifScenarios, "ActiveApp"); active != "" {
		t.Fatalf("ActiveApp after Apply = %q", active)
	}
	call(t, conn, "Deactivate")
	if current := readSetting(conn); current != before {
		t.Fatalf("after Deactivate over App Sync:\n got %q\nwant %q", current, before)
	}
}
