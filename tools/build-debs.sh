#!/bin/sh
# Builds the Debian/Ubuntu packages from binaries already compiled (the GUI
# needs a newer Go than these distributions ship, so tools/release.sh builds
# them with the official toolchain; they only need glibc >= 2.34):
#   acerctl, acerctl-tray, nitro-/predator-/acer-control-center (amd64) and
#   acerctl-dkms (all), from the templates in packaging/deb/.
# Usage: sh tools/build-debs.sh BIN SRC VERSION OUT
#   BIN: acerd, acerctl, acer-tray and control-center (the app)
#   SRC: a source tree (packaging/, drivers/, assets/, LICENSE)
set -eu
BIN=$1 SRC=$2 VERSION=$3 OUT=$4
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
mkdir -p "$OUT"

# fill_template KEY=VALUE pairs into a template
fill_template() {
  template=$1; shift
  cp "$template" "$WORK/fill"
  for pair in "$@"; do
    key=${pair%%=*} value=${pair#*=}
    sed -i "s|@$key@|$value|g" "$WORK/fill"
  done
  cat "$WORK/fill"
}

# build_package NAME TREE CONTROL [scripts dir]: control file, maintainer scripts, conffiles
build_package() {
  name=$1 tree=$2 control=$3 scripts=${4:-}
  mkdir -p "$tree/DEBIAN"
  size=$(du -sk --exclude=DEBIAN "$tree" | cut -f1)
  shift 3; [ $# -gt 0 ] && shift
  fill_template "$control" VERSION="$VERSION" SIZE="$size" "$@" > "$tree/DEBIAN/control"
  if [ -n "$scripts" ]; then
    for script_name in postinst prerm postrm; do
      [ -f "$scripts/$script_name" ] || continue
      fill_template "$scripts/$script_name" VERSION="$VERSION" > "$tree/DEBIAN/$script_name"
      chmod 0755 "$tree/DEBIAN/$script_name"
    done
  fi
  if [ -d "$tree/etc" ]; then
    (cd "$tree" && find etc -type f | sed 's|^|/|') > "$tree/DEBIAN/conffiles"
  fi
  dpkg-deb --root-owner-group -Zxz --build "$tree" "$OUT/${name}_${VERSION}_$(sed -n 's/^Architecture: //p' "$tree/DEBIAN/control").deb" >/dev/null
  echo "$OUT/${name}_${VERSION}_$(sed -n 's/^Architecture: //p' "$tree/DEBIAN/control").deb"
}

install_copyright() { install -Dm0644 "$SRC/LICENSE" "$1/usr/share/doc/$2/copyright"; }

# acerctl: daemon, CLI, unit, D-Bus, polkit, hwdb
package_root="$WORK/acerctl"
install -Dm0755 "$BIN/acerd" "$package_root/usr/bin/acerd"
install -Dm0755 "$BIN/acerctl" "$package_root/usr/bin/acerctl"
install -Dm0644 "$SRC/packaging/acerd.service" "$package_root/usr/lib/systemd/system/acerd.service"
sed -i 's|/usr/local/bin/|/usr/bin/|' "$package_root/usr/lib/systemd/system/acerd.service"
install -Dm0644 "$SRC/packaging/io.github.fnndk.Acerd1.conf" "$package_root/usr/share/dbus-1/system.d/io.github.fnndk.Acerd1.conf"
install -Dm0644 "$SRC/packaging/io.github.fnndk.Acerd1.service" "$package_root/usr/share/dbus-1/system-services/io.github.fnndk.Acerd1.service"
install -Dm0644 "$SRC/packaging/io.github.fnndk.acerd.policy" "$package_root/usr/share/polkit-1/actions/io.github.fnndk.acerd.policy"
install -Dm0644 "$SRC/packaging/61-acerctl-keyboard.hwdb" "$package_root/usr/lib/udev/hwdb.d/61-acerctl-keyboard.hwdb"
install_copyright "$package_root" acerctl
build_package acerctl "$package_root" "$SRC/packaging/deb/acerctl/control" "$SRC/packaging/deb/acerctl"

# acerctl-tray
package_root="$WORK/acerctl-tray"
install -Dm0755 "$BIN/acer-tray" "$package_root/usr/bin/acer-tray"
install_copyright "$package_root" acerctl-tray
build_package acerctl-tray "$package_root" "$SRC/packaging/deb/acerctl-tray/control"

# the app, one package per flavor: it picks its branding from its file name
for flavor_spec in Nitro:nitro:n:"Acer Nitro laptops":"Nitro (red [N])" \
         Predator:predator:p:"Acer Predator laptops":"Predator (blue-grey [P])" \
         Acer:acer:a:"the other Acer lines (Aspire, Swift...)":"Acer (green [a])"; do
  name=${flavor_spec%%:*}; rest=${flavor_spec#*:}; flavor=${rest%%:*}; rest=${rest#*:}; logo=${rest%%:*}; rest=${rest#*:}
  line=${rest%%:*}; brand=${rest#*:}
  app=$flavor-control-center id=io.github.fnndk.${name}ControlCenter
  others=$(for other_flavor in nitro predator acer; do [ "$other_flavor" = "$flavor" ] || printf '%s-control-center, ' "$other_flavor"; done | sed 's/, $//')
  package_root="$WORK/$app"
  install -Dm0755 "$BIN/control-center" "$package_root/usr/bin/$app"
  install -Dm0644 "$SRC/packaging/$id.desktop" "$package_root/usr/share/applications/$id.desktop"
  install -Dm0644 "$SRC/assets/logo/$logo-icon-cut.svg" "$package_root/usr/share/icons/hicolor/scalable/apps/$id.svg"
  mkdir -p "$package_root/etc/xdg/autostart"
  sed -e "s|^Name=.*|Name=$name Control Center (tray)|" -e "s|^Icon=.*|Icon=$id|" -e 's|/usr/local/bin/|/usr/bin/|' \
    "$SRC/packaging/io.github.fnndk.AcerTray.desktop" > "$package_root/etc/xdg/autostart/$id.Tray.desktop"
  install_copyright "$package_root" "$app"
  build_package "$app" "$package_root" "$SRC/packaging/deb/app/control" "" APP="$app" NAME="$name Control Center" \
    LINE="$line" BRAND="$brand" OTHERS="$others"
done

# acerctl-dkms: module sources where dh_dkms puts them
package_root="$WORK/acerctl-dkms"
for module in acer-wmi-extras acer-wmi-battery; do
  mkdir -p "$package_root/usr/src/acerctl-$VERSION/$module"
  install -m0644 "$SRC/drivers/$module/$module.c" "$SRC/drivers/$module/Makefile" "$package_root/usr/src/acerctl-$VERSION/$module/"
done
fill_template "$SRC/packaging/deb/acerctl-dkms/dkms.conf" VERSION="$VERSION" > "$package_root/usr/src/acerctl-$VERSION/dkms.conf"
install -m0644 "$SRC/packaging/deb/acerctl-dkms/Kbuild" "$package_root/usr/src/acerctl-$VERSION/"
# acer-wmi-battery loads by its WMI alias; acer-wmi-extras has none
install -dm0755 "$package_root/usr/lib/modules-load.d"
echo acer_wmi_extras > "$package_root/usr/lib/modules-load.d/acerctl.conf"
install -Dm0644 "$SRC/drivers/LICENSE" "$package_root/usr/share/doc/acerctl-dkms/copyright"
build_package acerctl-dkms "$package_root" "$SRC/packaging/deb/acerctl-dkms/control" "$SRC/packaging/deb/acerctl-dkms"
