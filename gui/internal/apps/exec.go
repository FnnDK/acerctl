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
func splitExec(value string) []string {
	var tokens []string
	var current strings.Builder
	isQuoted, hasToken := false, false
	flush := func() {
		if hasToken || current.Len() > 0 {
			tokens = append(tokens, current.String())
		}
		current.Reset()
		hasToken = false
	}
	for i := 0; i < len(value); i++ {
		char := value[i]
		switch {
		case isQuoted && char == '\\' && i+1 < len(value):
			i++
			current.WriteByte(value[i])
		case char == '"':
			isQuoted = !isQuoted
			hasToken = true
		case !isQuoted && (char == ' ' || char == '\t' || char == '\n'):
			flush()
		default:
			current.WriteByte(char)
		}
	}
	flush()
	args := tokens[:0]
	for _, arg := range tokens {
		if len(arg) == 2 && arg[0] == '%' && arg[1] != '%' { // a field code alone
			continue
		}
		if arg == "@@" || arg == "@@u" {
			continue
		}
		args = append(args, strings.ReplaceAll(arg, "%%", "%"))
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

func isInterpreter(name string) bool {
	name = strings.ToLower(name)
	return interpreters[name] || interpreters[strings.TrimRight(name, "0123456789.-")]
}

func isShell(name string) bool {
	switch name {
	case "sh", "bash", "dash", "zsh", "ksh":
		return true
	}
	return false
}

func isAssignment(arg string) bool {
	i := strings.IndexByte(arg, '=')
	return i > 0 && !strings.ContainsAny(arg[:i], `/\-$"'`)
}

func base(path string) string {
	if i := strings.LastIndexAny(path, `/\`); i >= 0 {
		return path[i+1:]
	}
	return path
}

// resolver finds what an Exec line runs; tests replace its lookups.
type resolver struct {
	lookPath     func(string) (string, error)
	readFile     func(string) ([]byte, error)
	flatpakRoots []string // installations: <root>/app/<id>/current/active
}

func newResolver() *resolver {
	fileResolver := &resolver{lookPath: exec.LookPath, readFile: readHead}
	if home, err := os.UserHomeDir(); err == nil {
		fileResolver.flatpakRoots = append(fileResolver.flatpakRoots, filepath.Join(home, ".local/share/flatpak"))
	}
	fileResolver.flatpakRoots = append(fileResolver.flatpakRoots, "/var/lib/flatpak")
	return fileResolver
}

// readHead reads up to 64 KiB: launcher scripts are small, binaries are
// rejected by their first bytes anyway.
func readHead(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	buffer := make([]byte, 64<<10)
	bytesRead, _ := file.Read(buffer)
	return buffer[:bytesRead], nil
}

// resolveNames returns the lower-case process names App Sync can match for an Exec
// line, or why there are none (ViaLauncher/ViaInterpreter plus the program).
func (r *resolver) resolveNames(args []string, flatpakRoot string) (names []string, via, viaKind string) {
	for len(args) > 0 {
		program := base(args[0])
		switch {
		case program == "":
			return nil, "", ""
		case isAssignment(args[0]):
			args = args[1:]
		case program == "env":
			args = skipEnv(args[1:])
		case wrappers[program]:
			args = skipOpts(args[1:])
		case isShell(program) && len(args) > 2 && args[1] == "-c":
			args = firstCommand(args[2])
		case program == "distrobox-enter" || program == "distrobox":
			i := indexOf(args, "--")
			if i < 0 {
				return nil, program, ViaLauncher
			}
			args = args[i+1:]
		case program == "flatpak" && len(args) > 1 && args[1] == "run":
			return r.resolveFlatpak(args[2:], flatpakRoot)
		case program == "snap" && len(args) > 2 && args[1] == "run":
			return []string{strings.ToLower(base(args[2]))}, "", ""
		case program == "wine" || program == "wine64":
			return mapWineCommand(args[1:])
		case launchers[program] || program == "gapplication":
			return nil, program, ViaLauncher
		default:
			for _, arg := range args[1:] {
				if strings.Contains(arg, "://") || strings.HasPrefix(arg, "lutris:") ||
					strings.HasPrefix(arg, "--app-id=") || strings.HasPrefix(arg, "--app=") {
					return nil, program, ViaLauncher
				}
			}
			if isInterpreter(program) {
				return nil, program, ViaInterpreter
			}
			path := args[0]
			if !strings.Contains(path, "/") {
				if resolvedPath, err := r.lookPath(path); err == nil {
					path = resolvedPath
				} else {
					path = ""
				}
			}
			names = []string{strings.ToLower(program)}
			if path != "" {
				names = appendNew(names, r.readScriptTargets(path)...)
			}
			return names, "", ""
		}
	}
	return nil, "", ""
}

func skipEnv(args []string) []string {
	for len(args) > 0 {
		arg := args[0]
		switch {
		case arg == "-u" || arg == "--unset" || arg == "-C" || arg == "--chdir":
			args = args[min(2, len(args)):]
		case arg == "-S" || arg == "--split-string":
			if len(args) < 2 {
				return nil
			}
			return append(splitExec(args[1]), args[2:]...)
		case strings.HasPrefix(arg, "-S"):
			return append(splitExec(arg[2:]), args[1:]...)
		case strings.HasPrefix(arg, "-") || isAssignment(arg):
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
func firstCommand(commandLine string) []string {
	for _, part := range strings.FieldsFunc(commandLine, func(char rune) bool { return strings.ContainsRune(";&|\n", char) }) {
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

// mapWineCommand maps "wine C:\\Games\\Foo.exe" to foo.exe; Wine's own .lnk shortcuts
// do not say which exe they start.
func mapWineCommand(args []string) ([]string, string, string) {
	for _, arg := range args {
		lowered := strings.ToLower(arg)
		if lowered == "start" || strings.HasPrefix(lowered, "/") && !strings.Contains(lowered[1:], "/") || strings.HasPrefix(lowered, "-") {
			continue // start /unix, /exec, options
		}
		if strings.HasSuffix(lowered, ".exe") {
			return []string{base(lowered)}, "", ""
		}
		break
	}
	return nil, "wine", ViaLauncher
}

// resolveFlatpak maps "flatpak run [opts] app.id" to the command it runs inside the
// sandbox, read from the app's metadata when --command is not given.
func (r *resolver) resolveFlatpak(args []string, root string) ([]string, string, string) {
	command, id := "", ""
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case strings.HasPrefix(arg, "--command="):
			command = strings.TrimPrefix(arg, "--command=")
		case arg == "--command" && i+1 < len(args):
			i++
			command = args[i]
		case strings.HasPrefix(arg, "-"):
		default:
			id = arg
		}
		if id != "" {
			break
		}
	}
	if id == "" {
		return nil, "flatpak", ViaLauncher
	}
	roots := r.flatpakRoots
	if root != "" {
		roots = append([]string{root}, roots...)
	}
	var appFilesDir string // the deployed files of the app, if found
	for _, installRoot := range roots {
		deployDir := filepath.Join(installRoot, "app", id, "current", "active")
		metadata, err := r.readFile(filepath.Join(deployDir, "metadata"))
		if err != nil {
			continue
		}
		appFilesDir = filepath.Join(deployDir, "files")
		if command == "" {
			command = iniValue(metadata, "Application", "command")
		}
		break
	}
	if command == "" {
		return nil, "flatpak", ViaLauncher
	}
	commandName := base(command)
	if commandName == "gapplication" { // D-Bus activation: see findDBusNames
		return nil, commandName, ViaLauncher
	}
	if isInterpreter(commandName) {
		return nil, commandName, ViaInterpreter
	}
	names := []string{strings.ToLower(commandName)}
	if appFilesDir != "" {
		commandPath := command
		if !strings.HasPrefix(commandPath, "/") {
			commandPath = "/app/bin/" + commandPath
		}
		if rest, ok := strings.CutPrefix(commandPath, "/app/"); ok {
			names = appendNew(names, r.readScriptTargets(filepath.Join(appFilesDir, rest))...)
		}
	}
	return names, "", ""
}

// readScriptTargets reads a shell launcher script and returns the names of the
// programs it execs into (exec [-a name] [VAR=x] [wrapper] /path/prog …),
// leaving out interpreters and anything built from variables alone.
func (r *resolver) readScriptTargets(path string) []string {
	script, err := r.readFile(path)
	if err != nil || len(script) < 3 || string(script[:2]) != "#!" {
		return nil
	}
	scanner := bufio.NewScanner(strings.NewReader(string(script)))
	scanner.Buffer(make([]byte, 0, 4096), 64<<10)
	if !scanner.Scan() {
		return nil
	}
	shebang := strings.Fields(strings.TrimPrefix(scanner.Text(), "#!"))
	if len(shebang) == 0 {
		return nil
	}
	interpreter := base(shebang[0])
	if interpreter == "env" && len(shebang) > 1 {
		interpreter = shebang[1]
	}
	if !isShell(interpreter) {
		return nil
	}
	var targets []string
	for scanner.Scan() && len(targets) < 3 {
		line := strings.TrimSpace(scanner.Text())
		for _, prefix := range []string{"then ", "else ", "do "} {
			line = strings.TrimPrefix(line, prefix)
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
			program := base(args[0])
			switch {
			case isAssignment(args[0]):
				args = args[1:]
				continue
			case program == "env":
				args = skipEnv(args[1:])
				continue
			case wrappers[program]:
				args = skipOpts(args[1:])
				continue
			}
			break
		}
		if len(args) == 0 {
			continue
		}
		target := args[0]
		if target == "" || strings.ContainsAny(target[:1], "<>0123456789") { // a redirection: exec >log 2>&1
			continue
		}
		targetName := base(target)
		if targetName == "" || strings.ContainsAny(targetName, "$`{}()*?<>") || isInterpreter(targetName) {
			continue
		}
		targets = appendNew(targets, strings.ToLower(targetName))
	}
	return targets
}

// findDBusNames resolves the D-Bus service of a DBusActivatable entry, which is
// what desktops start instead of Exec.
func (r *resolver) findDBusNames(id string, dataDirs []string) []string {
	for _, dir := range dataDirs {
		service, err := r.readFile(filepath.Join(dir, "dbus-1", "services", id+".service"))
		if err != nil {
			continue
		}
		if execLine := iniValue(service, "D-BUS Service", "Exec"); execLine != "" {
			names, _, _ := r.resolveNames(splitExec(execLine), flatpakRootOf(dir))
			return names
		}
	}
	return nil
}

func indexOf(items []string, target string) int {
	for i, item := range items {
		if item == target {
			return i
		}
	}
	return -1
}

func appendNew(items []string, extras ...string) []string {
	for _, item := range extras {
		if item != "" && indexOf(items, item) < 0 {
			items = append(items, item)
		}
	}
	return items
}

// iniValue reads key in [group] of a small ini file (Flatpak metadata).
func iniValue(content []byte, group, key string) string {
	isInGroup := false
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			isInGroup = line == "["+group+"]"
			continue
		}
		if name, value, ok := strings.Cut(line, "="); isInGroup && ok && strings.TrimSpace(name) == key {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
