#!/bin/sh
# Continuous integration, the same steps here and in .github/workflows/:
#   sh tools/ci.sh              code, modules, release (HEAD), debs (Debian 13, Ubuntu 24.04),
#                               RPMs and the model matrix
#   sh tools/ci.sh full         the same with every Debian/Ubuntu image
#   sh tools/ci.sh STEP [args]  one step:
#     code                  gofmt, vet and tests; frontend type check and build; app build; sh -n
#     modules [target...]   tools/modules-matrix.sh, code warnings fail
#     release               tools/release.sh of HEAD as 0.0.0~ci into .ci/dist
#     debs [image...]       tools/debs-install-test.sh on .ci/dist
#     rpms                  tools/build-rpms.sh on .ci/dist
#     updater               the in-app updater finds every package in .ci/dist, and knows each one
#     models [image...]     tools/models-test.sh on .ci/dist: the known models (fixtures) on the
#                           packages installed in Fedora 44 and Ubuntu 24.04
# Needs go, node/npm, wails and libwebkit2gtk-4.1-dev, plus podman or docker
# (from a distrobox, the host's podman). The release build archives HEAD:
# uncommitted changes are not in it.
set -eu
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
cd "$ROOT_DIR"
VERSION=0.0.0~ci
DIST="$ROOT_DIR/.ci/dist"
print_step() { printf '\n== %s\n' "$*"; }

run_code() {
  print_step "code"
  (cd daemon && { test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; }; } && go vet ./... && go test ./...)
  (cd gui/frontend && npm ci --no-audit --no-fund --loglevel=error && npm run build >/dev/null)
  (cd gui && { test -z "$(gofmt -l .)" || { gofmt -l .; exit 1; }; } &&
    CGO_CFLAGS=-Wno-deprecated-declarations go vet -tags desktop,production,webkit2_41 ./... &&
    go test ./internal/... &&
    CGO_CFLAGS=-Wno-deprecated-declarations go build -tags desktop,production,webkit2_41 -o /dev/null .)
  # Only acerd may link go-nvml: it leaves the nvml* symbols undefined, so acerd
  # is built with -z lazy, and the other binaries with the distribution's flags
  # (-z now on Fedora) would not start (see %build in packaging/rpm/acerctl.spec).
  (cd daemon && for cmd in acerctl acer-tray; do
    ! go list -deps "./cmd/$cmd" | grep -q go-nvml || { echo "$cmd links go-nvml"; exit 1; }
  done)
  (cd gui && ! go list -tags desktop,production,webkit2_41 -deps . | grep -q go-nvml || { echo "the app links go-nvml"; exit 1; })
  for script in tools/*.sh packaging/*.sh; do sh -n "$script"; done
  echo "code ok"
}
run_modules() { print_step "modules"; STRICT=1 sh tools/modules-matrix.sh "$@"; }
run_release() {
  print_step "release build of HEAD"
  [ -z "$(git status --porcelain)" ] || echo "note: uncommitted changes are not in this build"
  rm -rf "$DIST"
  DIST="$DIST" sh tools/release.sh HEAD "$VERSION"
}
run_debs() { print_step "debs"; sh tools/debs-install-test.sh "$DIST" "$@"; }
run_rpms() { print_step "rpms"; FORCE_VERSION=1 sh tools/build-rpms.sh "$DIST" "$VERSION"; }
run_models() { print_step "models"; sh tools/models-test.sh "$DIST" "$@"; }
run_updater() {
  print_step "updater"
  (cd daemon && ACERCTL_DIST="$DIST" ACERCTL_DIST_VERSION="$VERSION" go test -count=1 -run TestReleaseHasEveryPackage ./internal/update)
}

case "${1:-all}" in
  all) run_code; run_modules; run_release; run_debs debian:13 ubuntu:24.04; run_rpms; run_updater; run_models ;;
  full) run_code; run_modules; run_release; run_debs; run_rpms; run_updater; run_models ;;
  code|modules|release|debs|rpms|updater|models) step_name=$1; shift; "run_$step_name" "$@" ;;
  *) sed -n '2,17p' "$0"; exit 2 ;;
esac
print_step "ok"
