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
	privateBus(t)
	h, err := hw.Simulate("ANV15-52")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	d := New(Config{Session: true, NoPolkit: true, Version: "test"}, h,
		state.Load(filepath.Join(dir, "state.json")), scenarios.Load(filepath.Join(dir, "scenarios.json")))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { d.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	waitFor(t, "acerd exported", func() bool { return currentMode(conn) != "" })
	return d, conn
}

func call(t *testing.T, conn *dbus.Conn, method string, args ...interface{}) {
	t.Helper()
	if err := conn.Object(busName, objPath).Call(ifScenarios+"."+method, 0, args...).Err; err != nil {
		t.Fatalf("%s: %v", method, err)
	}
}

func propString(conn *dbus.Conn, iface, name string) string {
	v, err := conn.Object(busName, objPath).GetProperty(iface + "." + name)
	if err != nil {
		return "<" + err.Error() + ">"
	}
	if s, ok := v.Value().(string); ok {
		return s
	}
	return v.String()
}

// What the machine runs: mode, fan modes and speeds (not the RPM reading),
// keyboard timeout, Active and ActiveApp.
func setting(conn *dbus.Conn) [5]string {
	fans := ""
	if v, err := conn.Object(busName, objPath).GetProperty(ifFans + ".State"); err == nil {
		st, _ := v.Value().(map[string]map[string]dbus.Variant)
		for _, id := range []string{"cpu", "gpu"} {
			fans += fmt.Sprintf("%s=%v/%v ", id, st[id]["mode"].Value(), st[id]["speed"].Value())
		}
	}
	return [5]string{currentMode(conn), fans, propString(conn, ifLighting, "Keyboard"),
		propString(conn, ifScenarios, "Active"), propString(conn, ifScenarios, "ActiveApp")}
}

func save(t *testing.T, conn *dbus.Conn, name, mode string, kbd uint32) {
	t.Helper()
	call(t, conn, "Save", map[string]dbus.Variant{
		"name": dbus.MakeVariant(name), "mode_ac": dbus.MakeVariant(mode), "kbd_timeout_s": dbus.MakeVariant(kbd),
		"fans": dbus.MakeVariant(map[string]map[string]dbus.Variant{"cpu": {"mode": dbus.MakeVariant("max")}}),
	})
}

func TestDeactivateGoesBack(t *testing.T) {
	d, conn := startScenarioDaemon(t)
	save(t, conn, "Quiet", "quiet", 30)
	save(t, conn, "Perf", "balanced-performance", 0)
	before := setting(conn)
	if before[3] != "" || before[0] == "quiet" || before[0] == "balanced-performance" {
		t.Fatalf("unexpected start: %q", before)
	}

	// By hand, from one scenario to another: Deactivate goes back to before the first.
	call(t, conn, "Apply", "Quiet")
	call(t, conn, "Apply", "Perf")
	if s := setting(conn); s[0] != "balanced-performance" || s[3] != "Perf" || s[4] != "" {
		t.Fatalf("after Apply: %q", s)
	}
	call(t, conn, "Deactivate")
	if s := setting(conn); s != before {
		t.Fatalf("after Deactivate:\n got %q\nwant %q", s, before)
	}
	call(t, conn, "Deactivate") // nothing active: no-op
	if s := setting(conn); s != before {
		t.Fatalf("second Deactivate changed %q", s)
	}

	// A manual change drops what Deactivate would go back to.
	call(t, conn, "Apply", "Quiet")
	if err := conn.Object(busName, objPath).Call(ifMode+".Set", 0, "balanced-performance").Err; err != nil {
		t.Fatal(err)
	}
	var revert *scenarios.Scenario
	d.st.View(func(s state.Data) { revert = s.ManualRevert })
	if a := propString(conn, ifScenarios, "Active"); a != "" || revert != nil {
		t.Fatalf("after a manual change: Active %q, revert %+v", a, revert)
	}
	if err := conn.Object(busName, objPath).Call(ifMode+".Set", 0, before[0]).Err; err != nil {
		t.Fatal(err)
	}

	// App Sync names the app; Deactivate goes back to before it, and the app
	// still running does not bring the scenario back until it exits.
	d.syncMu.Lock()
	d.syncStop = func() {} // as if the watcher ran
	d.syncMu.Unlock()
	before = setting(conn)
	d.onAppSync("Perf", "eldenring.exe")
	if s := setting(conn); s[3] != "Perf" || s[4] != "eldenring.exe" {
		t.Fatalf("after App Sync: %q", s)
	}
	d.onAppSync("Perf", "cs2") // another app of the same scenario, newer
	if a := propString(conn, ifScenarios, "ActiveApp"); a != "cs2" {
		t.Fatalf("ActiveApp = %q", a)
	}
	call(t, conn, "Deactivate")
	if s := setting(conn); s != before {
		t.Fatalf("after Deactivate of App Sync's scenario:\n got %q\nwant %q", s, before)
	}
	d.onAppSync("Perf", "eldenring.exe") // cs2 exits, eldenring.exe still runs
	if a := propString(conn, ifScenarios, "Active"); a != "" {
		t.Fatalf("the scenario came back: Active %q", a)
	}
	d.onAppSync("", "") // the last app exits
	d.onAppSync("Perf", "eldenring.exe")
	if s := setting(conn); s[3] != "Perf" || s[4] != "eldenring.exe" {
		t.Fatalf("App Sync after the apps exited: %q", s)
	}
	// Applied by hand over App Sync's scenario, Deactivate goes back to
	// before App Sync's.
	call(t, conn, "Apply", "Quiet")
	if a := propString(conn, ifScenarios, "ActiveApp"); a != "" {
		t.Fatalf("ActiveApp after Apply = %q", a)
	}
	call(t, conn, "Deactivate")
	if s := setting(conn); s != before {
		t.Fatalf("after Deactivate over App Sync:\n got %q\nwant %q", s, before)
	}
}
