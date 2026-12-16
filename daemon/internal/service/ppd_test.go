package service

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/ppd"
	"acerctl/daemon/internal/rules"
	"acerctl/daemon/internal/scenarios"
	"acerctl/daemon/internal/state"
)

// startPrivateBus starts a session dbus-daemon for the test and points
// DBUS_SESSION_BUS_ADDRESS at it. Without dbus-daemon the test is skipped,
// except in CI, where it must run.
func startPrivateBus(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("dbus-daemon is required in CI")
		}
		t.Skip("dbus-daemon not installed")
	}
	cmd := exec.Command("dbus-daemon", "--session", "--nofork", "--print-address=1")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(addr))
}

// fakePPD owns net.hadess.PowerProfiles with a writable ActiveProfile and
// records every value written to it.
type fakePPD struct {
	conn *dbus.Conn
	mu   sync.Mutex
	sets []string
}

func startFakePPD(t *testing.T, active string) *fakePPD {
	return startSlowFakePPD(t, active, 0)
}

// startSlowFakePPD is a PPD whose profile switches take delay each, like
// tuned-ppd waiting for a tuned switch.
func startSlowFakePPD(t *testing.T, active string, delay time.Duration) *fakePPD {
	t.Helper()
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fake := &fakePPD{conn: conn}
	_, err = prop.Export(conn, "/net/hadess/PowerProfiles", prop.Map{
		"net.hadess.PowerProfiles": {
			"ActiveProfile": {Value: active, Writable: true, Emit: prop.EmitTrue,
				Callback: func(change *prop.Change) *dbus.Error {
					time.Sleep(delay)
					fake.mu.Lock()
					fake.sets = append(fake.sets, change.Value.(string))
					fake.mu.Unlock()
					return nil
				}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if reply, err := conn.RequestName(ppd.BusName, dbus.NameFlagDoNotQueue); err != nil ||
		reply != dbus.RequestNameReplyPrimaryOwner {
		t.Fatalf("own %s: %v %v", ppd.BusName, reply, err)
	}
	return fake
}

func (f *fakePPD) written() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sets...)
}

// startDaemon runs a simulated ANV15-52 on the private bus until the test ends.
func startDaemon(t *testing.T) *dbus.Conn {
	t.Helper()
	_, conn := startSimulatedDaemon(t, "ANV15-52")
	return conn
}

// startSimulatedDaemon runs acerd on a simulated model (one with thermal
// profiles) on the session bus and waits for its export.
func startSimulatedDaemon(t *testing.T, model string) (*Daemon, *dbus.Conn) {
	t.Helper()
	hardware, err := hw.Simulate(model)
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
	// The name is taken early; a readable Mode.Current means the export is done.
	waitFor(t, "acerd exported", func() bool { return currentMode(conn) != "" })
	return daemon, conn
}

func waitFor(t *testing.T, what string, isDone func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if isDone() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

func modeProp(conn *dbus.Conn, name string) string {
	variant, err := conn.Object(busName, objectPath).GetProperty(ifMode + "." + name)
	if err != nil {
		return ""
	}
	text, _ := variant.Value().(string)
	return text
}

func currentMode(conn *dbus.Conn) string { return modeProp(conn, "Current") }

// desktopPicks writes ActiveProfile the way the GNOME power menu does.
func desktopPicks(t *testing.T, conn *dbus.Conn, profile string) {
	t.Helper()
	err := conn.Object(ppd.BusName, "/net/hadess/PowerProfiles").Call("org.freedesktop.DBus.Properties.Set", 0,
		"net.hadess.PowerProfiles", "ActiveProfile", dbus.MakeVariant(profile)).Err
	if err != nil {
		t.Fatal(err)
	}
}

func contains(items []string, target string) bool {
	for _, item := range items {
		if item == target {
			return true
		}
	}
	return false
}

// TestPPDAppearsAfterStart is the boot race on RPM installs: tuned-ppd takes
// its name after the daemon looked for it. The daemon must still pick it up,
// move it to the current mode and follow desktop changes.
func TestPPDAppearsAfterStart(t *testing.T) {
	startPrivateBus(t)
	conn := startDaemon(t)
	time.Sleep(500 * time.Millisecond) // the daemon has looked for the PPD and found none
	if ppdName := modeProp(conn, "PPD"); ppdName != "" {
		t.Fatalf("Mode.PPD = %q with no PPD on the bus", ppdName)
	}
	fake := startFakePPD(t, "power-saver")
	waitFor(t, "the daemon moving the new PPD to balanced", func() bool { return contains(fake.written(), "balanced") })
	waitFor(t, "Mode.PPD naming the new PPD", func() bool { return modeProp(conn, "PPD") != "" })
	// The sync with the new PPD is still waiting for tuned when the desktop
	// changes the profile; the desktop choice must be the one that stays.
	desktopPicks(t, conn, "performance")
	waitFor(t, "the mode following the desktop", func() bool { return currentMode(conn) == "balanced-performance" })
	time.Sleep(settleTimeout + time.Second)
	if mode := currentMode(conn); mode != "balanced-performance" {
		t.Fatalf("mode went back to %s after the desktop chose performance", mode)
	}
	fake.conn.Close() // the PPD leaves the bus
	waitFor(t, "Mode.PPD cleared", func() bool { return modeProp(conn, "PPD") == "" })
}

// TestPPDPresentAtStart is the ordered start: the PPD is already on the bus.
func TestPPDPresentAtStart(t *testing.T) {
	startPrivateBus(t)
	startFakePPD(t, "balanced")
	conn := startDaemon(t)
	if ppdName := modeProp(conn, "PPD"); ppdName == "" {
		t.Fatal("Mode.PPD empty with a PPD on the bus")
	}
	desktopPicks(t, conn, "performance")
	waitFor(t, "the mode following the desktop", func() bool { return currentMode(conn) == "balanced-performance" })
}

// TestPPDBurstSettles is the loop seen on the ANV15-52 on 2026-11-22: GNOME
// menu clicks queued behind slow tuned switches, then the daemon replayed the
// queue, each replayed profile came back as a new signal, and the daemon and
// the PPD kept switching each other for good. After a burst of desktop
// changes on a slow PPD the writes must stop, on the last profile picked.
func TestPPDBurstSettles(t *testing.T) {
	startPrivateBus(t)
	fake := startSlowFakePPD(t, "balanced", 500*time.Millisecond)
	conn := startDaemon(t)
	for _, profile := range []string{"performance", "power-saver", "performance", "balanced", "power-saver"} {
		desktopPicks(t, conn, profile)
	}
	// One daemon round is the 1 s wait, a PPD switch and the settle wait.
	quiet := time.Second + 500*time.Millisecond + settleTimeout + time.Second
	writeCount, since := len(fake.written()), time.Now()
	waitFor(t, "the PPD writes to stop", func() bool {
		if count := len(fake.written()); count != writeCount {
			writeCount, since = count, time.Now()
		}
		return time.Since(since) > quiet
	})
	ppdNow, err := ppd.Connect(conn).Active()
	if err != nil {
		t.Fatal(err)
	}
	if ppdNow != "power-saver" {
		t.Errorf("PPD settled on %s, the desktop picked power-saver last (writes: %v)", ppdNow, fake.written())
	}
	if mode := currentMode(conn); rules.NearestPPD(mode) != "power-saver" {
		t.Errorf("mode settled on %s after the desktop picked power-saver", mode)
	}
}

// TestUnitOrderedAfterPPD keeps the boot ordering: both PPD implementations
// are Type=dbus, so After= means their name is on the bus when acerd starts.
func TestUnitOrderedAfterPPD(t *testing.T) {
	unit, err := os.ReadFile("../../../packaging/acerd.service")
	if err != nil {
		t.Fatal(err)
	}
	var after []string
	for _, line := range strings.Split(string(unit), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), "After="); ok {
			after = append(after, strings.Fields(value)...)
		}
	}
	for _, unitName := range []string{"tuned-ppd.service", "power-profiles-daemon.service"} {
		if !contains(after, unitName) {
			t.Errorf("acerd.service is not ordered after %s (After=%v)", unitName, after)
		}
	}
}
