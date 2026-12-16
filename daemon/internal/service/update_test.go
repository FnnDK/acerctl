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

// newUpdateDaemon is a daemon off the bus with version 0.1.10 installed by install.
func newUpdateDaemon(t *testing.T, install update.Install, isRunning bool) (*Daemon, string) {
	t.Helper()
	dir := t.TempDir()
	oldDetect, oldRunning := detectInstall, isUnitRunning
	t.Cleanup(func() { detectInstall, isUnitRunning = oldDetect, oldRunning })
	detectInstall = func() update.Install { return install }
	isUnitRunning = func() bool { return isRunning }
	daemon := New(Config{Version: "0.1.10", UpdateDir: filepath.Join(dir, "update")}, &hw.Hardware{},
		state.Load(filepath.Join(dir, "state.json")), scenarios.Load(filepath.Join(dir, "scenarios.json")))
	daemon.ctx = context.Background()
	os.MkdirAll(daemon.config.UpdateDir, 0o755)
	return daemon, daemon.config.UpdateDir
}

func writeRecord(t *testing.T, dir, manager, bootID string, status string) {
	t.Helper()
	os.WriteFile(filepath.Join(dir, "pending.json"), []byte(fmt.Sprintf(`{"version":"0.1.11","manager":%q,"boot_id":%q}`, manager, bootID)), 0o644)
	if status != "" {
		os.WriteFile(filepath.Join(dir, "status"), []byte(status+"\n"), 0o644)
	}
	os.WriteFile(filepath.Join(dir, "log"), []byte("Error: transaction failed\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "acerctl-0.1.11-1.fc44.x86_64.rpm"), nil, 0o644)
}

func listFiles(dir string) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		out = append(out, entry.Name())
	}
	return out
}

func TestUpdateCheck(t *testing.T) {
	isSigned := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assets := `[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]`
		if !isSigned {
			assets = `[{"name":"SHA256SUMS"}]`
		}
		fmt.Fprintf(w, `{"tag_name":"v0.1.11","html_url":"https://github.com/FnnDK/acerctl/releases/tag/v0.1.11","assets":%s}`, assets)
	}))
	defer server.Close()

	isSigned = false
	daemon, _ := newUpdateDaemon(t, update.Install{Manager: update.DNF, Packages: []string{"acerctl"}}, false)
	daemon.initUpdate()
	daemon.updater.client.API = server.URL
	if err := daemon.checkUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if values := daemon.updateValues(); values["Latest"] != "" || values["Available"] != false || values["LastCheck"] == int64(0) {
		t.Fatalf("unsigned release offered: %v", values)
	}

	isSigned = true
	if err := daemon.checkUpdate(context.Background()); err != nil {
		t.Fatal(err)
	}
	values := daemon.updateValues()
	if values["Latest"] != "0.1.11" || values["Available"] != true || values["State"] != updateIdle || values["Manager"] != update.DNF || values["AutoCheck"] != false {
		t.Fatalf("signed release: %v", values)
	}
	daemon.stateStore.Update(func(data *state.Data) { data.UpdateAutoCheck = true })
	if values := daemon.updateValues(); values["AutoCheck"] != true {
		t.Fatalf("daily check turned on: %v", values)
	}
	var latest string
	daemon.stateStore.View(func(data state.Data) { latest = data.UpdateLatest })
	if latest != "0.1.11" {
		t.Fatalf("not remembered: %q", latest)
	}
	// a restarted daemon still knows, without asking GitHub
	restartedDaemon, _ := newUpdateDaemon(t, update.Install{}, false)
	restartedDaemon.stateStore = daemon.stateStore
	restartedDaemon.initUpdate()
	if values := restartedDaemon.updateValues(); values["Available"] != true || values["Manager"] != "" {
		t.Fatalf("after a restart: %v", values)
	}
}

func TestUpdateResume(t *testing.T) {
	dnf := update.Install{Manager: update.DNF, Packages: []string{"acerctl"}}
	ostree := update.Install{Manager: update.RPMOSTree, Packages: []string{"acerctl"}}

	t.Run("installed with dnf", func(t *testing.T) {
		daemon, dir := newUpdateDaemon(t, dnf, false)
		writeRecord(t, dir, update.DNF, update.BootID(), "0")
		daemon.initUpdate()
		if daemon.updater.state != updateDone || daemon.updater.detail != "0.1.11" || daemon.updater.isBusy {
			t.Fatalf("state %q %q", daemon.updater.state, daemon.updater.detail)
		}
		if got := listFiles(dir); len(got) != 1 || got[0] != "log" {
			t.Fatalf("left behind: %v", got)
		}
	})
	t.Run("staged by rpm-ostree", func(t *testing.T) {
		daemon, dir := newUpdateDaemon(t, ostree, false)
		writeRecord(t, dir, update.RPMOSTree, update.BootID(), "0")
		daemon.initUpdate()
		daemon.updater.release = update.Release{Version: "0.1.11"}
		if values := daemon.updateValues(); values["State"] != updateReboot || values["Available"] != false {
			t.Fatalf("staged: %v", values)
		}
		if got := listFiles(dir); strings.Join(got, " ") != "log pending.json status" {
			t.Fatalf("the record must stay until the reboot: %v", got)
		}
		// a newer release than the staged one is offered again
		daemon.updater.release = update.Release{Version: "0.1.12"}
		if values := daemon.updateValues(); values["Available"] != true {
			t.Fatalf("newer than staged: %v", values)
		}
	})
	t.Run("booted into the rpm-ostree update", func(t *testing.T) {
		daemon, dir := newUpdateDaemon(t, ostree, false)
		writeRecord(t, dir, update.RPMOSTree, "an-earlier-boot", "0")
		daemon.initUpdate()
		if daemon.updater.state != updateIdle {
			t.Fatalf("state %q", daemon.updater.state)
		}
		if got := listFiles(dir); len(got) != 1 {
			t.Fatalf("left behind: %v", got)
		}
	})
	t.Run("failed", func(t *testing.T) {
		daemon, dir := newUpdateDaemon(t, dnf, false)
		writeRecord(t, dir, update.DNF, update.BootID(), "1")
		daemon.initUpdate()
		if daemon.updater.state != updateFailed || !strings.Contains(daemon.updater.detail, "status 1") || !strings.Contains(daemon.updater.detail, "transaction failed") {
			t.Fatalf("state %q %q", daemon.updater.state, daemon.updater.detail)
		}
	})
	t.Run("interrupted", func(t *testing.T) {
		daemon, dir := newUpdateDaemon(t, dnf, false)
		writeRecord(t, dir, update.DNF, update.BootID(), "")
		daemon.initUpdate()
		if daemon.updater.state != updateFailed || !strings.Contains(daemon.updater.detail, "interrupted") {
			t.Fatalf("state %q %q", daemon.updater.state, daemon.updater.detail)
		}
	})
}

func TestUpdateOtherVersions(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tags/v0.1.9":
			fmt.Fprint(w, `{"tag_name":"v0.1.9","assets":[{"name":"SHA256SUMS"}]}`)
		case "/":
			fmt.Fprint(w, `[{"tag_name":"v0.1.11","prerelease":true,"published_at":"2026-12-02T10:00:00Z","assets":[{"name":"SHA256SUMS"},{"name":"SHA256SUMS.sig"}]},
				{"tag_name":"v0.1.10","assets":[]}]`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	daemon, _ := newUpdateDaemon(t, update.Install{Manager: update.DNF, Packages: []string{"acerctl"}}, false)
	daemon.initUpdate()
	daemon.updater.client.API = server.URL
	iface := &updateIface{daemon}

	releases, dbusErr := iface.Releases()
	if dbusErr != nil || len(releases) != 2 || releases[0]["Version"].Value() != "0.1.11" ||
		releases[0]["Prerelease"].Value() != true || releases[1]["Signed"].Value() != false {
		t.Fatalf("releases: %v, %v", releases, dbusErr)
	}
	// refused before polkit: the installed version, an unsigned one, one GitHub lacks
	for version, want := range map[string]string{"0.1.10": "already installed", "0.1.9": "no signed SHA256SUMS", "0.1.8": "404"} {
		if dbusErr := iface.ApplyVersion("", version); dbusErr == nil || !strings.Contains(fmt.Sprint(dbusErr.Body...), want) {
			t.Errorf("ApplyVersion(%s): %v, want %q", version, dbusErr, want)
		}
	}
	if values := daemon.updateValues(); values["State"] != updateIdle || values["Target"] != "" {
		t.Fatalf("a refused install changed the state: %v", values)
	}
}
