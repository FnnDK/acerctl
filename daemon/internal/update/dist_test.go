package update

import (
	"os"
	"strings"
	"testing"
)

// TestReleaseHasEveryPackage checks a built release directory, set with
// ACERCTL_DIST and ACERCTL_DIST_VERSION by tools/ci.sh (updater) and the
// release workflow, against what the updater knows: one file per package it
// may update, and no package it does not know of. A release that fails here
// would be refused by Apply on some installs, or would leave a new package
// out of every update (install.sh and this package must change together).
func TestReleaseHasEveryPackage(t *testing.T) {
	dir, version := os.Getenv("ACERCTL_DIST"), os.Getenv("ACERCTL_DIST_VERSION")
	if dir == "" || version == "" {
		t.Skip("ACERCTL_DIST and ACERCTL_DIST_VERSION not set (a built release)")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string]string{}
	for _, entry := range entries {
		sums[entry.Name()] = ""
	}
	for _, install := range []Install{{Manager: DNF, Packages: rpmNames}, {Manager: APT, Packages: debNames}} {
		if _, err := Files(install, version, sums); err != nil {
			t.Errorf("%s: %v", install.Manager, err)
		}
	}
	for name := range sums {
		manager, known := DNF, rpmNames
		switch {
		case strings.HasSuffix(name, ".src.rpm"):
			continue
		case strings.HasSuffix(name, ".deb"):
			manager, known = APT, debNames
		case !strings.HasSuffix(name, ".rpm"):
			continue
		}
		ok := false
		for _, packageName := range known {
			ok = ok || isReleaseFile(manager, packageName, version, name)
		}
		if !ok {
			t.Errorf("%s: a package the updater does not know (rpmNames/debNames in install.go)", name)
		}
	}
}
