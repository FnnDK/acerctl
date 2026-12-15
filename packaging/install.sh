#!/bin/sh
# Installs acerctl from the release packages with the system's package manager:
# the daemon and CLI, the kernel modules (akmod on Fedora, DKMS on Debian/Ubuntu,
# with the kernel headers DKMS needs) and, unless --no-gui, the tray and the
# app of the laptop's product line.
#   sudo sh install.sh              # product line from the laptop's DMI product name
#   sudo sh install.sh --nitro      # or --acer, --predator
#   sudo sh install.sh --no-gui     # daemon, CLI and modules only
#   sh install.sh -n [...]          # dry run: download and check, print what it would run
# Running it again upgrades: it replaces an earlier version and an install made
# with the scripts, the app of another product line too, and with --no-gui it
# removes an installed app and tray (they require the same acerctl version).
# Fedora 44 or newer (dnf; rpm-ostree on Silverblue, Kinoite, Bluefin), Debian 13
# or newer and Ubuntu 24.04 or newer (apt), x86_64.
set -eu

# the release it installs, bumped with the specs (the release workflow checks it)
VERSION=0.1.11
REPO=https://github.com/FnnDK/acerctl
UNINSTALL_URL=https://raw.githubusercontent.com/FnnDK/acerctl/main/packaging/uninstall.sh
# APPS is a list: word splitting is intended where it is expanded.
APPS="acer-control-center nitro-control-center predator-control-center"

print_usage() {
  echo "usage: sudo sh $0 [--acer | --nitro | --predator | --no-gui] [-n | --dry-run]"
}

LINE= SHOULD_INSTALL_GUI=1 IS_DRY_RUN=
for option in "$@"; do
  case $option in
    --acer|--nitro|--predator) LINE=${option#--} ;;
    --no-gui) SHOULD_INSTALL_GUI= ;;
    -n|--dry-run) IS_DRY_RUN=1 ;;
    -h|--help) print_usage; exit 0 ;;
    *) print_usage; exit 2 ;;
  esac
done

die() { echo "$*" >&2; exit 1; }

# run_or_print CMD...: runs it, or only prints it in a dry run
run_or_print() {
  if [ -n "$IS_DRY_RUN" ]; then echo "would run: $*"; else "$@"; fi
}

# The packages change the host: a toolbox/distrobox shell only reaches the
# container (its sudo too). A dry run needs no root.
if [ -e /run/.containerenv ] || [ -e /.dockerenv ]; then
  die "this shell is inside a container: run it on the host (distrobox-host-exec sudo sh $0 ...)"
fi
[ -n "$IS_DRY_RUN" ] || [ "$(id -u)" -eq 0 ] || die "run as root (sudo sh $0 ...)"
[ "$(uname -m)" = x86_64 ] || die "the packages are built for x86_64"

# Product line: Nitro and Predator by their product name, every other line gets
# the Acer app (the same rule as install-gui.sh).
if [ -z "$LINE" ]; then
  case "$(cat /sys/class/dmi/id/product_name 2>/dev/null)" in
    Nitro*) LINE=nitro ;;
    Predator*) LINE=predator ;;
    *) LINE=acer ;;
  esac
fi
APP=$LINE-control-center
case $LINE in
  acer) NAME="Acer Control Center" ;;
  nitro) NAME="Nitro Control Center" ;;
  predator) NAME="Predator Control Center" ;;
esac

if [ -e /run/ostree-booted ]; then
  PACKAGE_MANAGER=rpm-ostree
elif command -v dnf >/dev/null 2>&1; then
  PACKAGE_MANAGER=dnf
elif command -v apt-get >/dev/null 2>&1; then
  PACKAGE_MANAGER=apt
else
  die "no dnf, rpm-ostree or apt-get: see Building from source in the README"
fi
case $PACKAGE_MANAGER in
  dnf|rpm-ostree)
    # Built in Fedora 44, for 44 and newer (checked on 45): a newer release
    # that lacks a dependency fails in dnf/rpm-ostree, which name it. The .debs
    # need no check here: apt refuses them where libc6 is older than 2.34.
    fedora_release=$(rpm -E %fedora)
    case $fedora_release in
      ''|*[!0-9]*) die "the RPMs are for Fedora; this system has dnf or rpm-ostree but is not Fedora" ;;
    esac
    [ "$fedora_release" -ge 44 ] || die "the RPMs are for Fedora 44 or newer, not Fedora $fedora_release"
    rpm_version=$VERSION-1.fc44
    package_files="acerctl-$rpm_version.x86_64.rpm akmod-acerctl-$rpm_version.x86_64.rpm acerctl-kmod-common-$rpm_version.noarch.rpm"
    if [ -n "$SHOULD_INSTALL_GUI" ]; then package_files="$package_files acerctl-tray-$rpm_version.x86_64.rpm $APP-$rpm_version.x86_64.rpm"; fi ;;
  apt)
    package_files="acerctl_${VERSION}_amd64.deb acerctl-dkms_${VERSION}_all.deb"
    if [ -n "$SHOULD_INSTALL_GUI" ]; then package_files="$package_files acerctl-tray_${VERSION}_amd64.deb ${APP}_${VERSION}_amd64.deb"; fi ;;
esac
if [ -n "$SHOULD_INSTALL_GUI" ]; then echo "acerctl $VERSION: $APP with $PACKAGE_MANAGER"; else echo "acerctl $VERSION: no GUI, with $PACKAGE_MANAGER"; fi

# list_installed NAME...: prints the ones the package manager has installed
list_installed() {
  for package in "$@"; do
    if [ "$PACKAGE_MANAGER" = apt ]; then
      if dpkg-query -W -f '${Status}' "$package" 2>/dev/null | grep -q 'install ok installed'; then echo "$package"; fi
    elif rpm -q --quiet "$package"; then
      echo "$package"
    fi
  done
}

# fetch URL FILE: with curl, or wget (Debian and Ubuntu may have only that)
fetch() {
  if command -v curl >/dev/null 2>&1; then curl -fsSL -o "$2" "$1"
  else wget -q -O "$2" "$1"
  fi
}

TMP_DIR=$(mktemp -d)
trap 'rm -rf "$TMP_DIR"' EXIT
fetch "$REPO/releases/download/v$VERSION/SHA256SUMS" "$TMP_DIR/SHA256SUMS" || die "could not download the $VERSION checksums"
package_paths=
for package_file in $package_files; do
  fetch "$REPO/releases/download/v$VERSION/$package_file" "$TMP_DIR/$package_file" || die "could not download $package_file"
  grep -q " $package_file\$" "$TMP_DIR/SHA256SUMS" || die "$package_file is not in the release's SHA256SUMS"
  package_paths="$package_paths $TMP_DIR/$package_file"
done
(cd "$TMP_DIR" && sha256sum --quiet --ignore-missing -c SHA256SUMS) || die "checksum mismatch: nothing installed"

# An install made with the scripts would shadow the packages (its unit in
# /etc/systemd/system, /usr/local first in PATH): remove it first, with the
# uninstall.sh next to this script in a checkout, else the one on main.
has_script_install=
for path in /usr/local/bin/acerd /usr/local/bin/acer-tray /usr/local/bin/nitrod \
  /usr/local/bin/nitro-tray /usr/local/bin/nitrosensed /var/lib/acer-wmi-modules; do
  if [ -e "$path" ]; then has_script_install=1; fi
done
if [ -n "$has_script_install" ]; then
  uninstall_script=$(dirname "$0")/uninstall.sh
  [ -f "$(dirname "$0")/install-daemon.sh" ] || { uninstall_script=$TMP_DIR/uninstall.sh; fetch "$UNINSTALL_URL" "$uninstall_script"; }
  run_or_print sh "$uninstall_script" --scripts
fi

# With --no-gui, an installed app and tray go: they require this acerctl version.
drop_packages=
if [ -z "$SHOULD_INSTALL_GUI" ]; then drop_packages=$(list_installed acerctl-tray $APPS); fi

# Debian's dkms does not depend on the kernel headers and, without them, skips
# the build with only a warning: add the running kernel's headers, and the
# headers metapackage of each kernel metapackage (linux-image-amd64 ->
# linux-headers-amd64), at its version so a backports kernel gets backports
# headers, for DKMS to build for the kernels updates bring too.
header_packages=
if [ "$PACKAGE_MANAGER" = apt ]; then
  kernel_release=$(uname -r)
  if [ ! -e "/lib/modules/$kernel_release/build" ]; then
    if apt-cache show "linux-headers-$kernel_release" >/dev/null 2>&1; then
      header_packages=linux-headers-$kernel_release
    else
      echo "warning: apt has no linux-headers-$kernel_release: DKMS cannot build the modules for the running kernel, only for installed kernels with headers" >&2
    fi
  fi
  for image_suffix in $(dpkg-query -W -f '${db:Status-Abbrev}${Package}\n' 'linux-image-*' 2>/dev/null | sed -n 's/^ii *linux-image-//p'); do
    case $image_suffix in [0-9]*) continue ;; esac # a kernel, not a metapackage
    headers_package=linux-headers-$image_suffix
    if [ -n "$(list_installed "$headers_package")" ]; then continue; fi
    image_version=$(dpkg-query -W -f '${Version}' "linux-image-$image_suffix")
    if apt-cache madison "$headers_package" 2>/dev/null | awk -F'|' '{gsub(/ /, "", $2); print $2}' | grep -qxF "$image_version"; then
      header_packages="$header_packages $headers_package=$image_version"
    elif apt-cache show "$headers_package" >/dev/null 2>&1; then
      header_packages="$header_packages $headers_package"
    fi
  done
fi

# The package lists below are space-separated: word splitting is intended.
# shellcheck disable=SC2086
case $PACKAGE_MANAGER in
  rpm-ostree)
    # rpm-ostree cannot upgrade local packages in place ("cannot install both"):
    # every installed acerctl package leaves in the same transaction, which also
    # covers another line's app and DROP.
    uninstall_options=
    for package in $(list_installed acerctl acerctl-tray akmod-acerctl acerctl-kmod-common $APPS); do
      uninstall_options="$uninstall_options --uninstall=$package"
    done
    run_or_print rpm-ostree install --idempotent $uninstall_options $package_paths ;;
  dnf)
    if [ -n "$drop_packages" ]; then run_or_print dnf remove $drop_packages; fi
    # the apps conflict with each other: --allowerasing swaps another line's app
    run_or_print dnf install --allowerasing $package_paths ;;
  apt)
    # NAME- removes NAME in the same transaction
    run_or_print apt-get install $package_paths $header_packages $(for package in $drop_packages; do echo "$package-"; done) ;;
esac

if [ -n "$SHOULD_INSTALL_GUI" ]; then
  next_step="open $NAME; on its first start it lists anything still missing"
else
  next_step="acerctl setup lists what is left to set up (acerctl setup apply makes it)"
fi
if [ -n "$IS_DRY_RUN" ]; then
  echo "dry run: nothing changed"
elif [ "$PACKAGE_MANAGER" = rpm-ostree ]; then
  echo "installed: reboot to start using it (systemctl reboot), then $next_step"
else
  echo "installed: $next_step"
fi
