#!/bin/sh
# Test of the lid logo's lighting, which acerctl keeps read-only
# (acer-wmi-extras lighting_set=0) until a laptop confirms its format. The
# other lighting needs no script: acerctl test lighting.
#
#   sudo sh tools/lighting-test.sh [--module FILE.ko] [-o FILE]
#
# Stops acerd, reloads acer-wmi-extras with lighting_set=1 (--module: a module
# built from this repository, loaded with insmod), runs acerctl test lighting,
# which asks what you see and puts the lighting back, and reloads the module
# as it was. The results and what the firmware reported before and after go to
# FILE (lighting-test-<model>-<date>.txt): attach it to the hardware report
# issue.
set -eu

DEVICE_DIR=/sys/devices/platform/acer-wmi-extras
MODULE_FILE=""
MODEL=$(tr -c 'A-Za-z0-9._\n-' '_' < /sys/class/dmi/id/product_name 2>/dev/null || echo unknown)
OUT=lighting-test-$MODEL-$(date +%Y%m%d-%H%M%S).txt

while [ $# -gt 0 ]; do
  case $1 in
    --module) MODULE_FILE=$2; shift ;;
    -o) OUT=$2; shift ;;
    *) echo "usage: sudo sh $0 [--module FILE.ko] [-o FILE]" >&2; exit 2 ;;
  esac
  shift
done
[ "$(id -u)" = 0 ] || { echo "run as root: sudo sh $0" >&2; exit 1; }
command -v acerctl >/dev/null 2>&1 || { echo "acerctl is not installed" >&2; exit 1; }
acerctl help | grep -q '^  test ' || { echo "this acerctl has no test command: update it first" >&2; exit 1; }
if [ -z "$MODULE_FILE" ] && [ ! -e "$DEVICE_DIR/logo_rgb" ]; then
  echo "no lid logo found; for the other lighting run: acerctl test lighting" >&2
  exit 1
fi

record_attributes() {
  for attribute in kbd_rgb kbd_rgb_zones lightbar_rgb logo_rgb; do
    [ ! -e "$DEVICE_DIR/$attribute" ] || echo "  $attribute = $(cat "$DEVICE_DIR/$attribute" 2>&1)"
  done
}
load_module() {
  if [ -n "$MODULE_FILE" ]; then insmod "$MODULE_FILE" "$@"; else modprobe acer_wmi_extras "$@"; fi
}
reload_module() {
  systemctl stop acerd 2>/dev/null || true
  modprobe -r acer_wmi_extras 2>/dev/null || rmmod acer_wmi_extras 2>/dev/null || true
  load_module "$@"
  sleep 1
  systemctl start acerd 2>/dev/null || true
  sleep 2
}

before=$(record_attributes)
trap 'echo "putting acer-wmi-extras back without lighting_set"; reload_module' EXIT
reload_module lighting_set=1
switch=$(cat /sys/module/acer_wmi_extras/parameters/lighting_set 2>&1)
acerctl test -o "$OUT" lighting || true # a failed check is a result too
{
  echo
  echo "lighting_set during the test: $switch"
  echo "firmware before:"
  echo "$before"
  echo "firmware after:"
  record_attributes
} >> "$OUT"
echo "results, with what the firmware reported: $OUT"
