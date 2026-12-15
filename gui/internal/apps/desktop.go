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
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		dirs = append(dirs, dir)
	} else if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local/share"))
	}
	systemDirs := os.Getenv("XDG_DATA_DIRS")
	if systemDirs == "" {
		systemDirs = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(systemDirs)...)
	if home != "" {
		dirs = append(dirs, filepath.Join(home, ".local/share/flatpak/exports/share"))
	}
	dirs = append(dirs, "/var/lib/flatpak/exports/share", "/var/lib/snapd/desktop")
	var uniqueDirs []string
	seen := map[string]bool{}
	for _, dir := range dirs {
		if dir = filepath.Clean(dir); dir != "." && !seen[dir] {
			seen[dir] = true
			uniqueDirs = append(uniqueDirs, dir)
		}
	}
	return uniqueDirs
}

// Scan lists the applications shown in the desktop menu, sorted by name. An
// ID found in several directories counts once, from the first; Hidden and
// NoDisplay entries (and those for other desktops) are left out.
func Scan(options Options) []Entry {
	pathResolver := newResolver()
	seen := map[string]bool{}
	var entries []Entry
	for _, dataDir := range options.DataDirs {
		root := filepath.Join(dataDir, "applications")
		_ = filepath.WalkDir(root, func(path string, dirEntry fs.DirEntry, err error) error {
			if err != nil || dirEntry.IsDir() || !strings.HasSuffix(path, ".desktop") {
				return nil
			}
			rel, _ := filepath.Rel(root, path)
			id := strings.ReplaceAll(rel, "/", "-")
			if seen[id] {
				return nil
			}
			seen[id] = true
			content, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if entry, ok := parseEntry(content, id, options, pathResolver, flatpakRootOf(dataDir)); ok {
				entries = append(entries, entry)
			}
			return nil
		})
	}
	if options.Icons != nil {
		for i := range entries {
			entries[i].IconPath = options.Icons.Lookup(entries[i].IconPath)
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name) })
	return entries
}

// flatpakRootOf returns the Flatpak installation behind an exports dir.
func flatpakRootOf(dataDir string) string {
	if root, ok := strings.CutSuffix(dataDir, "/exports/share"); ok {
		return root
	}
	return ""
}

// parseEntry reads the [Desktop Entry] group; IconPath holds the Icon value
// until Scan resolves it.
func parseEntry(content []byte, id string, options Options, pathResolver *resolver, flatpakRoot string) (Entry, bool) {
	keyValues := desktopGroup(content)
	if keyValues["Type"] != "Application" || keyValues["Hidden"] == "true" || keyValues["NoDisplay"] == "true" {
		return Entry{}, false
	}
	if only := splitList(keyValues["OnlyShowIn"]); len(only) > 0 && !hasOverlap(only, options.Desktops) {
		return Entry{}, false
	}
	if hasOverlap(splitList(keyValues["NotShowIn"]), options.Desktops) {
		return Entry{}, false
	}
	if tryExec := keyValues["TryExec"]; tryExec != "" {
		if strings.Contains(tryExec, "/") {
			if _, err := os.Stat(tryExec); err != nil {
				return Entry{}, false
			}
		} else if _, err := pathResolver.lookPath(tryExec); err != nil {
			return Entry{}, false
		}
	}
	readLocalized := func(key string) string {
		for _, locale := range locales(options.Lang) {
			if value := keyValues[key+"["+locale+"]"]; value != "" {
				return value
			}
		}
		return keyValues[key]
	}
	entry := Entry{
		ID: id, Name: readLocalized("Name"), Generic: readLocalized("GenericName"), Comment: readLocalized("Comment"),
		Keywords: splitList(readLocalized("Keywords")), IconPath: keyValues["Icon"], WMClass: keyValues["StartupWMClass"],
		Flatpak: keyValues["X-Flatpak"],
	}
	if entry.Name == "" || keyValues["Exec"] == "" {
		return Entry{}, false
	}
	entry.Match, entry.Via, entry.ViaKind = pathResolver.resolveNames(splitExec(keyValues["Exec"]), flatpakRoot)
	if keyValues["DBusActivatable"] == "true" || entry.Via == "gapplication" {
		if names := pathResolver.findDBusNames(strings.TrimSuffix(id, ".desktop"), options.DataDirs); len(names) > 0 {
			entry.Match, entry.Via, entry.ViaKind = appendNew(names, entry.Match...), "", ""
		}
	}
	if entry.Match == nil {
		entry.Match = []string{}
	}
	return entry, true
}

// desktopGroup returns the unescaped keys of the [Desktop Entry] group.
func desktopGroup(content []byte) map[string]string {
	keyValues := map[string]string{}
	isInGroup := false
	scanner := bufio.NewScanner(bytes.NewReader(content))
	scanner.Buffer(make([]byte, 0, 4096), 1<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '[' {
			if isInGroup {
				break
			}
			isInGroup = line == "[Desktop Entry]"
			continue
		}
		if key, value, ok := strings.Cut(line, "="); isInGroup && ok {
			key = strings.TrimSpace(key)
			if _, dup := keyValues[key]; !dup {
				keyValues[key] = unescape(strings.TrimSpace(value))
			}
		}
	}
	return keyValues
}

// unescape resolves the escapes of string values (\s \n \t \r \\).
func unescape(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	var builder strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' && i+1 < len(value) {
			i++
			switch value[i] {
			case 's':
				builder.WriteByte(' ')
			case 'n':
				builder.WriteByte('\n')
			case 't':
				builder.WriteByte('\t')
			case 'r':
				builder.WriteByte('\r')
			case '\\':
				builder.WriteByte('\\')
			default: // \; in lists and others stay for the next step
				builder.WriteByte('\\')
				builder.WriteByte(value[i])
			}
			continue
		}
		builder.WriteByte(value[i])
	}
	return builder.String()
}

// list splits a ;-separated value.
func splitList(value string) []string {
	var items []string
	for _, part := range strings.Split(value, ";") {
		if part = strings.TrimSpace(strings.ReplaceAll(part, `\`, "")); part != "" {
			items = append(items, part)
		}
	}
	return items
}

func hasOverlap(first, second []string) bool {
	for _, firstItem := range first {
		for _, secondItem := range second {
			if firstItem != "" && strings.EqualFold(firstItem, secondItem) {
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
	var suffixes []string
	for _, env := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		locale := os.Getenv(env)
		if locale == "" {
			continue
		}
		if i := strings.IndexAny(locale, ".@"); i >= 0 {
			locale = locale[:i]
		}
		if strings.HasPrefix(locale, lang+"_") {
			suffixes = append(suffixes, locale)
		}
		break
	}
	if lang == "pt" && indexOf(suffixes, "pt_BR") < 0 {
		suffixes = append(suffixes, "pt_BR")
	}
	return append(suffixes, lang)
}
