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
	size   int
	bases  []string // ~/.icons, <data dir>/icons…
	pixmap []string
	chain  []*theme
	files  map[string]map[string]bool // directory listings, read once
}

type theme struct {
	name string
	dirs []themeDir
}

type themeDir struct {
	path                       string
	size, min, max, thr, scale int
	scalable, threshold        bool
}

var iconExts = []string{".png", ".svg"}

// NewIconTheme prepares lookups of icons near size pixels in the named theme
// ("" for hicolor alone) under the given data directories.
func NewIconTheme(name string, size int, dataDirs []string) *IconTheme {
	t := &IconTheme{size: size, files: map[string]map[string]bool{}}
	if h, err := os.UserHomeDir(); err == nil {
		t.bases = append(t.bases, filepath.Join(h, ".icons"))
	}
	for _, d := range dataDirs {
		t.bases = append(t.bases, filepath.Join(d, "icons"))
		t.pixmap = append(t.pixmap, filepath.Join(d, "pixmaps"))
	}
	seen := map[string]bool{}
	var add func(n string, depth int)
	add = func(n string, depth int) {
		if n == "" || seen[n] || depth > 8 {
			return
		}
		seen[n] = true
		th, inherits := t.load(n)
		if th == nil {
			return
		}
		if n != "hicolor" {
			t.chain = append(t.chain, th)
		}
		for _, p := range inherits {
			add(p, depth+1)
		}
	}
	add(name, 0)
	if th, _ := t.load("hicolor"); th != nil {
		t.chain = append(t.chain, th)
	}
	return t
}

// load reads the first index.theme of a theme.
func (t *IconTheme) load(name string) (*theme, []string) {
	for _, b := range t.bases {
		data, err := os.ReadFile(filepath.Join(b, name, "index.theme"))
		if err != nil {
			continue
		}
		groups := iniGroups(data)
		top := groups["Icon Theme"]
		th := &theme{name: name}
		for _, d := range append(list(strings.ReplaceAll(top["Directories"], ",", ";")), list(strings.ReplaceAll(top["ScaledDirectories"], ",", ";"))...) {
			g := groups[d]
			if g == nil {
				continue
			}
			td := themeDir{path: d, size: atoi(g["Size"], 0), scale: atoi(g["Scale"], 1), thr: atoi(g["Threshold"], 2)}
			td.min, td.max = atoi(g["MinSize"], td.size), atoi(g["MaxSize"], td.size)
			switch g["Type"] {
			case "Scalable":
				td.scalable = true
			case "Fixed":
			default:
				td.threshold = true
			}
			th.dirs = append(th.dirs, td)
		}
		var inh []string
		for _, s := range strings.Split(top["Inherits"], ",") {
			if s = strings.TrimSpace(s); s != "" {
				inh = append(inh, s)
			}
		}
		return th, inh
	}
	return nil, nil
}

// Lookup returns the file for an Icon= value (a name or an absolute path),
// or "".
func (t *IconTheme) Lookup(icon string) string {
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
	for _, e := range append(iconExts, ".xpm") {
		icon = strings.TrimSuffix(icon, e)
	}
	for _, th := range t.chain {
		if p := t.inTheme(th, icon); p != "" {
			return p
		}
	}
	for _, d := range t.pixmap {
		if p := t.file(d, icon); p != "" {
			return p
		}
	}
	return ""
}

// inTheme picks the directory whose size matches (or is closest), as in the
// spec's LookupIcon; scale 1 directories only.
func (t *IconTheme) inTheme(th *theme, icon string) string {
	best, bestDist := "", 1<<30
	for _, d := range th.dirs {
		if d.scale != 1 {
			continue
		}
		for _, b := range t.bases {
			p := t.file(filepath.Join(b, th.name, d.path), icon)
			if p == "" {
				continue
			}
			if d.matches(t.size) {
				return p
			}
			if dist := d.distance(t.size); dist < bestDist {
				best, bestDist = p, dist
			}
		}
	}
	return best
}

func (d themeDir) matches(size int) bool {
	switch {
	case d.scalable:
		return d.min <= size && size <= d.max
	case d.threshold:
		return d.size-d.thr <= size && size <= d.size+d.thr
	}
	return d.size == size
}

func (d themeDir) distance(size int) int {
	lo, hi := d.size, d.size
	switch {
	case d.scalable:
		lo, hi = d.min, d.max
	case d.threshold:
		lo, hi = d.size-d.thr, d.size+d.thr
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
func (t *IconTheme) file(dir, icon string) string {
	names, ok := t.files[dir]
	if !ok {
		names = map[string]bool{}
		if ents, err := os.ReadDir(dir); err == nil {
			for _, e := range ents {
				names[e.Name()] = true
			}
		}
		t.files[dir] = names
	}
	for _, e := range iconExts {
		if names[icon+e] {
			return filepath.Join(dir, icon+e)
		}
	}
	return ""
}

// ImageType returns the MIME type of a PNG or SVG file, judged by its first
// bytes, or "".
func ImageType(path string) string {
	b, err := readHead(path)
	if err != nil {
		return ""
	}
	if len(b) > 1024 {
		b = b[:1024]
	}
	switch {
	case strings.HasPrefix(string(b), "\x89PNG\r\n\x1a\n"):
		return "image/png"
	case strings.Contains(string(b), "<svg"):
		return "image/svg+xml"
	}
	return ""
}

func hasExt(p string) bool {
	for _, e := range iconExts {
		if strings.HasSuffix(strings.ToLower(p), e) {
			return true
		}
	}
	return false
}

func atoi(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}

// iniGroups parses a small ini file into groups of keys.
func iniGroups(b []byte) map[string]map[string]string {
	out := map[string]map[string]string{}
	var cur map[string]string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[' && strings.HasSuffix(line, "]"):
			cur = map[string]string{}
			out[line[1:len(line)-1]] = cur
		case cur != nil:
			if k, v, ok := strings.Cut(line, "="); ok {
				cur[strings.TrimSpace(k)] = strings.TrimSpace(v)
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
	if b, err := os.ReadFile(filepath.Join(dir, "kdeglobals")); err == nil {
		if v := iniGroups(b)["Icons"]["Theme"]; v != "" {
			return v
		}
	}
	for _, g := range []string{"gtk-4.0", "gtk-3.0"} {
		if b, err := os.ReadFile(filepath.Join(dir, g, "settings.ini")); err == nil {
			if v := iniGroups(b)["Settings"]["gtk-icon-theme-name"]; v != "" {
				return v
			}
		}
	}
	return ""
}
