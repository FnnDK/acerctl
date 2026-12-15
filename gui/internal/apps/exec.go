package apps

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// What App Sync (daemon/internal/appsync) can see of a running app is its
// process name: comm (cut at 15 characters) and, for long names and Wine,
// the argv[0] basename plus the Windows exe after a Wine loader. Window
// classes (StartupWMClass) never reach it. So an entry maps to the name of
// the program its Exec line finally runs, after wrappers such as env,
// distrobox-enter or flatpak run, plus the program a launcher script execs
// into, since exec keeps the pid and App Sync then sees the new name.

// Reasons an entry gets no process name.
const (
	ViaLauncher    = "launcher"    // opens a URL or a game through another app (steam://, a browser app)
	ViaInterpreter = "interpreter" // runs as python3, java, …: the name says nothing about the app
)

// splitExec splits an Exec value (already unescaped as a string value) into
// arguments, following the quoting rules of the Desktop Entry spec, and
// drops the field codes (%f, %U, …) and Flatpak's @@ markers.
func splitExec(s string) []string {
	var out []string
	var cur strings.Builder
	quoted, any := false, false
	flush := func() {
		if any || cur.Len() > 0 {
			out = append(out, cur.String())
		}
		cur.Reset()
		any = false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quoted && c == '\\' && i+1 < len(s):
			i++
			cur.WriteByte(s[i])
		case c == '"':
			quoted = !quoted
			any = true
		case !quoted && (c == ' ' || c == '\t' || c == '\n'):
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	args := out[:0]
	for _, a := range out {
		if len(a) == 2 && a[0] == '%' && a[1] != '%' { // a field code alone
			continue
		}
		if a == "@@" || a == "@@u" {
			continue
		}
		args = append(args, strings.ReplaceAll(a, "%%", "%"))
	}
	return args
}

// wrappers run the next argument as the app; their leading options are
// skipped (with the value of the ones in wrapperValueOpts).
var wrappers = map[string]bool{
	"gamemoderun": true, "prime-run": true, "mangohud": true, "nice": true, "ionice": true,
	"nohup": true, "setsid": true, "pw-jack": true, "optirun": true, "primusrun": true,
	"zypak-wrapper": true, "zypak-wrapper.sh": true, "stdbuf": true, "taskset": true,
	"dbus-run-session": true, "systemd-inhibit": true, "unbuffer": true,
}

var wrapperValueOpts = map[string]bool{"-n": true, "-c": true, "-p": true, "-t": true, "--adjustment": true, "--class": true}

// launchers hand a URL or file to another app.
var launchers = map[string]bool{
	"xdg-open": true, "gio": true, "gtk-launch": true, "kde-open": true, "kde-open5": true,
	"kioclient": true, "kioclient5": true, "exo-open": true, "open": true,
}

// interpreters are names that many unrelated apps share at run time; a
// version may follow (python3.12, electron25, lua5.4).
var interpreters = map[string]bool{
	"python": true, "pypy": true, "perl": true, "ruby": true, "node": true, "nodejs": true, "java": true,
	"javaw": true, "mono": true, "dotnet": true, "electron": true, "php": true, "lua": true, "luajit": true,
	"gjs": true, "tclsh": true, "wish": true, "sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true,
	"fish": true, "busybox": true, "env": true, "flatpak": true, "snap": true, "wine": true, "wine64": true,
	"steam.exe": true, "start.exe": true, "cmd.exe": true,
}

func isInterpreter(n string) bool {
	n = strings.ToLower(n)
	return interpreters[n] || interpreters[strings.TrimRight(n, "0123456789.-")]
}

func isShell(n string) bool {
	switch n {
	case "sh", "bash", "dash", "zsh", "ksh":
		return true
	}
	return false
}

func isAssignment(a string) bool {
	i := strings.IndexByte(a, '=')
	return i > 0 && !strings.ContainsAny(a[:i], `/\-$"'`)
}

func base(p string) string {
	if i := strings.LastIndexAny(p, `/\`); i >= 0 {
		return p[i+1:]
	}
	return p
}

// resolver finds what an Exec line runs; tests replace its lookups.
type resolver struct {
	lookPath    func(string) (string, error)
	readFile    func(string) ([]byte, error)
	flatpakRoot []string // installations: <root>/app/<id>/current/active
}

func newResolver() *resolver {
	r := &resolver{lookPath: exec.LookPath, readFile: readHead}
	if h, err := os.UserHomeDir(); err == nil {
		r.flatpakRoot = append(r.flatpakRoot, filepath.Join(h, ".local/share/flatpak"))
	}
	r.flatpakRoot = append(r.flatpakRoot, "/var/lib/flatpak")
	return r
}

// readHead reads up to 64 KiB: launcher scripts are small, binaries are
// rejected by their first bytes anyway.
func readHead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	n, _ := f.Read(buf)
	return buf[:n], nil
}

// names returns the lower-case process names App Sync can match for an Exec
// line, or why there are none (ViaLauncher/ViaInterpreter plus the program).
func (r *resolver) names(args []string, flatpakRoot string) (names []string, via, viaKind string) {
	for len(args) > 0 {
		p := base(args[0])
		switch {
		case p == "":
			return nil, "", ""
		case isAssignment(args[0]):
			args = args[1:]
		case p == "env":
			args = skipEnv(args[1:])
		case wrappers[p]:
			args = skipOpts(args[1:])
		case isShell(p) && len(args) > 2 && args[1] == "-c":
			args = firstCommand(args[2])
		case p == "distrobox-enter" || p == "distrobox":
			i := indexOf(args, "--")
			if i < 0 {
				return nil, p, ViaLauncher
			}
			args = args[i+1:]
		case p == "flatpak" && len(args) > 1 && args[1] == "run":
			return r.flatpak(args[2:], flatpakRoot)
		case p == "snap" && len(args) > 2 && args[1] == "run":
			return []string{strings.ToLower(base(args[2]))}, "", ""
		case p == "wine" || p == "wine64":
			return wine(args[1:])
		case launchers[p] || p == "gapplication":
			return nil, p, ViaLauncher
		default:
			for _, a := range args[1:] {
				if strings.Contains(a, "://") || strings.HasPrefix(a, "lutris:") ||
					strings.HasPrefix(a, "--app-id=") || strings.HasPrefix(a, "--app=") {
					return nil, p, ViaLauncher
				}
			}
			if isInterpreter(p) {
				return nil, p, ViaInterpreter
			}
			path := args[0]
			if !strings.Contains(path, "/") {
				if lp, err := r.lookPath(path); err == nil {
					path = lp
				} else {
					path = ""
				}
			}
			names = []string{strings.ToLower(p)}
			if path != "" {
				names = appendNew(names, r.scriptTargets(path)...)
			}
			return names, "", ""
		}
	}
	return nil, "", ""
}

func skipEnv(args []string) []string {
	for len(args) > 0 {
		a := args[0]
		switch {
		case a == "-u" || a == "--unset" || a == "-C" || a == "--chdir":
			args = args[min(2, len(args)):]
		case a == "-S" || a == "--split-string":
			if len(args) < 2 {
				return nil
			}
			return append(splitExec(args[1]), args[2:]...)
		case strings.HasPrefix(a, "-S"):
			return append(splitExec(a[2:]), args[1:]...)
		case strings.HasPrefix(a, "-") || isAssignment(a):
			args = args[1:]
		default:
			return args
		}
	}
	return nil
}

func skipOpts(args []string) []string {
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		if wrapperValueOpts[args[0]] && len(args) > 1 {
			args = args[1:]
		}
		args = args[1:]
	}
	return args
}

// firstCommand takes the first simple command of a shell line that runs a
// program, past cd, export and the like ("cd /opt/x && exec ./run").
func firstCommand(s string) []string {
	for _, part := range strings.FieldsFunc(s, func(r rune) bool { return strings.ContainsRune(";&|\n", r) }) {
		args := splitExec(strings.ReplaceAll(part, "'", `"`))
		if len(args) == 0 {
			continue
		}
		switch args[0] {
		case "cd", "export", "set", "unset", "source", ".", "ulimit", "umask", "true", ":":
			continue
		case "exec":
			args = args[1:]
		}
		return args
	}
	return nil
}

// wine maps "wine C:\\Games\\Foo.exe" to foo.exe; Wine's own .lnk shortcuts
// do not say which exe they start.
func wine(args []string) ([]string, string, string) {
	for _, a := range args {
		l := strings.ToLower(a)
		if l == "start" || strings.HasPrefix(l, "/") && !strings.Contains(l[1:], "/") || strings.HasPrefix(l, "-") {
			continue // start /unix, /exec, options
		}
		if strings.HasSuffix(l, ".exe") {
			return []string{base(l)}, "", ""
		}
		break
	}
	return nil, "wine", ViaLauncher
}

// flatpak maps "flatpak run [opts] app.id" to the command it runs inside the
// sandbox, read from the app's metadata when --command is not given.
func (r *resolver) flatpak(args []string, root string) ([]string, string, string) {
	cmd, id := "", ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case strings.HasPrefix(a, "--command="):
			cmd = strings.TrimPrefix(a, "--command=")
		case a == "--command" && i+1 < len(args):
			i++
			cmd = args[i]
		case strings.HasPrefix(a, "-"):
		default:
			id = a
		}
		if id != "" {
			break
		}
	}
	if id == "" {
		return nil, "flatpak", ViaLauncher
	}
	roots := r.flatpakRoot
	if root != "" {
		roots = append([]string{root}, roots...)
	}
	var app string // the deployed files of the app, if found
	for _, rt := range roots {
		d := filepath.Join(rt, "app", id, "current", "active")
		md, err := r.readFile(filepath.Join(d, "metadata"))
		if err != nil {
			continue
		}
		app = filepath.Join(d, "files")
		if cmd == "" {
			cmd = iniValue(md, "Application", "command")
		}
		break
	}
	if cmd == "" {
		return nil, "flatpak", ViaLauncher
	}
	b := base(cmd)
	if b == "gapplication" { // D-Bus activation: see dbusNames
		return nil, b, ViaLauncher
	}
	if isInterpreter(b) {
		return nil, b, ViaInterpreter
	}
	names := []string{strings.ToLower(b)}
	if app != "" {
		p := cmd
		if !strings.HasPrefix(p, "/") {
			p = "/app/bin/" + p
		}
		if rest, ok := strings.CutPrefix(p, "/app/"); ok {
			names = appendNew(names, r.scriptTargets(filepath.Join(app, rest))...)
		}
	}
	return names, "", ""
}

// scriptTargets reads a shell launcher script and returns the names of the
// programs it execs into (exec [-a name] [VAR=x] [wrapper] /path/prog …),
// leaving out interpreters and anything built from variables alone.
func (r *resolver) scriptTargets(path string) []string {
	b, err := r.readFile(path)
	if err != nil || len(b) < 3 || string(b[:2]) != "#!" {
		return nil
	}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	sc.Buffer(make([]byte, 0, 4096), 64<<10)
	if !sc.Scan() {
		return nil
	}
	shebang := strings.Fields(strings.TrimPrefix(sc.Text(), "#!"))
	if len(shebang) == 0 {
		return nil
	}
	interp := base(shebang[0])
	if interp == "env" && len(shebang) > 1 {
		interp = shebang[1]
	}
	if !isShell(interp) {
		return nil
	}
	var out []string
	for sc.Scan() && len(out) < 3 {
		line := strings.TrimSpace(sc.Text())
		for _, pre := range []string{"then ", "else ", "do "} {
			line = strings.TrimPrefix(line, pre)
		}
		if !strings.HasPrefix(line, "exec ") {
			continue
		}
		args := firstCommand(strings.TrimPrefix(line, "exec "))
		for len(args) > 0 && strings.HasPrefix(args[0], "-") { // exec -a name, -c, -l
			if args[0] == "-a" && len(args) > 1 {
				args = args[1:]
			}
			args = args[1:]
		}
		for len(args) > 0 {
			p := base(args[0])
			switch {
			case isAssignment(args[0]):
				args = args[1:]
				continue
			case p == "env":
				args = skipEnv(args[1:])
				continue
			case wrappers[p]:
				args = skipOpts(args[1:])
				continue
			}
			break
		}
		if len(args) == 0 {
			continue
		}
		a := args[0]
		if a == "" || strings.ContainsAny(a[:1], "<>0123456789") { // a redirection: exec >log 2>&1
			continue
		}
		n := base(a)
		if n == "" || strings.ContainsAny(n, "$`{}()*?<>") || isInterpreter(n) {
			continue
		}
		out = appendNew(out, strings.ToLower(n))
	}
	return out
}

// dbusNames resolves the D-Bus service of a DBusActivatable entry, which is
// what desktops start instead of Exec.
func (r *resolver) dbusNames(id string, dataDirs []string) []string {
	for _, d := range dataDirs {
		b, err := r.readFile(filepath.Join(d, "dbus-1", "services", id+".service"))
		if err != nil {
			continue
		}
		if ex := iniValue(b, "D-BUS Service", "Exec"); ex != "" {
			names, _, _ := r.names(splitExec(ex), flatpakRootOf(d))
			return names
		}
	}
	return nil
}

func indexOf(list []string, s string) int {
	for i, x := range list {
		if x == s {
			return i
		}
	}
	return -1
}

func appendNew(list []string, more ...string) []string {
	for _, m := range more {
		if m != "" && indexOf(list, m) < 0 {
			list = append(list, m)
		}
	}
	return list
}

// iniValue reads key in [group] of a small ini file (Flatpak metadata).
func iniValue(b []byte, group, key string) string {
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			in = line == "["+group+"]"
			continue
		}
		if k, v, ok := strings.Cut(line, "="); in && ok && strings.TrimSpace(k) == key {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
