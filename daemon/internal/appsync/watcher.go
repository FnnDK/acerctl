package appsync

import (
	"bufio"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	// Wine/Proton set the Windows exe name (comm, argv) after the exec
	// event, so a wine process that did not match is looked at again.
	wineRecheck = 2 * time.Second
	// Exit events can be lost on overrun; tracked pids are checked this often.
	liveEvery = 30 * time.Second
)

// Match is a scenario and the entry of its app list that a process matched.
type Match struct{ Scenario, App string }

// Watcher reports which scenario the apps of the active session user call for.
type Watcher struct {
	// ForApp returns the scenario listing one of the process names and the
	// entry of its app list that matched, or "", "".
	ForApp func(names []string) (scenario, app string)
	// OnChange receives the scenario of the most recently started matching
	// app still running and that app's entry, or "", "" once the last one
	// exits. It runs on its own goroutine; when it is slow only the latest
	// value is delivered.
	OnChange func(scenario, app string)

	procRoot string // "/proc"; tests point it elsewhere
	seatFile string // logind's seat0 state, holds ACTIVE_UID

	mu        sync.Mutex // guards tracked and lastMatch (reader and timers goroutines)
	tracked   tracker
	lastMatch Match
	pending   chan Match
	recheck   chan int
	rescan    chan struct{}
}

// New builds a watcher over the real /proc.
func New(forApp func([]string) (string, string), onChange func(string, string)) *Watcher {
	return &Watcher{ForApp: forApp, OnChange: onChange, procRoot: "/proc", seatFile: "/run/systemd/seats/seat0"}
}

// Start opens the proc connector (the only step that can fail), scans the
// running processes, delivers the first OnChange and keeps watching until
// ctx is done.
func (w *Watcher) Start(ctx context.Context) error {
	connection, err := openProcConn()
	if err != nil {
		return err
	}
	w.pending = make(chan Match, 1)
	w.recheck = make(chan int, 16)
	w.rescan = make(chan struct{}, 1)
	w.lastMatch = Match{Scenario: "\x00"} // the first notifyIfChanged() always delivers, even ""
	go w.deliver(ctx)

	go w.read(ctx, connection)
	go w.timers(ctx)
	return nil
}

// read handles the events on the reader goroutine itself: a hand-off to
// another goroutine per datagram costs more than the matching.
func (w *Watcher) read(ctx context.Context, connection *procConn) {
	defer connection.close()
	w.mu.Lock()
	w.scan()
	w.notifyIfChanged()
	w.mu.Unlock()
	buffer := make([]byte, 8192)
	for ctx.Err() == nil {
		events, err := connection.read(buffer)
		switch {
		case err == errOverrun:
			slog.Warn("app sync: events lost; rescanning /proc")
			w.mu.Lock()
			w.scan()
			w.mu.Unlock()
		case err != nil:
			slog.Warn("app sync: proc connector read", "err", err)
			time.Sleep(time.Second)
		case len(events) > 0:
			w.mu.Lock()
			for _, procEvent := range events {
				if procEvent.isExec {
					w.exec(procEvent.pid, false)
				} else {
					w.exit(procEvent.pid)
				}
			}
			w.mu.Unlock()
		}
	}
}

// timers runs the Wine rechecks, rescans and the liveness check.
func (w *Watcher) timers(ctx context.Context) {
	liveTicker := time.NewTicker(liveEvery)
	defer liveTicker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case pid := <-w.recheck:
			w.mu.Lock()
			w.exec(pid, true)
			w.mu.Unlock()
		case <-w.rescan:
			w.mu.Lock()
			w.tracked = tracker{}
			w.scan()
			w.notifyIfChanged()
			w.mu.Unlock()
		case <-liveTicker.C:
			w.mu.Lock()
			for _, pid := range w.tracked.pids() {
				if _, err := os.Stat(filepath.Join(w.procRoot, strconv.Itoa(pid))); err != nil {
					w.exit(pid)
				}
			}
			w.mu.Unlock()
		}
	}
}

// Rescan re-matches every running process, after the scenarios changed.
func (w *Watcher) Rescan() {
	select {
	case w.rescan <- struct{}{}:
	default:
	}
}

// scan rebuilds the tracked set from /proc (start-up and lost events).
func (w *Watcher) scan() {
	alivePIDs := map[int]bool{}
	entries, _ := os.ReadDir(w.procRoot)
	for _, dirEntry := range entries {
		pid, err := strconv.Atoi(dirEntry.Name())
		if err != nil {
			continue
		}
		alivePIDs[pid] = true
		if !w.tracked.has(pid) {
			w.exec(pid, true)
		}
	}
	for _, pid := range w.tracked.pids() {
		if !alivePIDs[pid] {
			w.exit(pid)
		}
	}
}

// exec looks at a process that just started (or is looked at again).
func (w *Watcher) exec(pid int, isRetry bool) {
	names, isWineProcess := w.readNames(pid)
	if len(names) == 0 {
		return
	}
	scenario, app := w.ForApp(names)
	if scenario == "" {
		if w.tracked.remove(pid) { // re-exec'd into something else
			w.notifyIfChanged()
		}
		if isWineProcess && !isRetry {
			time.AfterFunc(wineRecheck, func() {
				select {
				case w.recheck <- pid:
				default:
				}
			})
		}
		return
	}
	if !w.isUserProcess(pid) {
		return
	}
	if w.tracked.add(pid, Match{scenario, app}) {
		slog.Info("app sync: app started", "pid", pid, "names", names, "scenario", scenario)
	}
	w.notifyIfChanged()
}

func (w *Watcher) exit(pid int) {
	if w.tracked.remove(pid) {
		slog.Info("app sync: app exited", "pid", pid)
		w.notifyIfChanged()
	}
}

func (w *Watcher) notifyIfChanged() {
	top := w.tracked.top()
	if top == w.lastMatch {
		return
	}
	w.lastMatch = top
	select { // keep only the latest value
	case <-w.pending:
	default:
	}
	w.pending <- top
}

func (w *Watcher) deliver(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case match := <-w.pending:
			w.OnChange(match.Scenario, match.App)
		}
	}
}

// readNames returns comm and, when comm is not enough (truncated to 15 chars or
// a Wine loader), the argv[0] basename plus argv[1] after a Wine loader;
// isWineProcess tells whether the process looks like Wine/Proton.
func (w *Watcher) readNames(pid int) (names []string, isWineProcess bool) {
	dir := w.procRoot + "/" + strconv.Itoa(pid)
	comm, ok := readSmall(dir + "/comm")
	if !ok {
		return nil, false
	}
	names = append(names, comm)
	if len(comm) < 15 && !isWine(comm) {
		return names, false // the common case: one read per exec
	}
	cmdline, _ := os.ReadFile(filepath.Join(dir, "cmdline"))
	argv := strings.Split(strings.TrimRight(string(cmdline), "\x00"), "\x00")
	if len(argv) > 0 && argv[0] != "" {
		programName := base(argv[0])
		names = append(names, programName)
		if isWine(programName) && len(argv) > 1 {
			names = append(names, base(argv[1]))
		}
	}
	for _, name := range names {
		isWineProcess = isWineProcess || isWine(name)
	}
	return names, isWineProcess
}

// isUserProcess tells whether pid belongs to the user of the active session
// on seat0; without logind data any regular user (uid >= 1000) counts.
func (w *Watcher) isUserProcess(pid int) bool {
	uid := w.procUID(pid)
	if uid < 0 {
		return false
	}
	if active := w.activeUID(); active >= 0 {
		return uid == active
	}
	return uid >= 1000
}

func (w *Watcher) procUID(pid int) int {
	statusFile, err := os.Open(filepath.Join(w.procRoot, strconv.Itoa(pid), "status"))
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

func (w *Watcher) activeUID() int {
	content, err := os.ReadFile(w.seatFile)
	if err != nil {
		return -1
	}
	for _, line := range strings.Split(string(content), "\n") {
		if value, ok := strings.CutPrefix(line, "ACTIVE_UID="); ok {
			if uid, err := strconv.Atoi(value); err == nil {
				return uid
			}
		}
	}
	return -1
}

// readSmall reads a short /proc file with plain syscalls: os.ReadFile adds an
// fstat and a netpoller registration, which dominate on every exec.
func readSmall(path string) (string, bool) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return "", false
	}
	var buffer [64]byte
	length, err := syscall.Read(fd, buffer[:])
	syscall.Close(fd)
	if err != nil || length <= 0 {
		return "", false
	}
	return strings.TrimSpace(string(buffer[:length])), true
}

func base(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

func isWine(name string) bool {
	name = strings.ToLower(name)
	return strings.Contains(name, "wine") || strings.Contains(name, "preloader") || strings.Contains(name, "proton")
}

// tracker keeps the matching processes in start order; the newest one
// decides the scenario.
type tracker struct{ entries []entry }

type entry struct {
	pid   int
	match Match
}

// add records pid (moving it to the top); true when it was new.
func (t *tracker) add(pid int, match Match) bool {
	isNew := !t.remove(pid)
	t.entries = append(t.entries, entry{pid, match})
	return isNew
}

func (t *tracker) remove(pid int) bool {
	for i, tracked := range t.entries {
		if tracked.pid == pid {
			t.entries = append(t.entries[:i], t.entries[i+1:]...)
			return true
		}
	}
	return false
}

func (t *tracker) has(pid int) bool {
	for _, tracked := range t.entries {
		if tracked.pid == pid {
			return true
		}
	}
	return false
}

func (t *tracker) top() Match {
	if len(t.entries) == 0 {
		return Match{}
	}
	return t.entries[len(t.entries)-1].match
}

func (t *tracker) pids() []int {
	pids := make([]int, len(t.entries))
	for i, tracked := range t.entries {
		pids[i] = tracked.pid
	}
	return pids
}
