#!/bin/sh
# Builds the GUI (Go + Wails) and the session agent (acer-tray: tray icon and
# Sense key) and installs them with the desktop entry, icon and agent autostart
# (/usr/local and /etc, writable on Fedora Silverblue).
# The same build ships in three flavors (branding only; capabilities still
# come from the firmware, see daemon/flavor): nitro-control-center (red [N])
# on Nitro, predator-control-center (blue-grey [P]) on Predator and
# acer-control-center (green [a]) on the other lines. FLAVOR=nitro|predator|acer
# overrides the choice.
# Node, Wails and the WebKitGTK headers live in the distrobox; installing needs
# root on the host, which only has to provide the webkit2gtk-4.1 runtime:
#   sh packaging/install-gui.sh build                         # in the container
#   distrobox-host-exec sudo sh packaging/install-gui.sh      # on the host
#   distrobox-host-exec sudo sh packaging/install-gui.sh uninstall
# (packaging/uninstall.sh removes the whole install, daemon and modules too)
set -eu
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
BUILT_APP="$ROOT_DIR/gui/build/bin/nitro-control-center"
BUILT_TRAY="$ROOT_DIR/daemon/acer-tray"
WAILS=$(command -v wails || echo "$HOME/go/bin/wails")
AUTOSTART=/etc/xdg/autostart/io.github.fnndk.AcerTray.desktop

# require_host_root: these scripts change the system, so they need root on the host;
# sudo inside a toolbox/distrobox container only reaches the container.
require_host_root() {
  if [ -e /run/.containerenv ] || [ -e /.dockerenv ]; then
    echo "this shell is inside a container: run it on the host (distrobox-host-exec sudo sh $0 ...)"; exit 1
  fi
  [ "$(id -u)" -eq 0 ] || { echo "run as root (sudo sh $0 ...)"; exit 1; }
}

build_app_and_tray() {
  echo "building the GUI"
  # Debian/Fedora ship WebKitGTK 4.1 only (libsoup3): Wails needs the webkit2_41 tag.
  (cd "$ROOT_DIR/gui" && "$WAILS" build -tags webkit2_41 -trimpath -ldflags "-s -w" -clean)
  echo "building acer-tray"
  (cd "$ROOT_DIR/daemon" && go build -trimpath -ldflags "-s -w" -o "$BUILT_TRAY" ./cmd/acer-tray)
}

# detect_flavor: by product line (product name in DMI).
detect_flavor() {
  case "${FLAVOR:-}" in
    nitro|predator|acer) echo "$FLAVOR"; return ;;
    "") ;;
    *) echo "FLAVOR must be nitro, predator or acer" >&2; exit 2 ;;
  esac
  case "$(cat /sys/class/dmi/id/product_name 2>/dev/null)" in
    Nitro*) echo nitro ;;
    Predator*) echo predator ;;
    *) echo acer ;;
  esac
}

# set_flavor sets app_executable, app_id (desktop file/icon), app_name and icon_file.
set_flavor() {
  case "$1" in
    nitro) app_executable=nitro-control-center app_id=io.github.fnndk.NitroControlCenter app_name="Nitro Control Center" icon_file=n-icon-cut.svg ;;
    predator) app_executable=predator-control-center app_id=io.github.fnndk.PredatorControlCenter app_name="Predator Control Center" icon_file=p-icon-cut.svg ;;
    acer) app_executable=acer-control-center app_id=io.github.fnndk.AcerControlCenter app_name="Acer Control Center" icon_file=a-icon-cut.svg ;;
  esac
}

remove_flavor() {
  set_flavor "$1"
  rm -fv "/usr/local/bin/$app_executable" "/usr/local/share/applications/$app_id.desktop" "/usr/local/share/icons/hicolor/scalable/apps/$app_id.svg"
}

# Before the rename to acerctl the tray agent was nitro-tray and the user
# settings lived in ~/.config/nitroctl: remove the old agent, move the settings.
migrate_nitro_tray() {
  pkill -x nitro-tray 2>/dev/null || true
  rm -fv /usr/local/bin/nitro-tray /etc/xdg/autostart/io.github.fnndk.NitroTray.desktop
  for config_dir in /home/*/.config/nitroctl /var/home/*/.config/nitroctl; do
    if [ -d "$config_dir" ] && [ ! -e "${config_dir%/nitroctl}/acerctl" ]; then
      mv -v "$config_dir" "${config_dir%/nitroctl}/acerctl"
    fi
  done
}

install_all() {
  require_host_root
  for binary in "$BUILT_APP" "$BUILT_TRAY"; do
    [ -x "$binary" ] || { echo "no $binary: run 'sh packaging/install-gui.sh build' in the container first"; exit 1; }
  done
  migrate_nitro_tray
  chosen_flavor=$(detect_flavor)
  # one flavor per machine: the tray and the Sense key open whichever is installed
  for other in nitro predator acer; do
    [ "$other" = "$chosen_flavor" ] || remove_flavor "$other"
  done
  set_flavor "$chosen_flavor"
  install -D -m 0755 "$BUILT_APP" "/usr/local/bin/$app_executable"
  install -D -m 0755 "$BUILT_TRAY" /usr/local/bin/acer-tray
  tmp=$(mktemp)
  sed -e "s/^Name=.*/Name=$app_name (tray)/" -e "s/^Icon=.*/Icon=$app_id/" "$ROOT_DIR/packaging/io.github.fnndk.AcerTray.desktop" > "$tmp"
  install -D -m 0644 "$tmp" "$AUTOSTART"
  rm -f "$tmp"
  # icon before the desktop entry: GNOME Shell resolves the icon as soon as the
  # entry appears and keeps a miss until the entry changes again
  install -D -m 0644 "$ROOT_DIR/assets/logo/$icon_file" "/usr/local/share/icons/hicolor/scalable/apps/$app_id.svg"
  install -D -m 0644 "$ROOT_DIR/packaging/$app_id.desktop" "/usr/local/share/applications/$app_id.desktop"
  if command -v restorecon >/dev/null 2>&1; then
    restorecon -R "/usr/local/bin/$app_executable" /usr/local/bin/acer-tray /usr/local/share/applications \
      /usr/local/share/icons "$AUTOSTART" || true
  fi
  command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/local/share/applications || true
  echo "installed: $app_executable (launcher: $app_name, flavor $chosen_flavor) and acer-tray (starts at login;"
  echo "opening the app starts it now; a running agent keeps its old flavor until it restarts;"
  echo "GNOME shows the icon with the AppIndicator extension)"
}

uninstall() {
  require_host_root
  pkill -x acer-tray 2>/dev/null || true
  remove_flavor nitro
  remove_flavor predator
  remove_flavor acer
  rm -fv /usr/local/bin/acer-tray "$AUTOSTART"
  command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/local/share/applications || true
  # These belong to the user (Settings → Start with the session; tray and key settings).
  for user_path in /home/*/.config/autostart/io.github.fnndk.*ControlCenter.desktop /var/home/*/.config/autostart/io.github.fnndk.*ControlCenter.desktop \
    /home/*/.config/acerctl /var/home/*/.config/acerctl; do
    if [ -e "$user_path" ]; then echo "left in place (user setting): $user_path"; fi
  done
  echo "removed the app and acer-tray"
}

case "${1:-install}" in
  build) build_app_and_tray ;;
  install) install_all ;;
  uninstall) uninstall ;;
  *) echo "usage: $0 [build|install|uninstall]"; exit 2 ;;
esac
