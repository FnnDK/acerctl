#!/bin/sh
# Builds the Fedora RPMs (packaging/rpm/acerctl.spec and the akmod) from the
# source archive of tools/release.sh, in a throwaway Fedora container, and
# copies them with their SRPMs into DIST.
#   sh tools/build-rpms.sh DIST VERSION
# The specs must carry VERSION; FORCE_VERSION=1 (tools/ci.sh, untagged
# commits) puts it in copies of them instead. Needs podman or docker (from a
# distrobox, the host's podman); CONTAINER overrides, FEDORA picks the release.
set -eu
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
DIST=$(cd "$1" && pwd) VERSION=$2
FEDORA=${FEDORA:-44}
# $CONTAINER may be a command with arguments, so it is expanded unquoted on purpose.
if [ -z "${CONTAINER:-}" ]; then
  if command -v podman >/dev/null 2>&1; then CONTAINER=podman
  elif command -v docker >/dev/null 2>&1; then CONTAINER=docker
  elif command -v distrobox-host-exec >/dev/null 2>&1; then CONTAINER="distrobox-host-exec podman"
  else echo "needs podman or docker"; exit 1; fi
fi
case $VERSION in *-*) echo "RPM versions cannot contain '-' ($VERSION)"; exit 1 ;; esac
[ -f "$DIST/acerctl-$VERSION.tar.gz" ] || { echo "no $DIST/acerctl-$VERSION.tar.gz (tools/release.sh first)"; exit 1; }

WORK_DIR="$ROOT_DIR/.ci/rpm"
rm -rf "$WORK_DIR"
mkdir -p "$WORK_DIR/SOURCES" "$WORK_DIR/SPECS"
cp "$DIST/acerctl-$VERSION.tar.gz" "$WORK_DIR/SOURCES/"
for spec in "$ROOT_DIR"/packaging/rpm/*.spec; do
  if ! grep -q "^Version: *$VERSION$" "$spec"; then
    [ "${FORCE_VERSION:-0}" = 1 ] || { echo "$spec: Version is not $VERSION"; exit 1; }
  fi
  sed "s/^Version:.*/Version:        $VERSION/" "$spec" > "$WORK_DIR/SPECS/${spec##*/}"
done

echo "== RPMs in fedora:$FEDORA (log: $WORK_DIR/build.log)"
$CONTAINER run --rm -v "$WORK_DIR:/work:z" "registry.fedoraproject.org/fedora:$FEDORA" sh -c '
  set -e
  dnf -y -q install rpm-build dnf-plugins-core kmodtool
  dnf -y -q builddep /work/SPECS/acerctl.spec
  rpmbuild -ba --define "_topdir /work" /work/SPECS/acerctl.spec
  rpmbuild -ba --define "_topdir /work" /work/SPECS/acerctl-kmod.spec' > "$WORK_DIR/build.log" 2>&1 \
  || { tail -20 "$WORK_DIR/build.log"; exit 1; }
# everything but the empty kmod-acerctl metapackage
find "$WORK_DIR/RPMS" "$WORK_DIR/SRPMS" -name '*.rpm' ! -name 'kmod-acerctl-*' -exec cp {} "$DIST/" \; -print | sed 's|.*/|  |'
