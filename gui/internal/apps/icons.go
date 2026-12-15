package apps

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// IconTheme finds application icons the way the Icon Theme spec does: the
// theme, the themes it inherits, hicolor, then the pixmaps directories. Only
// PNG and SVG count, since the web view cannot draw XPM.
type IconTheme struct {
	size       int
	bases      []string // ~/.icons, <data dir>/icons…
	pixmapDirs []string
	chain      []*theme
	files      map[string]map[string]bool // directory listings, read once
}

type theme struct {
	name string
	dirs []themeDir
}

type themeDir struct {
	path                                 string
	size, min, max, thresholdSize, scale int
	isScalable, hasThreshold             bool
}

var iconExts = []string{".png", ".svg"}

// NewIconTheme prepares lookups of icons near size pixels in the named theme
// ("" for hicolor alone) under the given data directories.
func NewIconTheme(name string, size int, dataDirs []string) *IconTheme {
	iconTheme := &IconTheme{size: size, files: map[string]map[string]bool{}}
	if home, err := os.UserHomeDir(); err == nil {
		iconTheme.bases = append(iconTheme.bases, filepath.Join(home, ".icons"))
	}
	for _, dataDir := range dataDirs {
		iconTheme.bases = append(iconTheme.bases, filepath.Join(dataDir, "icons"))
		iconTheme.pixmapDirs = append(iconTheme.pixmapDirs, filepath.Join(dataDir, "pixmaps"))
	}
	seen := map[string]bool{}
	var addTheme func(themeName string, depth int)
	addTheme = func(themeName string, depth int) {
		if themeName == "" || seen[themeName] || depth > 8 {
			return
		}
		seen[themeName] = true
		loadedTheme, inherits := iconTheme.load(themeName)
		if loadedTheme == nil {
			return
		}
		if themeName != "hicolor" {
			iconTheme.chain = append(iconTheme.chain, loadedTheme)
		}
		for _, parentName := range inherits {
			addTheme(parentName, depth+1)
		}
	}
	addTheme(name, 0)
	if loadedTheme, _ := iconTheme.load("hicolor"); loadedTheme != nil {
		iconTheme.chain = append(iconTheme.chain, loadedTheme)
	}
	return iconTheme
}

// load reads the first index.theme of a theme.
func (it *IconTheme) load(name string) (*theme, []string) {
	for _, baseDir := range it.bases {
		data, err := os.ReadFile(filepath.Join(baseDir, name, "index.theme"))
		if err != nil {
			continue
		}
		groups := iniGroups(data)
		top := groups["Icon Theme"]
		loadedTheme := &theme{name: name}
		for _, directoryName := range append(splitList(strings.ReplaceAll(top["Directories"], ",", ";")), splitList(strings.ReplaceAll(top["ScaledDirectories"], ",", ";"))...) {
			group := groups[directoryName]
			if group == nil {
				continue
			}
			directory := themeDir{path: directoryName, size: parseInt(group["Size"], 0), scale: parseInt(group["Scale"], 1), thresholdSize: parseInt(group["Threshold"], 2)}
			directory.min, directory.max = parseInt(group["MinSize"], directory.size), parseInt(group["MaxSize"], directory.size)
			switch group["Type"] {
			case "Scalable":
				directory.isScalable = true
			case "Fixed":
			default:
				directory.hasThreshold = true
			}
			loadedTheme.dirs = append(loadedTheme.dirs, directory)
		}
		var parents []string
		for _, parent := range strings.Split(top["Inherits"], ",") {
			if parent = strings.TrimSpace(parent); parent != "" {
				parents = append(parents, parent)
			}
		}
		return loadedTheme, parents
	}
	return nil, nil
}

// Lookup returns the file for an Icon= value (a name or an absolute path),
// or "".
func (it *IconTheme) Lookup(icon string) string {
	if icon == "" {
		return ""
	}
	if filepath.IsAbs(icon) {
		if hasExt(icon) {
			if _, err := os.Stat(icon); err == nil {
				return icon
			}
		} else if ImageType(icon) != "" { // AppImage integration writes extension-less files
			return icon
		}
		return ""
	}
	for _, extension := range append(iconExts, ".xpm") {
		icon = strings.TrimSuffix(icon, extension)
	}
	for _, iconTheme := range it.chain {
		if path := it.inTheme(iconTheme, icon); path != "" {
			return path
		}
	}
	for _, pixmapDir := range it.pixmapDirs {
		if path := it.file(pixmapDir, icon); path != "" {
			return path
		}
	}
	return ""
}

// inTheme picks the directory whose size matches (or is closest), as in the
// spec's LookupIcon; scale 1 directories only.
func (it *IconTheme) inTheme(iconTheme *theme, icon string) string {
	best, bestDist := "", 1<<30
	for _, dir := range iconTheme.dirs {
		if dir.scale != 1 {
			continue
		}
		for _, baseDir := range it.bases {
			path := it.file(filepath.Join(baseDir, iconTheme.name, dir.path), icon)
			if path == "" {
				continue
			}
			if dir.matches(it.size) {
				return path
			}
			if dist := dir.distance(it.size); dist < bestDist {
				best, bestDist = path, dist
			}
		}
	}
	return best
}

func (td themeDir) matches(size int) bool {
	switch {
	case td.isScalable:
		return td.min <= size && size <= td.max
	case td.hasThreshold:
		return td.size-td.thresholdSize <= size && size <= td.size+td.thresholdSize
	}
	return td.size == size
}

func (td themeDir) distance(size int) int {
	lo, hi := td.size, td.size
	switch {
	case td.isScalable:
		lo, hi = td.min, td.max
	case td.hasThreshold:
		lo, hi = td.size-td.thresholdSize, td.size+td.thresholdSize
	}
	switch {
	case size < lo:
		return lo - size
	case size > hi:
		return size - hi
	}
	return 0
}

// file returns dir/icon.png or .svg when the directory has it.
func (it *IconTheme) file(dir, icon string) string {
	names, ok := it.files[dir]
	if !ok {
		names = map[string]bool{}
		if dirEntries, err := os.ReadDir(dir); err == nil {
			for _, dirEntry := range dirEntries {
				names[dirEntry.Name()] = true
			}
		}
		it.files[dir] = names
	}
	for _, dirEntry := range iconExts {
		if names[icon+dirEntry] {
			return filepath.Join(dir, icon+dirEntry)
		}
	}
	return ""
}

// ImageType returns the MIME type of a PNG or SVG file, judged by its first
// bytes, or "".
func ImageType(path string) string {
	head, err := readHead(path)
	if err != nil {
		return ""
	}
	if len(head) > 1024 {
		head = head[:1024]
	}
	switch {
	case strings.HasPrefix(string(head), "\x89PNG\r\n\x1a\n"):
		return "image/png"
	case strings.Contains(string(head), "<svg"):
		return "image/svg+xml"
	}
	return ""
}

func hasExt(path string) bool {
	for _, extension := range iconExts {
		if strings.HasSuffix(strings.ToLower(path), extension) {
			return true
		}
	}
	return false
}

func parseInt(text string, fallback int) int {
	if number, err := strconv.Atoi(strings.TrimSpace(text)); err == nil {
		return number
	}
	return fallback
}

// iniGroups parses a small ini file into groups of keys.
func iniGroups(content []byte) map[string]map[string]string {
	out := map[string]map[string]string{}
	var currentGroup map[string]string
	for _, line := range strings.Split(string(content), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[' && strings.HasSuffix(line, "]"):
			currentGroup = map[string]string{}
			out[line[1:len(line)-1]] = currentGroup
		case currentGroup != nil:
			if key, value, ok := strings.Cut(line, "="); ok {
				currentGroup[strings.TrimSpace(key)] = strings.TrimSpace(value)
			}
		}
	}
	return out
}

// ThemeName guesses the icon theme from the toolkit settings files, for
// when the desktop settings (portal, gsettings) give none: KDE's kdeglobals,
// then GTK's settings.ini.
func ThemeName() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	if content, err := os.ReadFile(filepath.Join(dir, "kdeglobals")); err == nil {
		if themeName := iniGroups(content)["Icons"]["Theme"]; themeName != "" {
			return themeName
		}
	}
	for _, gtkDir := range []string{"gtk-4.0", "gtk-3.0"} {
		if content, err := os.ReadFile(filepath.Join(dir, gtkDir, "settings.ini")); err == nil {
			if themeName := iniGroups(content)["Settings"]["gtk-icon-theme-name"]; themeName != "" {
				return themeName
			}
		}
	}
	return ""
}
