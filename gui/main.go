// nitro-control-center / acer-control-center is the desktop app of acerctl
// (one code, two flavors: see flavor.go and daemon/flavor): a window over the
// acerd D-Bus API (docs/api-dbus.md), with the same rules and errors as the
// CLI. It holds no hardware logic of its own.
package main

import (
	"embed"
	"flag"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/linux"
)

//go:embed all:frontend/dist
var assets embed.FS

//go:embed build/appicon.png
var iconNitro []byte

//go:embed build/appicon-a.png
var iconAcer []byte

//go:embed build/appicon-p.png
var iconPredator []byte

// winMargin is the transparent border around the page where the frontend
// draws the window shadow (--win-margin in style.css); window sizes include
// it. Only with client-side decorations.
const windowMargin = 18

func main() {
	// ACERCTL_SESSION=1 does the same as --session under `wails dev`, whose
	// own flag parser rejects unknown flags.
	isSession := flag.Bool("session", os.Getenv("ACERCTL_SESSION") == "1", "talk to a daemon on the session bus (development)")
	isMinimized := flag.Bool("minimized", false, "start minimized (autostart)")
	flag.Parse()

	hasClientDecorations := shouldUseClientDecorations()
	app := NewApp(*isSession, hasClientDecorations)
	margin := 0
	backgroundColour := &options.RGBA{R: 0x0f, G: 0x0d, B: 0x11, A: 255} // --bg in style.css
	if hasClientDecorations {
		margin = windowMargin
		// Transparent behind the page so the frontend can round the corners.
		backgroundColour = &options.RGBA{R: 0, G: 0, B: 0, A: 0}
	}
	startState := options.Normal
	if *isMinimized {
		startState = options.Minimised
	}
	// Single instance, except for development (--session), so a dev build can
	// run next to the installed app.
	var singleInstanceLock *options.SingleInstanceLock
	if !*isSession {
		singleInstanceLock = &options.SingleInstanceLock{UniqueId: brand.AppID, OnSecondInstanceLaunch: app.secondInstance}
	}
	err := wails.Run(&options.App{
		Title:              brand.Name,
		Width:              1320 + 2*margin,
		Height:             780 + 2*margin,
		MinWidth:           960 + 2*margin,
		MinHeight:          640 + 2*margin,
		WindowStartState:   startState,
		Frameless:          hasClientDecorations, // title bar drawn by the frontend (titlebar.go)
		AssetServer:        &assetserver.Options{Assets: assets, Middleware: assetserver.ChainMiddleware(flavorMiddleware, appIconMiddleware)},
		BackgroundColour:   backgroundColour,
		OnStartup:          app.startup,
		OnShutdown:         app.shutdown,
		SingleInstanceLock: singleInstanceLock,
		Linux: &linux.Options{
			Icon:                appIcon(),
			WindowIsTranslucent: hasClientDecorations,
			ProgramName:         brand.AppID, // Wayland app_id = .desktop file name
			WebviewGpuPolicy:    linux.WebviewGpuPolicyOnDemand,
		},
		Bind: []interface{}{app},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, brand.Binary+":", err)
		os.Exit(1)
	}
}
