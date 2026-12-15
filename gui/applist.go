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
	o := apps.DefaultOptions(lang)
	theme := a.setting(ifNamespace, "icon-theme")
	if theme == "" {
		theme = apps.ThemeName()
	}
	o.Icons = apps.NewIconTheme(theme, iconSize, o.DataDirs)
	list := apps.Scan(o)
	appCache.Lock()
	defer appCache.Unlock()
	for i := range list {
		list[i].Icon = iconURL(list[i].IconPath)
	}
	appCache.lang, appCache.at, appCache.list = lang, time.Now(), list
	return list
}

// RunningApps lists the user's processes under the names App Sync sees,
// with the menu entry each belongs to.
func (a *App) RunningApps(lang string) []apps.Process {
	appCache.Lock()
	list, fresh := appCache.list, appCache.lang == lang && time.Since(appCache.at) < time.Minute
	appCache.Unlock()
	if !fresh {
		list = a.InstalledApps(lang)
	}
	return apps.Processes("/proc", os.Getuid(), list)
}

// iconURL registers an icon file; appCache must be locked.
func iconURL(path string) string {
	if path == "" {
		return ""
	}
	h := fnv.New64a()
	h.Write([]byte(path))
	id := fmt.Sprintf("%016x", h.Sum64())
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
		typ := ""
		if path != "" {
			typ = apps.ImageType(path)
		}
		b, err := os.ReadFile(path)
		if typ == "" || err != nil || len(b) > 4<<20 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", typ)
		w.Header().Set("Cache-Control", "max-age=3600")
		_, _ = w.Write(b)
	})
}

var _ assetserver.Middleware = appIconMiddleware
