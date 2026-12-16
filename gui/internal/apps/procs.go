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
		entry := &entries[i]
		for _, matchName := range entry.Match {
			if _, dup := byName[matchName]; !dup {
				byName[matchName] = entry
			}
		}
	}
	for i := range entries { // window classes only help naming, never matching
		if windowClass := strings.ToLower(entries[i].WMClass); windowClass != "" && byName[windowClass] == nil {
			byName[windowClass] = &entries[i]
		}
	}
	ownPID := os.Getpid()
	processesByKey := map[string]*Process{}
	procDirs, _ := os.ReadDir(procRoot)
	for _, procDir := range procDirs {
		pid, err := strconv.Atoi(procDir.Name())
		if err != nil || pid == ownPID {
			continue
		}
		dir := filepath.Join(procRoot, procDir.Name())
		if procUID(dir) != uid {
			continue
		}
		name, isWineProcess := procName(dir)
		key := strings.ToLower(name)
		if key == "" || key[0] == '(' || isWineLoader(key) || wineSystem[key] { // (sd-pam) and the like
			continue
		}
		if process := processesByKey[key]; process != nil {
			process.Count++
			continue
		}
		process := &Process{Match: key, Name: name, Kind: "other", Count: 1}
		if entry := byName[key]; entry != nil {
			process.Kind, process.Name, process.Icon, process.IconPath = "app", entry.Name, entry.Icon, entry.IconPath
		} else if entry := byName[strings.TrimSuffix(key, ".exe")]; entry != nil && isWineProcess {
			process.Kind, process.Name, process.Icon, process.IconPath = "app", entry.Name, entry.Icon, entry.IconPath
		} else if isWineProcess || strings.HasSuffix(key, ".exe") {
			process.Kind = "windows"
		}
		processesByKey[key] = process
	}
	processes := make([]Process, 0, len(processesByKey))
	for _, process := range processesByKey {
		processes = append(processes, *process)
	}
	rank := map[string]int{"app": 0, "windows": 1, "other": 2}
	sort.Slice(processes, func(i, j int) bool {
		if leftRank, rightRank := rank[processes[i].Kind], rank[processes[j].Kind]; leftRank != rightRank {
			return leftRank < rightRank
		}
		return strings.ToLower(processes[i].Name) < strings.ToLower(processes[j].Name)
	})
	return processes
}

// procName returns the name App Sync would match for the process (the
// longest of comm and the argv[0] basename that it reads, or the exe after a
// Wine loader) and whether it looks like Wine/Proton. Kernel threads (no
// cmdline) give "".
func procName(dir string) (name string, isWineProcess bool) {
	commData, err := os.ReadFile(filepath.Join(dir, "comm"))
	if err != nil {
		return "", false
	}
	comm := strings.TrimSpace(string(commData))
	cmdlineData, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
	argv := strings.Split(strings.TrimRight(string(cmdlineData), "\x00"), "\x00")
	if len(argv) == 0 || argv[0] == "" {
		return "", false
	}
	name = comm
	isWineProcess = isWine(comm) || strings.Contains(argv[0], `\`)
	if len(comm) >= 15 || isWine(comm) { // App Sync reads argv only then
		programName := base(argv[0])
		switch {
		case isWine(programName) && len(argv) > 1:
			name, isWineProcess = base(argv[1]), true
		case strings.HasPrefix(strings.ToLower(programName), strings.ToLower(comm)):
			name = programName
		}
	}
	return name, isWineProcess || strings.HasSuffix(strings.ToLower(name), ".exe")
}

func isWine(name string) bool {
	name = strings.ToLower(name)
	return strings.Contains(name, "wine") || strings.Contains(name, "preloader") || strings.Contains(name, "proton")
}

// isWineLoader tells Wine's own programs (wine64-preloader, wineserver…).
func isWineLoader(name string) bool {
	switch name {
	case "wine", "wine64", "wineserver", "proton", "pressure-vessel-wrap", "reaper", "steam-runtime-launcher-service":
		return true
	}
	return strings.HasSuffix(name, "-preloader")
}

func procUID(dir string) int {
	statusFile, err := os.Open(filepath.Join(dir, "status"))
	if err != nil {
		return -1
	}
	defer statusFile.Close()
	scanner := bufio.NewScanner(statusFile)
	for scanner.Scan() {
		if rest, ok := strings.CutPrefix(scanner.Text(), "Uid:"); ok {
			if fields := strings.Fields(rest); len(fields) > 0 {
				if uid, err := strconv.Atoi(fields[0]); err == nil {
					return uid
				}
			}
		}
	}
	return -1
}
