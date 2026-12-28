#!/bin/sh
# Reversible test of the lighting Set calls, for a laptop where the hardware
# report found RGB lighting (tools/survey.sh summary: "lighting:" or
# "USB RGB kbd:"). acerctl writes the keyboards and the light bar with the
# formats RaptorSense confirmed on other laptops, and keeps the lid logo
# read-only (acer-wmi-extras lighting_set=0); this test confirms acerctl's
# own commands on this one.
#
#   sudo sh tools/lighting-test.sh [--module FILE.ko] [-o FILE]
#
# Needs acerd and acer-wmi-extras from a version with the lighting backends.
# With a lid logo (or --module: a module built from this repository, loaded
# with insmod) it stops acerd and reloads acer-wmi-extras with lighting_set=1,
# and puts the module back as it was at the end. It saves what the firmware
# reports, makes a few visible changes per device through acerctl, asks what
# you see and writes the saved state back. Everything read and answered goes
# to FILE (lighting-test-<model>-<date>.txt): attach it to the hardware
# report issue.
set -eu

DEVICE_DIR=/sys/devices/platform/acer-wmi-extras
USB_KEYBOARD_ID=0003:000004F2:00000117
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

log() { printf '%s\n' "$*" | tee -a "$OUT"; }
has_attribute() { [ -e "$DEVICE_DIR/$1" ]; }
has_usb_keyboard() { grep -qsix "HID_ID=$USB_KEYBOARD_ID" /sys/bus/hid/devices/*/uevent; }
# The Helios 300 other than the PH317-56: which commands their USB keyboard
# takes is unknown, so acerd leaves it out.
is_unknown_helios_300() { case $MODEL in *PH317-56*) return 1 ;; *PH315-*|*PH317-*) return 0 ;; esac; return 1; }
record_attributes() {
  for attribute in kbd_rgb kbd_rgb_zones lightbar_rgb logo_rgb; do
    has_attribute "$attribute" && log "  $attribute = $(cat "$DEVICE_DIR/$attribute" 2>&1)"
  done
  return 0
}
# ask <question>: logs the question with the y/n answer.
ask() {
  printf '%s [y/n] ' "$1"
  read -r answer || answer=""
  printf '%s -> %s\n' "$1" "$answer" >> "$OUT"
}
# light <acerctl light arguments...>: applies an effect and logs what came back.
light() {
  log "\$ acerctl light $*"
  acerctl light "$@" 2>&1 | tee -a "$OUT"
  record_attributes
  sleep 1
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

: > "$OUT"
log "lighting test, $(cat /sys/class/dmi/id/product_name 2>/dev/null) BIOS $(cat /sys/class/dmi/id/bios_version 2>/dev/null), $(date -Is)"
log "acerctl: $(acerctl --version 2>&1 | head -1)"
has_attribute kbd_rgb || has_attribute lightbar_rgb || has_attribute logo_rgb || has_usb_keyboard ||
  { log "no lighting found: neither acer-wmi-extras attributes nor a USB keyboard $USB_KEYBOARD_ID"; exit 1; }
log "before (what the firmware reports):"
record_attributes
has_usb_keyboard && log "  USB keyboard $USB_KEYBOARD_ID present"

# lighting_set gates only the lid logo now
if has_attribute logo_rgb || [ -n "$MODULE_FILE" ]; then
  trap 'log "putting acer-wmi-extras back without lighting_set"; reload_module' EXIT
  reload_module lighting_set=1
fi
log "lighting_set = $(cat /sys/module/acer_wmi_extras/parameters/lighting_set 2>&1)"
log "\$ acerctl light"
acerctl light 2>&1 | tee -a "$OUT"

if has_usb_keyboard && is_unknown_helios_300; then
  log "keyboard skipped: acerctl does not know which commands this Helios 300's USB keyboard takes"
elif has_usb_keyboard; then
  light keyboard static --color '#ff0000' --brightness 100
  ask "Is the whole keyboard red?"
  light keyboard breathing --color '#00ff00' --speed 1 --brightness 100
  ask "Is the keyboard breathing green, slowly?"
  light keyboard breathing --speed 9
  ask "Is it breathing faster now?"
  light keyboard wave --speed 5 --direction right
  ask "Is a rainbow wave moving to the right?"
  light keyboard static --color '#ffffff' --brightness 50
  ask "Is the keyboard white at half brightness? (it keeps this until a reboot or a new effect)"
elif has_attribute kbd_rgb; then
  saved_keyboard=$(cat "$DEVICE_DIR/kbd_rgb")
  saved_zones=$(cat "$DEVICE_DIR/kbd_rgb_zones" 2>/dev/null || true)
  if has_attribute kbd_rgb_zones; then
    light keyboard static --color '#ff0000,#00ff00,#0000ff,#ffffff' --brightness 100
    ask "Are the keyboard zones red, green, blue and white, from left to right?"
  else
    light keyboard static --color '#ff0000' --brightness 100
    ask "Is the whole keyboard red?"
  fi
  light keyboard breathing --color '#00ff00' --speed 1 --brightness 100
  ask "Is the keyboard breathing green, slowly?"
  light keyboard breathing --speed 9
  ask "Is it breathing faster now?"
  light keyboard wave --speed 5 --direction right
  ask "Is a rainbow wave moving to the right?"
  log "writing the saved keyboard state back"
  # zone colours first, then the static frame, as acerd sends them
  [ -n "$saved_zones" ] && [ "${saved_keyboard%% *}" = 0 ] && echo "$saved_zones" > "$DEVICE_DIR/kbd_rgb_zones"
  echo "$saved_keyboard" > "$DEVICE_DIR/kbd_rgb"
  record_attributes
  ask "Is the keyboard as it was before the test?"
fi

if has_attribute logo_rgb; then
  saved_logo=$(cat "$DEVICE_DIR/logo_rgb")
  light logo static --color '#ff0000' --brightness 100
  ask "Is the lid logo red?"
  light logo static --brightness 0
  ask "Is the lid logo off?"
  light logo static --color '#0000ff' --brightness 100
  ask "Is the lid logo blue?"
  log "writing the saved logo state back"
  echo "$saved_logo" > "$DEVICE_DIR/logo_rgb"
  record_attributes
  ask "Is the lid logo as it was before the test?"
elif has_attribute lightbar_rgb; then
  saved_lightbar=$(cat "$DEVICE_DIR/lightbar_rgb")
  light lightbar static --color '#ff0000' --brightness 100
  ask "Is the whole light bar red: left, centre and right? (a solid colour is set zone by zone)"
  light lightbar rainbow --speed 5
  ask "Is the light bar showing a rainbow?"
  light lightbar static --color '#ff0000' --brightness 0
  ask "Is the light bar off?"
  light lightbar static --color '#0000ff' --brightness 100
  ask "Is the light bar blue? (acerd sends a breathing frame first, which it needs after being off)"
  log "writing the saved light bar state back"
  echo "$saved_lightbar" > "$DEVICE_DIR/lightbar_rgb"
  record_attributes
  ask "Is the light bar as it was before the test?"
fi

log "done; results in $OUT"
