#!/bin/sh
# Removes acerctl, however it was installed: the RPM/.deb packages (dnf,
# rpm-ostree, apt) and everything the install scripts put on the system
# (install-modules.sh, install-daemon.sh, install-gui.sh), including the
# installs made before the renames: nitrosense (nitrosensed, nitrosense-cli,
# org.nitrosense.*) and nitroctl (nitrod, nitroctl, nitro-tray, io.github.fnndk.Nitrod1).
#   sudo sh packaging/uninstall.sh           # keeps the state and the user settings
#   sudo sh packaging/uninstall.sh --purge   # also /var/lib/acerd, ~/.config/acerctl,
#                                            # the app data and /etc/modprobe.d/acerctl.conf
#   sudo sh packaging/uninstall.sh --scripts # only the script installs, packages and loaded
#                                            # modules stay (the README's install blocks run it)
#   sudo sh packaging/uninstall.sh --old     # only the installs from before the renames
#                                            # (install-daemon.sh and install-gui.sh run it)
set -eu

MODE=all SHOULD_PURGE=
for option in "$@"; do
  case $option in
    --purge) SHOULD_PURGE=1 ;;
    --scripts) MODE=scripts ;;
    --old) MODE=old ;;
    *) echo "usage: $0 [--purge | --scripts | --old]"; exit 2 ;;
  esac
done
[ "$MODE" != all ] && [ -n "$SHOULD_PURGE" ] && { echo "--$MODE keeps the state: use it without --purge"; exit 2; }
# require_host_root: these scripts change the system, so they need root on the host;
# sudo inside a toolbox/distrobox container only reaches the container.
require_host_root() {
  if [ -e /run/.containerenv ] || [ -e /.dockerenv ]; then
    echo "this shell is inside a container: run it on the host (distrobox-host-exec sudo sh $0 ...)"; exit 1
  fi
  [ "$(id -u)" -eq 0 ] || { echo "run as root (sudo sh $0 ...)"; exit 1; }
}

require_host_root

# APPS, IDS and STATE are lists: word splitting is intended where they are expanded.
APPS="nitro-control-center predator-control-center acer-control-center"
IDS="io.github.fnndk.NitroControlCenter io.github.fnndk.PredatorControlCenter io.github.fnndk.AcerControlCenter"
has_changed= should_update_hwdb=

remove_path() {
  for path in "$@"; do
    if [ -e "$path" ] || [ -L "$path" ]; then
      rm -rf -- "$path"
      echo "removed $path"
      has_changed=1
    fi
  done
}

# drop_unit NAME [keep] stops, disables and removes a unit the scripts put in
# /etc/systemd/system; with keep it is not stopped (its ExecStop stays unrun).
drop_unit() {
  unit=$1.service
  if [ -e "/etc/systemd/system/$unit" ]; then
    if [ "${2:-}" = keep ]; then
      systemctl disable "$unit" 2>/dev/null || true
    else
      systemctl disable --now "$unit" 2>/dev/null || true
    fi
    remove_path "/etc/systemd/system/$unit"
  fi
  # enable links left behind when the unit file went first (an interrupted install)
  for dangling_link in /etc/systemd/system/*.wants/"$unit"; do
    if [ -L "$dangling_link" ] && [ ! -e "$dangling_link" ]; then remove_path "$dangling_link"; fi
  done
}

# stop_executables DIR NAME...: ends the processes running DIR/NAME, also once the file
# is gone (on Silverblue /usr/local/bin resolves to /var/usrlocal/bin)
stop_executables() {
  directory=$1; shift
  real_directory=$(readlink -f "$directory")
  for exe_link in /proc/[0-9]*/exe; do
    target=$(readlink "$exe_link" 2>/dev/null) || continue
    target=${target% (deleted)}
    for name in "$@"; do
      if [ "$target" = "$directory/$name" ] || [ "$target" = "$real_directory/$name" ]; then
        pid=${exe_link#/proc/}
        kill "${pid%/exe}" 2>/dev/null || true
      fi
    done
  done
}

# list_homes: the home directories of the regular users, for the per-user settings
list_homes() {
  getent passwd | awk -F: '$3 >= 1000 && $3 < 65534 && $6 != "/" { print $6 }' | sort -u
}

# Installs from before the renames. /var/lib/nitrod and ~/.config/nitroctl stay:
# the install scripts move them to the new names, --purge removes them.
stop_executables /usr/local/bin nitro-tray
drop_unit nitrosensed
drop_unit nitrod
remove_path /usr/local/bin/nitrosensed /usr/local/bin/nitrosense-cli \
  /usr/local/bin/nitrod /usr/local/bin/nitroctl /usr/local/bin/nitro-tray \
  /etc/dbus-1/system.d/org.nitrosense.Daemon1.conf /etc/dbus-1/system.d/io.github.fnndk.Nitrod1.conf \
  /usr/local/share/polkit-1/actions/org.nitrosense.daemon.policy \
  /usr/local/share/polkit-1/actions/io.github.fnndk.nitrod.policy \
  /etc/xdg/autostart/io.github.fnndk.NitroTray.desktop

if [ "$MODE" != old ]; then
  stop_executables /usr/local/bin acer-tray $APPS
  drop_unit acerd
  # Stopping acer-wmi-modules unloads the modules. --scripts runs before the
  # packages go in, so the loaded ones stay until the packaged ones take over.
  if [ "$MODE" = scripts ]; then
    drop_unit acer-wmi-modules keep
  else
    drop_unit acer-wmi-modules
  fi
  remove_path /usr/local/bin/acerd /usr/local/bin/acerctl /usr/local/bin/acer-tray \
    /etc/dbus-1/system.d/io.github.fnndk.Acerd1.conf \
    /usr/local/share/dbus-1/system-services/io.github.fnndk.Acerd1.service \
    /usr/local/share/polkit-1/actions/io.github.fnndk.acerd.policy \
    /etc/xdg/autostart/io.github.fnndk.AcerTray.desktop /var/lib/acer-wmi-modules
  if [ -e /etc/udev/hwdb.d/61-acerctl-keyboard.hwdb ]; then
    remove_path /etc/udev/hwdb.d/61-acerctl-keyboard.hwdb
    should_update_hwdb=1
  fi
  for app in $APPS; do remove_path "/usr/local/bin/$app"; done
  for id in $IDS; do
    remove_path "/usr/local/share/applications/$id.desktop" "/usr/local/share/icons/hicolor/scalable/apps/$id.svg"
  done
  if command -v semanage >/dev/null 2>&1 &&
    semanage fcontext -l 2>/dev/null | grep -q '^/var/lib/acer-wmi-modules(/\.\*)?'; then
    semanage fcontext -d '/var/lib/acer-wmi-modules(/.*)?' && echo "removed the SELinux label of /var/lib/acer-wmi-modules"
  fi
fi

if [ -n "$has_changed" ]; then
  systemctl daemon-reload
  systemctl reload dbus.service 2>/dev/null || systemctl reload dbus-broker.service 2>/dev/null || true
  command -v update-desktop-database >/dev/null 2>&1 && update-desktop-database -q /usr/local/share/applications || true
fi
if [ -n "$should_update_hwdb" ]; then
  systemd-hwdb update
  udevadm trigger --subsystem-match=input --action=change
fi
[ "$MODE" = old ] && exit 0
[ "$MODE" = scripts ] && { echo "script install removed"; exit 0; }

# Packages: their own package manager removes them (and their scriptlets stop
# and disable acerd). The akmods-built kmod-acerctl-<kernel> RPMs go too.
# rpm_packages and deb_packages are lists: word splitting is intended where they are expanded.
rpm_packages= deb_packages= should_reboot=
for package in acerctl acerctl-tray $APPS akmod-acerctl acerctl-kmod-common acerctl-dkms; do
  if command -v rpm >/dev/null 2>&1 && rpm -q "$package" >/dev/null 2>&1; then
    rpm_packages="$rpm_packages $package"
  elif command -v dpkg-query >/dev/null 2>&1 &&
    dpkg-query -W -f '${Status}' "$package" 2>/dev/null | grep -q 'install ok installed'; then
    deb_packages="$deb_packages $package"
  fi
done
if [ -n "$rpm_packages" ] && [ -e /run/ostree-booted ]; then
  # Silverblue, Kinoite, Bluefin: gone from the next deployment; until the reboot
  # the packaged copies would keep running, so they stop now.
  # shellcheck disable=SC2086
  rpm-ostree uninstall --idempotent $rpm_packages
  systemctl disable --now acerd.service 2>/dev/null || true
  stop_executables /usr/bin acer-tray $APPS
  should_reboot=1
elif [ -n "$rpm_packages" ]; then
  rpm_packages="$rpm_packages $(rpm -qa --qf '%{NAME} ' 'kmod-acerctl*')"
  # shellcheck disable=SC2086
  dnf remove $rpm_packages || { echo "the packages were not removed; run it again to remove them"; exit 1; }
  stop_executables /usr/bin acer-tray $APPS
fi
if [ -n "$deb_packages" ]; then
  # purge also drops the packages' state (/var/lib/acerd), as --purge does
  apt_action=remove; [ -n "$SHOULD_PURGE" ] && apt_action=purge
  # shellcheck disable=SC2086
  apt-get "$apt_action" $deb_packages || { echo "the packages were not removed; run it again to remove them"; exit 1; }
  stop_executables /usr/bin acer-tray $APPS
fi

for module in acer_wmi_extras acer_wmi_battery; do
  if [ -d "/sys/module/$module" ]; then rmmod "$module" && echo "unloaded $module" || echo "could not unload $module (gone after a reboot)"; fi
done

STATE="/var/lib/acerd /var/lib/nitrod /var/lib/nitrosense /etc/modprobe.d/acerctl.conf"
list_user_files() {
  for home_dir in $(list_homes); do
    for config_path in "$home_dir/.config/acerctl" "$home_dir/.config/nitroctl"; do echo "$config_path"; done
    for id in $IDS; do echo "$home_dir/.config/autostart/$id.desktop"; done
    for app in $APPS; do echo "$home_dir/.cache/$app"; echo "$home_dir/.local/share/$app"; done
  done
}

echo
if [ -n "$SHOULD_PURGE" ]; then
  if [ -e /etc/modprobe.d/acerctl.conf ]; then echo "acer_wmi keeps the options of acerctl.conf until the next reboot"; fi
  for state_path in $STATE $(list_user_files); do remove_path "$state_path"; done
else
  for state_path in $STATE $(list_user_files); do
    if [ -e "$state_path" ]; then echo "kept (sudo sh $0 --purge removes it): $state_path"; fi
  done
fi
for modprobe_conf in /etc/modprobe.d/*.conf; do
  if [ "$modprobe_conf" != /etc/modprobe.d/acerctl.conf ] && [ -f "$modprobe_conf" ] && grep -q '^[[:space:]]*options[[:space:]]\+acer_wmi' "$modprobe_conf"; then
    echo "kept (not written by acerctl): acer_wmi options in $modprobe_conf"
  fi
done
if [ -n "$should_reboot" ]; then
  echo "acerctl removed; the packages go with the next reboot (systemctl reboot)"
else
  echo "acerctl removed"
fi
