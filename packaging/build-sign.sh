#!/bin/sh
# Rebuilds (and, where the kernel requires it, signs) the out-of-tree modules
# for the running kernel, refreshing the copies installed by install-modules.sh.
# Usage (on the host):  sudo ./packaging/build-sign.sh [module ...]
# Build runs as the invoking user (SUDO_USER); signing needs root (akmods MOK
# key). Without Secure Boot/lockdown the modules are used unsigned.
set -eu
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
KERNEL_VERSION=$(uname -r)
KDIR=/lib/modules/$KERNEL_VERSION/build
KEY=/etc/pki/akmods/private/private_key.priv
CERT=/etc/pki/akmods/certs/public_key.der
# MODULES is a list: word splitting is intended where it is expanded.
MODULES=${*:-"acer-wmi-battery acer-wmi-extras acer-wmi-lab"}

is_signature_required() {
  [ "$(cat /sys/module/module/parameters/sig_enforce 2>/dev/null)" = Y ] && return 0
  grep -q '\[\(integrity\|confidentiality\)\]' /sys/kernel/security/lockdown 2>/dev/null
}

[ -d "$KDIR" ] || { echo "kernel-devel for $KERNEL_VERSION not found ($KDIR)"; exit 1; }
for module in $MODULES; do
  module_dir="$ROOT_DIR/drivers/$module"
  [ -d "$module_dir" ] || { echo "no such module dir: $module_dir"; exit 1; }
  echo "== building $module for $KERNEL_VERSION"
  if [ -n "${SUDO_USER:-}" ]; then
    sudo -u "$SUDO_USER" make -s -C "$module_dir" KDIR="$KDIR"
  else
    make -s -C "$module_dir" KDIR="$KDIR"
  fi
  is_usable=no
  if [ "$(id -u)" = 0 ] && [ -r "$KEY" ]; then
    echo "== signing $module"
    "$KDIR/scripts/sign-file" sha256 "$KEY" "$CERT" "$module_dir/$module.ko"
    modinfo -F signer "$module_dir/$module.ko"
    is_usable=yes
  elif is_signature_required; then
    echo "== not root or no MOK key: $module.ko left unsigned (this kernel requires signed modules)"
  else
    echo "== $module.ko left unsigned (module signatures are not enforced here)"
    is_usable=yes
  fi
  # refresh the installed copy used by acer-wmi-modules.service (if installed)
  if [ "$is_usable" = yes ] && [ "$(id -u)" = 0 ] && [ -f "/var/lib/acer-wmi-modules/$module.ko" ]; then
    install -m 0644 "$module_dir/$module.ko" "/var/lib/acer-wmi-modules/$module.ko"
    restorecon "/var/lib/acer-wmi-modules/$module.ko" 2>/dev/null || true
    echo "== installed to /var/lib/acer-wmi-modules/$module.ko"
  fi
done
