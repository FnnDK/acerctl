package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acerctl/daemon/internal/hw"
	"acerctl/daemon/internal/scenarios"
	"acerctl/daemon/internal/state"
	"acerctl/daemon/internal/update"
)

// updDaemon is a daemon off the bus with version 0.1.10 installed by inst.
func updDaemon(t *testing.T, inst update.Install, running bool) (*Daemon, string) {
	t.Helper()
	dir := t.TempDir()
	oldDetect, oldRunning := detectInstall, unitRunning
	t.Cleanup(func() { detectInstall, unitRunning = oldDetect, oldRunning })
	detectInstall = func() update.Install { return inst }
	unitRunning = func() bool { return running }
	d := New(Config{Version: "0.1.10", UpdateDir: filepath.Join(dir, "update")}, &hw.Hardware{},
		state.Load(filepath.Join(dir, "state.json")), scenarios.Load(filepath.Join(dir, "scenarios.json")))
	d.ctx = context.Background()
	os.MkdirAll(d.cfg.UpdateDir, 0o755)
	return d, d.cfg.UpdateDir
}

func record(t *testing.T, dir, manager, bootID string, status string) {
	t.Helper()
	os.WriteFile(filepath.Join(dir, "pending.json"), []byte(fmt.Sprintf(`{"version":"0.1.11","manager":%q,"boot_id":%q}`, manager, bootID)), 0o644)
	if status != "" {
		os.WriteFile(filepath.Join(dir, "status"), []byte(status+"\n"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "log"), []byte("Error: transaction failed\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "acerctl-0.1.11-1.fc44.x86_64.rpm"), nil, 0o644)
}

func files(dir string) []string {
	var out []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestUpdateCheck(t *testing.T) {
	signed := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assets := `[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]`
		if !signed {
			assets = `[{"name":"SHA256SUMS"}]`
		}
		fmt.Fprintf(w, `{"tag_name":"v0.1.11","html_url":"https://github.com/FnnDK/acerctl/releases/tag/v0.1.11","assets":%s}`, assets)
	}))
	defer srv.Close()

	signed = false
	d, _ := updDaemon(t, update.Install{Manager: update.DNF, Packages: []string{"acerctl"}}, false)
	d.initUpdate()
	d.upd.client.API = srv.URL
	if err := d.checkUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v := d.updateValues(); v["Latest"] != "" || v["Available"] != false || v["LastCheck"] == int64(0) {
		t.Fatalf("unsigned release offered: %v", v)
	}

	signed = true
	if err := d.checkUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	v := d.updateValues()
	if v["Latest"] != "0.1.11" || v["Available"] != true || v["State"] != updIdle || v["Manager"] != update.DNF || v["AutoCheck"] != false {
		t.Fatalf("signed release: %v", v)
	}
	d.st.Update(func(s *state.Data) { s.UpdateAutoCheck = true })
	if v := d.updateValues(); v["AutoCheck"] != true {
		t.Fatalf("daily check turned on: %v", v)
	}
	var latest string
	d.st.View(func(s state.Data) { latest = s.UpdateLatest })
	if latest != "0.1.11" {
		t.Fatalf("not remembered: %q", latest)
	}
	// a restarted daemon still knows, without asking GitHub
	d2, _ := updDaemon(t, update.Install{}, false)
	d2.st = d.st
	d2.initUpdate()
	if v := d2.updateValues(); v["Available"] != true || v["Manager"] != "" {
		t.Fatalf("after a restart: %v", v)
	}
}

func TestUpdateResume(t *testing.T) {
	dnf := update.Install{Manager: update.DNF, Packages: []string{"acerctl"}}
	ostree := update.Install{Manager: update.RPMOSTree, Packages: []string{"acerctl"}}

	t.Run("installed with dnf", func(t *testing.T) {
		d, dir := updDaemon(t, dnf, false)
		record(t, dir, update.DNF, update.BootID(), "0")
		d.initUpdate()
		if d.upd.state != updDone || d.upd.detail != "0.1.11" || d.upd.busy {
			t.Fatalf("state %q %q", d.upd.state, d.upd.detail)
		}
		if got := files(dir); len(got) != 1 || got[0] != "log" {
			t.Fatalf("left behind: %v", got)
		}
	})
	t.Run("staged by rpm-ostree", func(t *testing.T) {
		d, dir := updDaemon(t, ostree, false)
		record(t, dir, update.RPMOSTree, update.BootID(), "0")
		d.initUpdate()
		d.upd.release = update.Release{Version: "0.1.11"}
		if v := d.updateValues(); v["State"] != updReboot || v["Available"] != false {
			t.Fatalf("staged: %v", v)
		}
		if got := files(dir); strings.Join(got, " ") != "log pending.json status" {
			t.Fatalf("the record must stay until the reboot: %v", got)
		}
		// a newer release than the staged one is offered again
		d.upd.release = update.Release{Version: "0.1.12"}
		if v := d.updateValues(); v["Available"] != true {
			t.Fatalf("newer than staged: %v", v)
		}
	})
	t.Run("booted into the rpm-ostree update", func(t *testing.T) {
		d, dir := updDaemon(t, ostree, false)
		record(t, dir, update.RPMOSTree, "an-earlier-boot", "0")
		d.initUpdate()
		if d.upd.state != updIdle {
			t.Fatalf("state %q", d.upd.state)
		}
		if got := files(dir); len(got) != 1 {
			t.Fatalf("left behind: %v", got)
		}
	})
	t.Run("failed", func(t *testing.T) {
		d, dir := updDaemon(t, dnf, false)
		record(t, dir, update.DNF, update.BootID(), "1")
		d.initUpdate()
		if d.upd.state != updFailed || !strings.Contains(d.upd.detail, "status 1") || !strings.Contains(d.upd.detail, "transaction failed") {
			t.Fatalf("state %q %q", d.upd.state, d.upd.detail)
		}
	})
	t.Run("interrupted", func(t *testing.T) {
		d, dir := updDaemon(t, dnf, false)
		record(t, dir, update.DNF, update.BootID(), "")
		d.initUpdate()
		if d.upd.state != updFailed || !strings.Contains(d.upd.detail, "interrupted") {
			t.Fatalf("state %q %q", d.upd.state, d.upd.detail)
		}
	})
}
