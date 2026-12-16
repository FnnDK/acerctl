package main

import (
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"

	"github.com/wailsapp/wails/v2/pkg/options/assetserver"

	"acerctl/daemon/flavor"
)

// The app icons are rendered from the SVG sources in assets/logo (needs
// rsvg-convert, from librsvg).
//go:generate rsvg-convert -w 512 -h 512 -o build/appicon.png ../assets/logo/n-icon-cut.svg
//go:generate rsvg-convert -w 512 -h 512 -o build/appicon-a.png ../assets/logo/a-icon-cut.svg
//go:generate rsvg-convert -w 512 -h 512 -o build/appicon-p.png ../assets/logo/p-icon-cut.svg

// brand is this build's flavor: the installed name of the executable decides
// (nitro-, predator- or acer-control-center); ACERCTL_FLAVOR overrides it.
var brand = flavor.Detect()

func appIcon() []byte {
	switch brand.ID {
	case flavor.Acer.ID:
		return iconAcer
	case flavor.Predator.ID:
		return iconPredator
	}
	return iconNitro
}

// flavorMiddleware marks the page before the frontend runs, as
// <html data-flavor="…" data-app-name="…">, so the first paint already has
// the flavor's name, mark and colours (frontend/src/flavor.ts).
func flavorMiddleware(next http.Handler) http.Handler {
	htmlAttributes := fmt.Sprintf(`<html data-flavor="%s" data-app-name="%s"`, brand.ID, html.EscapeString(brand.Name))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/index.html" {
			next.ServeHTTP(w, r)
			return
		}
		r.Header.Del("Accept-Encoding") // keep the page uncompressed to edit it
		recorder := httptest.NewRecorder()
		next.ServeHTTP(recorder, r)
		body := strings.Replace(recorder.Body.String(), "<html", htmlAttributes, 1)
		for headerName, headerValues := range recorder.Header() {
			w.Header()[headerName] = headerValues
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		w.WriteHeader(recorder.Code)
		_, _ = io.WriteString(w, body)
	})
}

var _ assetserver.Middleware = flavorMiddleware
