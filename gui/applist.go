package main

import (
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"acerctl/gui/internal/apps"
)

// The scenario editor's app picker: the applications of the desktop menu and
// the running processes, each with the names App Sync matches. Their icons
// are served under /appicon/<id>, ids standing for files found by a scan.

const iconSize = 128 // px; tiles show 52 CSS px, so this stays sharp at 2x

var appCache struct {
	sync.Mutex
	lang  string
	at    time.Time
	list  []apps.Entry
	icons map[string]string // id → file
}

// InstalledApps lists the desktop menu's applications, named in lang.
func (a *App) InstalledApps(lang string) []apps.Entry {
	scanOptions := apps.DefaultOptions(lang)
	theme := a.readSetting(interfaceNamespace, "icon-theme")
	if theme == "" {
		theme = apps.ThemeName()
	}
	scanOptions.Icons = apps.NewIconTheme(theme, iconSize, scanOptions.DataDirs)
	entries := apps.Scan(scanOptions)
	appCache.Lock()
	defer appCache.Unlock()
	for i := range entries {
		entries[i].Icon = registerIconURL(entries[i].IconPath)
	}
	appCache.lang, appCache.at, appCache.list = lang, time.Now(), entries
	return entries
}

// RunningApps lists the user's processes under the names App Sync sees,
// with the menu entry each belongs to.
func (a *App) RunningApps(lang string) []apps.Process {
	appCache.Lock()
	entries, isFresh := appCache.list, appCache.lang == lang && time.Since(appCache.at) < time.Minute
	appCache.Unlock()
	if !isFresh {
		entries = a.InstalledApps(lang)
	}
	return apps.Processes("/proc", os.Getuid(), entries)
}

// registerIconURL registers an icon file; appCache must be locked.
func registerIconURL(path string) string {
	if path == "" {
		return ""
	}
	hasher := fnv.New64a()
	hasher.Write([]byte(path))
	id := fmt.Sprintf("%016x", hasher.Sum64())
	if appCache.icons == nil {
		appCache.icons = map[string]string{}
	}
	appCache.icons[id] = path
	return "/appicon/" + id
}

// appIconMiddleware serves the icons registered by the scans, and only them.
func appIconMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, ok := strings.CutPrefix(r.URL.Path, "/appicon/")
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		appCache.Lock()
		path := appCache.icons[id]
		appCache.Unlock()
		imageType := ""
		if path != "" {
			imageType = apps.ImageType(path)
		}
		content, err := os.ReadFile(path)
		if imageType == "" || err != nil || len(content) > 4<<20 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", imageType)
		w.Header().Set("Cache-Control", "max-age=3600")
		_, _ = w.Write(content)
	})
}

var _ assetserver.Middleware = appIconMiddleware
