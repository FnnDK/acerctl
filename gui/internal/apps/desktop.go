// Package apps lists the installed desktop applications and the running
// processes for the scenario editor's app picker, with the process names
// App Sync matches for each (see exec.go).
package apps

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Entry is one application of the desktop menu.
type Entry struct {
	ID       string   `json:"id"` // desktop file ID, e.g. org.gnome.Nautilus.desktop
	Name     string   `json:"name"`
	Generic  string   `json:"generic,omitempty"`
	Comment  string   `json:"comment,omitempty"`
	Keywords []string `json:"keywords,omitempty"`
	Icon     string   `json:"icon,omitempty"` // URL set by the GUI from IconPath
	Match    []string `json:"match"`          // process names for the scenario; empty: see Via
	Via      string   `json:"via,omitempty"`  // the launcher or interpreter when Match is empty
	ViaKind  string   `json:"via_kind,omitempty"`
	Flatpak  string   `json:"flatpak,omitempty"` // Flatpak app ID

	IconPath string `json:"-"`
	WMClass  string `json:"-"` // StartupWMClass, only to name running processes
}

// Options are the parts of the environment a scan depends on.
type Options struct {
	Lang     string   // GUI language ("pt", "en"); localised keys use it
	Desktops []string // XDG_CURRENT_DESKTOP, for OnlyShowIn/NotShowIn
	DataDirs []string // XDG_DATA_HOME first, then XDG_DATA_DIRS
	Icons    *IconTheme
}

// DefaultOptions reads the environment: the XDG data directories plus the
// Flatpak and Snap export directories when the session did not add them.
func DefaultOptions(lang string) Options {
	return Options{Lang: lang, Desktops: strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":"), DataDirs: DataDirs()}
}

// DataDirs returns XDG_DATA_HOME and XDG_DATA_DIRS in lookup order.
func DataDirs() []string {
	var dirs []string
	home, _ := os.UserHomeDir()
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		dirs = append(dirs, d)
	} else if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local/share"))
	}
	sys := os.Getenv("XDG_DATA_DIRS")
	if sys == "" {
		sys = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(sys)...)
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local/share/flatpak/exports/share"))
	}
	dirs = append(dirs, "/var/lib/flatpak/exports/share", "/var/lib/snapd/desktop")
	var out []string
	seen := map[string]bool{}
	for _, d := range dirs {
		if d = filepath.Clean(d); d != "." && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// Scan lists the applications shown in the desktop menu, sorted by name. An
// ID found in several directories counts once, from the first; Hidden and
// NoDisplay entries (and those for other desktops) are left out.
func Scan(o Options) []Entry {
	r := newResolver()
	seen := map[string]bool{}
	var out []Entry
	for _, d := range o.DataDirs {
		root := filepath.Join(d, "applications")
		_ = filepath.WalkDir(root, func(path string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() || !strings.HasSuffix(path, ".desktop") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			id := strings.ReplaceAll(rel, "/", "-")
			if seen[id] {
				return nil
			}
			seen[id] = true
			b, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if e, ok := parseEntry(b, id, o, r, flatpakRootOf(d)); ok {
				out = append(out, e)
			}
			return nil
		})
	}
	if o.Icons != nil {
		for i := range out {
			out[i].IconPath = o.Icons.Lookup(out[i].IconPath)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out
}

// flatpakRootOf returns the Flatpak installation behind an exports dir.
func flatpakRootOf(dataDir string) string {
	if r, ok := strings.CutSuffix(dataDir, "/exports/share"); ok {
		return r
	}
	return ""
}

// parseEntry reads the [Desktop Entry] group; IconPath holds the Icon value
// until Scan resolves it.
func parseEntry(b []byte, id string, o Options, r *resolver, flatpakRoot string) (Entry, bool) {
	kv := desktopGroup(b)
	if kv["Type"] != "Application" || kv["Hidden"] == "true" || kv["NoDisplay"] == "true" {
		return Entry{}, false
	}
	if only := list(kv["OnlyShowIn"]); len(only) > 0 && !overlaps(only, o.Desktops) {
		return Entry{}, false
	}
	if overlaps(list(kv["NotShowIn"]), o.Desktops) {
		return Entry{}, false
	}
	if te := kv["TryExec"]; te != "" {
		if strings.Contains(te, "/") {
			if _, err := os.Stat(te); err != nil {
				return Entry{}, false
			}
		} else if _, err := r.lookPath(te); err != nil {
			return Entry{}, false
		}
	}
	loc := func(k string) string {
		for _, l := range locales(o.Lang) {
			if v := kv[k+"["+l+"]"]; v != "" {
				return v
			}
		}
		return kv[k]
	}
	e := Entry{
		ID: id, Name: loc("Name"), Generic: loc("GenericName"), Comment: loc("Comment"),
		Keywords: list(loc("Keywords")), IconPath: kv["Icon"], WMClass: kv["StartupWMClass"],
		Flatpak: kv["X-Flatpak"],
	}
	if e.Name == "" || kv["Exec"] == "" {
		return Entry{}, false
	}
	e.Match, e.Via, e.ViaKind = r.names(splitExec(kv["Exec"]), flatpakRoot)
	if kv["DBusActivatable"] == "true" || e.Via == "gapplication" {
		if names := r.dbusNames(strings.TrimSuffix(id, ".desktop"), o.DataDirs); len(names) > 0 {
			e.Match, e.Via, e.ViaKind = appendNew(names, e.Match...), "", ""
		}
	}
	if e.Match == nil {
		e.Match = []string{}
	}
	return e, true
}

// desktopGroup returns the unescaped keys of the [Desktop Entry] group.
func desktopGroup(b []byte) map[string]string {
	kv := map[string]string{}
	in := false
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 4096), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			if in {
				break
			}
			in = line == "[Desktop Entry]"
			continue
		}
		if k, v, ok := strings.Cut(line, "="); in && ok {
			k = strings.TrimSpace(k)
			if _, dup := kv[k]; !dup {
				kv[k] = unescape(strings.TrimSpace(v))
			}
		}
	}
	return kv
}

// unescape resolves the escapes of string values (\s \n \t \r \\).
func unescape(v string) string {
	if !strings.Contains(v, `\`) {
		return v
	}
	var sb strings.Builder
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' && i+1 < len(v) {
			i++
			switch v[i] {
			case 's':
				sb.WriteByte(' ')
			case 'n':
				sb.WriteByte('\n')
			case 't':
				sb.WriteByte('\t')
			case 'r':
				sb.WriteByte('\r')
			case '\\':
				sb.WriteByte('\\')
			default: // \; in lists and others stay for the next step
				sb.WriteByte('\\')
				sb.WriteByte(v[i])
			}
			continue
		}
		sb.WriteByte(v[i])
	}
	return sb.String()
}

// list splits a ;-separated value.
func list(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ";") {
		if s = strings.TrimSpace(strings.ReplaceAll(s, `\`, "")); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func overlaps(a, b []string) bool {
	for _, x := range a {
		for _, y := range b {
			if x != "" && strings.EqualFold(x, y) {
				return true
			}
		}
	}
	return false
}

// locales are the [locale] suffixes to try for the GUI language, the
// system locale first when it is in that language (pt → pt_BR, pt).
func locales(lang string) []string {
	if lang == "" {
		return nil
	}
	var out []string
	for _, env := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		l := os.Getenv(env)
		if l == "" {
			continue
		}
		if i := strings.IndexAny(l, ".@"); i >= 0 {
			l = l[:i]
		}
		if strings.HasPrefix(l, lang+"_") {
			out = append(out, l)
		}
		break
	}
	if lang == "pt" && indexOf(out, "pt_BR") < 0 {
		out = append(out, "pt_BR")
	}
	return append(out, lang)
}
