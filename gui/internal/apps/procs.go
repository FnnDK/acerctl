package apps

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Process is a program the user runs now, as App Sync names it.
type Process struct {
	Match string `json:"match"` // the name for the scenario (lower case)
	Name  string `json:"name"`  // the process name as running, or the app's name
	Kind  string `json:"kind"`  // "app" (a menu entry), "windows" (Wine/Proton exe) or "other"
	Icon  string `json:"icon,omitempty"`
	Count int    `json:"count"`

	IconPath string `json:"-"`
}

// Windows programs every Wine prefix runs, never a game.
var wineSystem = map[string]bool{
	"services.exe": true, "winedevice.exe": true, "plugplay.exe": true, "explorer.exe": true,
	"rpcss.exe": true, "svchost.exe": true, "tabtip.exe": true, "conhost.exe": true,
	"start.exe": true, "rundll32.exe": true, "wineboot.exe": true, "winemenubuilder.exe": true,
	"steam.exe": true, "steamwebhelper.exe": true, "mscorsvw.exe": true, "cmd.exe": true,
}

// Processes lists the processes of uid under procRoot, one per name, with
// the menu entry each belongs to when one matches: apps first, then
// Windows exes, then the rest, each by name.
func Processes(procRoot string, uid int, entries []Entry) []Process {
	byName := map[string]*Entry{}
	for i := range entries {
		e := &entries[i]
		for _, m := range e.Match {
			if _, dup := byName[m]; !dup {
				byName[m] = e
			}
		}
	}
	for i := range entries { // window classes only help naming, never matching
		if c := strings.ToLower(entries[i].WMClass); c != "" && byName[c] == nil {
			byName[c] = &entries[i]
		}
	}
	self := os.Getpid()
	found := map[string]*Process{}
	dirs, _ := os.ReadDir(procRoot)
	for _, d := range dirs {
		pid, err := strconv.Atoi(d.Name())
		if err != nil || pid == self {
			continue
		}
		dir := filepath.Join(procRoot, d.Name())
		if procUID(dir) != uid {
			continue
		}
		name, wine := procName(dir)
		key := strings.ToLower(name)
		if key == "" || key[0] == '(' || isWineLoader(key) || wineSystem[key] { // (sd-pam) and the like
			continue
		}
		if p := found[key]; p != nil {
			p.Count++
			continue
		}
		p := &Process{Match: key, Name: name, Kind: "other", Count: 1}
		if e := byName[key]; e != nil {
			p.Kind, p.Name, p.Icon, p.IconPath = "app", e.Name, e.Icon, e.IconPath
		} else if e := byName[strings.TrimSuffix(key, ".exe")]; e != nil && wine {
			p.Kind, p.Name, p.Icon, p.IconPath = "app", e.Name, e.Icon, e.IconPath
		} else if wine || strings.HasSuffix(key, ".exe") {
			p.Kind = "windows"
		}
		found[key] = p
	}
	out := make([]Process, 0, len(found))
	for _, p := range found {
		out = append(out, *p)
	}
	rank := map[string]int{"app": 0, "windows": 1, "other": 2}
	sort.Slice(out, func(i, j int) bool {
		if a, b := rank[out[i].Kind], rank[out[j].Kind]; a != b {
			return a < b
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// procName returns the name App Sync would match for the process (the
// longest of comm and the argv[0] basename that it reads, or the exe after a
// Wine loader) and whether it looks like Wine/Proton. Kernel threads (no
// cmdline) give "".
func procName(dir string) (name string, wine bool) {
	c, err := os.ReadFile(filepath.Join(dir, "comm"))
	if err != nil {
		return "", false
	}
	comm := strings.TrimSpace(string(c))
	cmd, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
	argv := strings.Split(strings.TrimRight(string(cmd), "\x00"), "\x00")
	if len(argv) == 0 || argv[0] == "" {
		return "", false
	}
	name = comm
	wine = isWine(comm) || strings.Contains(argv[0], `\`)
	if len(comm) >= 15 || isWine(comm) { // App Sync reads argv only then
		a0 := base(argv[0])
		switch {
		case isWine(a0) && len(argv) > 1:
			name, wine = base(argv[1]), true
		case strings.HasPrefix(strings.ToLower(a0), strings.ToLower(comm)):
			name = a0
		}
	}
	return name, wine || strings.HasSuffix(strings.ToLower(name), ".exe")
}

func isWine(n string) bool {
	n = strings.ToLower(n)
	return strings.Contains(n, "wine") || strings.Contains(n, "preloader") || strings.Contains(n, "proton")
}

// isWineLoader tells Wine's own programs (wine64-preloader, wineserver…).
func isWineLoader(n string) bool {
	switch n {
	case "wine", "wine64", "wineserver", "proton", "pressure-vessel-wrap", "reaper", "steam-runtime-launcher-service":
		return true
	}
	return strings.HasSuffix(n, "-preloader")
}

func procUID(dir string) int {
	f, err := os.Open(filepath.Join(dir, "status"))
	if err != nil {
		return -1
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "Uid:"); ok {
			if fs := strings.Fields(rest); len(fs) > 0 {
				if n, err := strconv.Atoi(fs[0]); err == nil {
					return n
				}
			}
		}
	}
	return -1
}
