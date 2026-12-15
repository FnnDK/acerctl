#!/bin/sh
# Builds acerd and acerctl and installs the binaries, D-Bus policy, polkit actions and
# the systemd unit into paths that are writable on Fedora Silverblue
# (/usr/local = /var/usrlocal, /etc). Go lives in the distrobox, root on the
# host, so the two steps run in different places:
#   sh packaging/install-daemon.sh build                        # in the container
#   distrobox-host-exec sudo sh packaging/install-daemon.sh     # on the host
# The default (all) builds when go and the sources are there (not in a release
# binary archive) and otherwise installs the binary already built.
set -eu
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
BIN=/usr/local/bin/acerd
VERSION=$(cd "$ROOT_DIR" && git describe --tags --always --dirty 2>/dev/null || echo 0.1.0-dev)

# require_host_root: these scripts change the system, so they need root on the host;
# sudo inside a toolbox/distrobox container only reaches the container.
require_host_root() {
  if [ -e /run/.containerenv ] || [ -e /.dockerenv ]; then
    echo "this shell is inside a container: run it on the host (distrobox-host-exec sudo sh $0 ...)"; exit 1
  fi
  [ "$(id -u)" -eq 0 ] || { echo "run as root (sudo sh $0 ...)"; exit 1; }
}

build_binaries() {
  echo "building acerd $VERSION"
  (cd "$ROOT_DIR/daemon" && CGO_CFLAGS="-Wno-deprecated-declarations" go build -trimpath -ldflags "-s -w -X main.Version=$VERSION" -o "$ROOT_DIR/daemon/acerd" ./cmd/acerd)
  (cd "$ROOT_DIR/daemon" && go build -trimpath -ldflags "-s -w" -o "$ROOT_DIR/daemon/acerctl" ./cmd/acerctl)
}

# The installs from before the renames (nitrosensed, then nitrod/nitroctl) are
# removed by uninstall.sh --old; their state moves to /var/lib/acerd.
migrate_state() {
  for old in /var/lib/nitrod /var/lib/nitrosense; do
    if [ -d "$old" ] && [ ! -e /var/lib/acerd ]; then
      mv "$old" /var/lib/acerd
      echo "moved $old to /var/lib/acerd"
    fi
  done
}

install_all() {
  require_host_root
  # check before removing anything: an old install must not go without the new one
  for binary in "$ROOT_DIR/daemon/acerd" "$ROOT_DIR/daemon/acerctl"; do
    [ -x "$binary" ] || { echo "no $binary: run 'sh packaging/install-daemon.sh build' first"; exit 1; }
  done
  sh "$ROOT_DIR/packaging/uninstall.sh" --old
  migrate_state
  install -D -m 0755 "$ROOT_DIR/daemon/acerd" "$BIN"
  install -D -m 0755 "$ROOT_DIR/daemon/acerctl" /usr/local/bin/acerctl
  install -D -m 0644 "$ROOT_DIR/packaging/io.github.fnndk.Acerd1.conf" /etc/dbus-1/system.d/io.github.fnndk.Acerd1.conf
  install -D -m 0644 "$ROOT_DIR/packaging/io.github.fnndk.Acerd1.service" /usr/local/share/dbus-1/system-services/io.github.fnndk.Acerd1.service
  install -D -m 0644 "$ROOT_DIR/packaging/io.github.fnndk.acerd.policy" /usr/local/share/polkit-1/actions/io.github.fnndk.acerd.policy
  install -D -m 0644 "$ROOT_DIR/packaging/acerd.service" /etc/systemd/system/acerd.service
  install -D -m 0644 "$ROOT_DIR/packaging/61-acerctl-keyboard.hwdb" /etc/udev/hwdb.d/61-acerctl-keyboard.hwdb
  if command -v restorecon >/dev/null 2>&1; then
    restorecon -v "$BIN" /usr/local/bin/acerctl /etc/dbus-1/system.d/io.github.fnndk.Acerd1.conf \
      /usr/local/share/dbus-1/system-services/io.github.fnndk.Acerd1.service \
      /usr/local/share/polkit-1/actions/io.github.fnndk.acerd.policy /etc/systemd/system/acerd.service \
      /etc/udev/hwdb.d/61-acerctl-keyboard.hwdb || true
  fi
  # Sense key mapping for models systemd's hwdb does not list yet (acerd probes
  # the keymap at startup, so this goes before the restart below).
  systemd-hwdb update
  udevadm trigger --subsystem-match=input --action=change
  udevadm settle --timeout=5 || true
  systemctl daemon-reload
  # polkitd only watches action directories that existed when it started;
  # a restart makes it read /usr/local/share/polkit-1/actions.
  systemctl try-restart polkit.service
  systemctl reload dbus.service 2>/dev/null || systemctl reload dbus-broker.service 2>/dev/null || true
  systemctl enable acerd.service
  systemctl restart acerd.service
  sleep 1
  systemctl --no-pager --lines=5 status acerd.service || true
  echo
  echo "check: acerctl status"
}

case "${1:-all}" in
  build) build_binaries ;;
  install) install_all ;;
  all)
    if command -v go >/dev/null 2>&1 && [ -f "$ROOT_DIR/daemon/go.mod" ]; then
      build_binaries
    elif [ -x "$ROOT_DIR/daemon/acerd" ]; then
      echo "go not found here; installing the binary built earlier ($("$ROOT_DIR/daemon/acerd" --version))"
    else
      echo "go not found and no daemon/acerd: run 'sh packaging/install-daemon.sh build' in the container first"; exit 1
    fi
    install_all ;;
  *) echo "usage: $0 [build|install|all]"; exit 2 ;;
esac
