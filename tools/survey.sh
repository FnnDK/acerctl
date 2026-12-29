#!/bin/sh
# acerctl hardware report: collects what the firmware and the kernel expose on
# an Acer laptop, so support for it can be added without access to the
# machine. Run it as root on the laptop and attach the resulting .tar.gz to a
# "Hardware report" issue (see docs/hardware-reports.md):
#
#   sudo sh tools/survey.sh               # asks: full (the default) or files only
#   sudo sh tools/survey.sh --probes      # full, without asking
#   sudo sh tools/survey.sh --no-probes   # files only, without asking
#
# Guarantees:
# - Read-only. Nothing is written to the firmware and no setting is changed.
#   The full report adds calls to "Get" WMI methods only, through
#   drivers/acer-wmi-lab, which is loaded for the calls and unloaded
#   afterwards; a running acerd is paused (frozen by systemd) meanwhile and
#   resumed, also when the script is interrupted. The files-only report only
#   reads files and runs standard tools: nothing is built, loaded or paused.
# - No personal data: no hostname, user name, serial numbers, UUIDs, MAC
#   addresses or the MSDM table (Windows product key). Every file is plain
#   text or a raw firmware table and can be reviewed before sending.
set -u
REPORT_VERSION=3
HERE=$(cd "$(dirname "$0")" && pwd)
LAB_SRC=$HERE/../drivers/acer-wmi-lab
CALL=/sys/devices/platform/acer-wmi-lab/call
ISSUE_URL=https://github.com/FnnDK/acerctl/issues/new?template=hardware-report.yml
LIGHTING_TEST_URL=https://github.com/FnnDK/acerctl/blob/main/docs/hardware-reports.md#lighting-test

print_usage() {
  cat <<EOF
usage: sudo sh $0 [--probes | --no-probes] [--lab-module FILE.ko] [-o DIR]
Without --probes or --no-probes it asks which report to make; full is the default.
  --probes             full report: also run read-only firmware calls (builds and loads
                       drivers/acer-wmi-lab temporarily; needs make, a C
                       compiler and the kernel headers, or --lab-module;
                       pauses a running acerd meanwhile)
  --no-probes          files only: nothing is built, loaded or paused
  --lab-module FILE    use an already built acer-wmi-lab.ko (implies --probes)
  -o DIR               where to write the report (default: current directory)
EOF
}

SHOULD_PROBE="" LAB_KO="" DEST=$PWD
while [ $# -gt 0 ]; do
  case "$1" in
    --probes) SHOULD_PROBE=1 ;;
    --no-probes) SHOULD_PROBE=0 ;;
    --lab-module) shift; LAB_KO=${1:-}; SHOULD_PROBE=1 ;;
    -o) shift; DEST=${1:-$PWD} ;;
    -h|--help) print_usage; exit 0 ;;
    *) print_usage >&2; exit 2 ;;
  esac
  shift
done
[ "$(id -u)" = 0 ] || echo "warning: not root; DMI, ACPI tables, BMOF and dmesg will be missing" >&2

# Without --probes or --no-probes, ask; Enter (or no terminal) means full.
if [ -z "$SHOULD_PROBE" ]; then
  SHOULD_PROBE=1
  if [ -t 0 ]; then
    paused=""
    pgrep -x acerd >/dev/null 2>&1 && paused="
     acerd is paused while they run, and resumed afterwards."
    cat <<EOF
Which report?

  1) Full (recommended): what 2 reads plus about 90 read-only firmware
     calls, the most useful part. The calls go through a research module
     (drivers/acer-wmi-lab), built and loaded only for them.$paused
  2) Files only: /sys, /proc and the firmware tables; nothing is built,
     loaded or paused.

EOF
    while :; do
      printf 'Choice [1]: '
      read -r answer || { echo; exit 1; }
      case "$answer" in
        ''|1) break ;;
        2) SHOULD_PROBE=0; break ;;
        *) echo "Type 1 or 2 (Enter is 1)." ;;
      esac
    done
  fi
fi

MODEL=$(tr -c 'A-Za-z0-9._\n-' '_' < /sys/class/dmi/id/product_name 2>/dev/null || echo unknown)
NAME=acer-report-$MODEL-$(date +%Y%m%d-%H%M%S)
OUT=$DEST/$NAME
mkdir -p "$OUT" || exit 1

# record_command <file> <command...>: run a command, keep stdout+stderr in <file>.
record_command() { report_file=$1; shift; { printf '$ %s\n' "$*"; "$@"; } >> "$OUT/$report_file" 2>&1; printf '\n' >> "$OUT/$report_file"; }
# record_values <file> <paths...>: "path = value" for every readable regular file.
record_values() {
  report_file=$1; shift
  for path in "$@"; do
    [ -f "$path" ] && [ -r "$path" ] || continue
    value=$(timeout 5 cat "$path" 2>&1 | tr '\n' ' ' | cut -c1-300)
    printf '%s = %s\n' "$path" "$value"
  done >> "$OUT/$report_file"
}
has_command() { command -v "$1" >/dev/null 2>&1; }
read_value() { cat "$1" 2>/dev/null | tr -d '\n'; }

echo "collecting into $OUT"

# --- system ---------------------------------------------------------------
record_command system.txt uname -srvm
record_command system.txt cat /etc/os-release
# Mask disk/LVM names (may carry the hostname), UUIDs and the ostree deployment hash.
record_command system.txt sh -c 'sed -E -e "s/(root|resume|rd\.lvm\.[a-z]+|rd\.luks\.[a-z]+)=[^ ]*/\1=x/g" -e "s/[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}/x/g" -e "s/[0-9a-f]{32,}/x/g" /proc/cmdline'
record_values system.txt /sys/kernel/security/lockdown /sys/module/module/parameters/sig_enforce
has_command mokutil && record_command system.txt mokutil --sb-state
has_command lscpu && record_command system.txt sh -c 'lscpu | grep -E "^(Model name|Vendor ID|CPU\(s\)|Thread|Core)"'
has_command lspci && record_command system.txt lspci -nnk
has_command lsusb && record_command system.txt lsusb
record_command system.txt sh -c 'lsmod | grep -iE "acer|wmi|platform_profile|nvidia|nouveau|amdgpu|i915|xe"'
record_command system.txt sh -c 'grep -rsn -iE "acer|wmi" /etc/modprobe.d /usr/lib/modprobe.d /run/modprobe.d'
# Other Acer tools (Linuwu-Sense, Div-Acer-Manager-Max, acer-predator-turbo):
# they blacklist acer_wmi or make their own WMI calls, which can corrupt ours.
other_tools() {
  for module in linuwu_sense facer; do
    [ -d "/sys/module/$module" ] && printf 'module %s loaded; ' "$module"
  done
  if has_command dkms; then
    dkms_modules=$(dkms status 2>/dev/null | grep -iE 'linuwu|facer|damx|predator' | cut -d, -f1 | sort -u | paste -sd ' ' -)
    [ -n "$dkms_modules" ] && printf 'dkms: %s; ' "$dkms_modules"
  fi
  if has_command systemctl; then
    units=$(systemctl list-unit-files --no-legend 2>/dev/null | awk '{print $1}' | grep -iE 'damx|linuwu|facer|predator|nitrosense' | paste -sd ' ' -)
    [ -n "$units" ] && printf 'units: %s; ' "$units"
  fi
  # Not "report_file": record_command() runs this and still needs its own afterwards.
  matching_files=$(for config_file in /etc/modprobe.d/* /etc/modules-load.d/* /usr/lib/modules-load.d/*; do
        [ -f "$config_file" ] && grep -qiE 'linuwu|facer' "$config_file" && printf '%s\n' "$config_file"; done | paste -sd ' ' -)
  [ -n "$matching_files" ] && printf 'files: %s; ' "$matching_files"
  return 0
}
record_command system.txt other_tools
has_command powerprofilesctl && record_command system.txt powerprofilesctl
has_command tuned-adm && record_command system.txt tuned-adm active

# --- DMI (no serials/UUIDs) ------------------------------------------------
for dmi_field in bios_vendor bios_version bios_date bios_release ec_firmware_release \
         sys_vendor product_name product_version product_family product_sku \
         board_vendor board_name board_version chassis_type chassis_vendor modalias; do
  record_values dmi.txt "/sys/class/dmi/id/$dmi_field"
done
has_command dmidecode && record_command dmi.txt sh -c \
  'dmidecode -t 0,1,2,3,11 | grep -viE "serial|uuid|asset tag"'
# OEM types 170-172: acer_wmi reads type 0xAA (170) for its capabilities.
has_command dmidecode && record_command dmi.txt sh -c 'dmidecode -t 170,171,172 -u'

# --- WMI ------------------------------------------------------------------
for wmi_device in /sys/bus/wmi/devices/*; do
  [ -d "$wmi_device" ] || continue
  driver=$(basename "$(readlink "$wmi_device/driver" 2>/dev/null)" 2>/dev/null)
  printf '%s  driver=%s\n' "$(basename "$wmi_device")" "${driver:-none}" >> "$OUT/wmi.txt"
  record_values wmi.txt "$wmi_device/guid" "$wmi_device/object_id" "$wmi_device/notify_id" "$wmi_device/instance_count" \
               "$wmi_device/expensive" "$wmi_device/setable" "$wmi_device/modalias"
  printf '\n' >> "$OUT/wmi.txt"
  # Binary MOF: the firmware's own WMI class and method definitions.
  [ -r "$wmi_device/bmof" ] && cat "$wmi_device/bmof" > "$OUT/bmof-$(basename "$wmi_device").bin" 2>/dev/null
done

# --- ACPI tables (DSDT/SSDT only; MSDM holds the Windows key) --------------
if [ -r /sys/firmware/acpi/tables/DSDT ]; then
  mkdir -p "$OUT/acpi"
  for table_file in /sys/firmware/acpi/tables/DSDT /sys/firmware/acpi/tables/SSDT*; do
    [ -r "$table_file" ] && cat "$table_file" > "$OUT/acpi/$(basename "$table_file").dat"
  done
fi
record_command acpi-ids.txt sh -c 'for d in /sys/bus/acpi/devices/*; do h=$(cat $d/hid 2>/dev/null); case "$h" in 1025*|ACER*|PNP0C14|PNP0C09|PNP0C0A|ACPI0003) echo "$(basename $d) $h";; esac; done'

# --- kernel drivers already present ---------------------------------------
record_values acer_wmi.txt /sys/module/acer_wmi/parameters/*
record_command acer_wmi.txt sh -c 'ls -l /sys/devices/platform/acer-wmi/ 2>&1'
for profile_dir in /sys/class/platform-profile/*; do
  record_values platform_profile.txt "$profile_dir/name" "$profile_dir/choices" "$profile_dir/profile"
done
record_values platform_profile.txt /sys/firmware/acpi/platform_profile_choices /sys/firmware/acpi/platform_profile

for hwmon_dir in /sys/class/hwmon/hwmon*; do
  printf '## %s (%s)\n' "$hwmon_dir" "$(read_value "$hwmon_dir/name")" >> "$OUT/hwmon.txt"
  record_values hwmon.txt "$hwmon_dir"/*_input "$hwmon_dir"/*_label "$hwmon_dir"/pwm* "$hwmon_dir"/*_max "$hwmon_dir"/*_crit
done

for supply_dir in /sys/class/power_supply/*; do
  printf '## %s\n' "$supply_dir" >> "$OUT/power_supply.txt"
  ls "$supply_dir" >> "$OUT/power_supply.txt" 2>&1
  for attribute_file in "$supply_dir"/*; do
    case "$(basename "$attribute_file")" in *serial*) continue;; esac
    record_values power_supply.txt "$attribute_file"
  done
done

for led_dir in /sys/class/leds/*; do
  record_values leds.txt "$led_dir/brightness" "$led_dir/max_brightness" "$led_dir/trigger"
done

record_values misc.txt /sys/class/firmware-attributes/*/attributes/*/current_value
record_command misc.txt sh -c 'ls /sys/class/firmware-attributes/ 2>&1'
has_command rfkill && record_command misc.txt rfkill list
# Input devices without the Uniq line (Bluetooth addresses, serials).
record_command input.txt sh -c 'grep -v "^U: Uniq=" /proc/bus/input/devices'
# HID devices: keyboards and lighting controllers (vendor:product, name).
record_command hid.txt sh -c 'for d in /sys/bus/hid/devices/*; do grep -hE "^HID_(ID|NAME)=" $d/uevent 2>/dev/null | tr "\n" " "; echo; done'
# HID report descriptors: some models switch modes or lighting through a
# vendor collection of the embedded controller's HID device (Acer = 1025).
for hid_device in /sys/bus/hid/devices/*; do
  [ -r "$hid_device/report_descriptor" ] || continue
  printf '## %s %s\n' "$(basename "$hid_device")" "$(grep -h '^HID_NAME=' "$hid_device/uevent" 2>/dev/null)" >> "$OUT/hid.txt"
  od -An -tx1 -v "$hid_device/report_descriptor" >> "$OUT/hid.txt"
done
has_command dmesg && record_command dmesg.txt sh -c \
  'dmesg | grep -iE "acer|wmi|platform.profile|ec:|thermal|battery|ACPI (BIOS )?Error"'

# --- optional: read-only firmware calls through acer-wmi-lab --------------
GAMING_GUID=7A4DDFE7-5B5D-40B4-8595-4408E0CC7F56   # AcerGamingFunction
APGE_GUID=61EF69EA-865C-4BC3-A502-A0DEBA0CB531   # APGeAction (method 2 = GetFunction)
BATTERY_GUID=79772EC5-04B1-4BFD-843C-61E7F77B6CC9   # battery control
UTILITY_GUID=FE1DBBDA-3014-4856-870C-5B3A744BF341   # UtilityFunction
GENERIC_GUID=1EA0BC57-521E-461B-A7A9-5D36F141A82A   # AcerGenericMethod

# Only "Get" methods; method IDs as used by acer_wmi and the public Acer
# Linux projects. Format: <guid var> <method> <input hex> <label>.
print_probe_list() {
  cat <<EOF
GAMING_GUID 5 00000000 GetGamingSysInfo supported sensors
GAMING_GUID 5 02000000 GetGamingSysInfo AC status
GAMING_GUID 5 01010000 GetGamingSysInfo sensor 1 (CPU temp)
GAMING_GUID 5 01020000 GetGamingSysInfo sensor 2 (CPU fan)
GAMING_GUID 5 01060000 GetGamingSysInfo sensor 6 (GPU fan)
GAMING_GUID 5 010a0000 GetGamingSysInfo sensor 10 (GPU temp)
GAMING_GUID 3 00000000 GetGamingProfile 0
GAMING_GUID 3 01000000 GetGamingProfile 1
GAMING_GUID 9 00000000 GetGamingProfileSetting 0
GAMING_GUID 9 01000000 GetGamingProfileSetting 1
GAMING_GUID 4 00000000 GetGamingLED 0
GAMING_GUID 4 01000000 GetGamingLED 1
GAMING_GUID 11 00000000 GetGamingLEDBehavior 0
GAMING_GUID 13 00000000 GetGamingLEDColor 0
GAMING_GUID 15 01000000 GetGamingFanBehavior CPU
GAMING_GUID 15 04000000 GetGamingFanBehavior bitmap 0x04
GAMING_GUID 15 08000000 GetGamingFanBehavior GPU (bitmap 0x08)
GAMING_GUID 17 01000000 GetGamingFanSpeed CPU
GAMING_GUID 17 04000000 GetGamingFanSpeed GPU
GAMING_GUID 19 - GetGamingFanTable
GAMING_GUID 21 00000000 GetGamingKBBacklight 0
GAMING_GUID 21 0100000000000000 GetGamingKBBacklight 1 (keyboard)
GAMING_GUID 21 0200000000000000 GetGamingKBBacklight 2 (light bar or logo)
GAMING_GUID 21 0300000000000000 GetGamingKBBacklight 3
GAMING_GUID 7 0100000000000000 GetGamingRgbKb zone 1
GAMING_GUID 7 0200000000000000 GetGamingRgbKb zone 2
GAMING_GUID 7 0400000000000000 GetGamingRgbKb zone 4
GAMING_GUID 7 0800000000000000 GetGamingRgbKb zone 8
GAMING_GUID 7 0f000000 GetGamingRgbKb all zones
GAMING_GUID 13 01 GetGamingLEDColor 1 (lid logo)
GAMING_GUID 25 00000000 GetCPUOverclockingProfile
APGE_GUID 2 01840800 APGe GetFunction keyboard backlight timeout
APGE_GUID 2 04000000 APGe GetFunction USB charging
APGE_GUID 2 07000000 APGe GetFunction 7
GENERIC_GUID 2 01000000 Generic GetFunction 1
GENERIC_GUID 2 02000000 Generic GetFunction 2
BATTERY_GUID 20 01010000 Battery health control status
BATTERY_GUID 20 01020000 Battery health control query 2
BATTERY_GUID 22 01000000 Battery function data mask 1
BATTERY_GUID 22 02000000 Battery function data mask 2
BATTERY_GUID 19 0000000001000000 Battery info idx 0
BATTERY_GUID 19 0100000001000000 Battery info idx 1
BATTERY_GUID 19 0200000001000000 Battery info idx 2
BATTERY_GUID 19 0300000001000000 Battery info idx 3
BATTERY_GUID 19 0800000001000000 Battery info idx 8 (temperature)
BATTERY_GUID 19 0900000001000000 Battery info idx 9 (voltage)
BATTERY_GUID 19 0a00000001000000 Battery info idx 10 (current)
UTILITY_GUID 11 00000000 Utility LED indicator status
UTILITY_GUID 14 00000000 Utility second display status
EOF
  i=0
  while [ $i -le 40 ]; do
    printf 'GAMING_GUID 23 %02x000000 GetGamingMiscSetting index %d\n' $i $i
    i=$((i+1))
  done
  for i in 1 2 3 5 6 8 9 10 11 12; do
    printf 'APGE_GUID 2 %02x000000 APGe GetFunction %d\n' $i $i
  done
}

run_probes() {
  : > "$OUT/probes.txt"
  print_probe_list | while read -r guid_var method hex label; do
    eval "guid=\$$guid_var"
    [ "$hex" = - ] && hex=""
    printf '### %s\n' "$label" >> "$OUT/probes.txt"
    printf '%s %s %s\n' "$guid" "$method" "$hex" > "$CALL" 2>>"$OUT/probes.txt" || printf 'write error\n' >> "$OUT/probes.txt"
    cat "$CALL" >> "$OUT/probes.txt"; printf '\n' >> "$OUT/probes.txt"
  done
}

# acerd makes WMI calls of its own, and concurrent calls can corrupt each
# other's results on some firmware: freeze it during the probes. Frozen, it
# keeps its D-Bus name, so the app or the tray cannot start another one (their
# calls wait), and nothing in its state changes, unlike a stop and start.
is_acerd_frozen=0 is_module_loaded_by_us=0 build_dir=""
pause_acerd() {
  pgrep -x acerd >/dev/null 2>&1 || return 0
  if has_command systemctl && systemctl -q is-active acerd.service 2>/dev/null &&
     systemctl freeze acerd.service 2>/dev/null; then
    is_acerd_frozen=1
    echo "acerd paused for the firmware calls"
    return 0
  fi
  probe_note="skipped: acerd is running and could not be paused (stop it with 'sudo systemctl stop acerd' and run again)"
  return 1
}
# After the probes, and on any exit (Ctrl+C included).
cleanup() {
  [ "$is_module_loaded_by_us" = 1 ] && rmmod acer_wmi_lab 2>/dev/null
  is_module_loaded_by_us=0
  if [ "$is_acerd_frozen" = 1 ]; then
    systemctl thaw acerd.service && echo "acerd resumed"
    is_acerd_frozen=0
  fi
  [ -n "$build_dir" ] && rm -rf "$build_dir"
  build_dir=""
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP

probe_note="not requested (files only; run again and pick the full report: the calls are the most useful part)"
if [ "$SHOULD_PROBE" = 1 ]; then
  if [ -d /sys/module/linuwu_sense ] || [ -d /sys/module/facer ]; then
    probe_note="skipped: another Acer WMI module is loaded (linuwu_sense/facer); unload it or its service and run again"
  else
    if [ ! -w "$CALL" ] && [ -z "$LAB_KO" ]; then
      KDIR=/lib/modules/$(uname -r)/build
      [ -d "$KDIR" ] || KDIR=/usr/src/kernels/$(uname -r)
      missing_tools=""
      has_command make || missing_tools=" make"
      if grep -qs '^CONFIG_CC_IS_CLANG=y' "$KDIR/.config"; then
        # built with clang (CachyOS): the Makefile builds with LLVM=1
        has_command clang || missing_tools="$missing_tools clang"
        has_command ld.lld || missing_tools="$missing_tools lld"
        has_command llvm-ar || missing_tools="$missing_tools llvm"
      elif ! has_command cc && ! has_command gcc; then
        missing_tools="$missing_tools gcc"
      fi
      if [ -n "$missing_tools" ]; then
        probe_note="skipped: not found here:$missing_tools (install it, or build drivers/acer-wmi-lab elsewhere, e.g. a toolbox, and pass --lab-module)"
      elif [ ! -d "$KDIR" ]; then
        probe_note="skipped: no kernel headers for $(uname -r) (install kernel-devel/linux-headers, or use --lab-module)"
      elif [ ! -f "$LAB_SRC/acer-wmi-lab.c" ]; then
        probe_note="skipped: drivers/acer-wmi-lab not found next to this script (clone the whole repository)"
      else
        build_dir=$(mktemp -d)
        cp "$LAB_SRC/acer-wmi-lab.c" "$LAB_SRC/Makefile" "$build_dir/"
        if make -C "$build_dir" KDIR="$KDIR" > "$OUT/lab-build.log" 2>&1; then
          LAB_KO=$build_dir/acer-wmi-lab.ko
        else
          probe_note="skipped: building acer-wmi-lab failed (see lab-build.log)"
        fi
      fi
    fi
    if { [ -w "$CALL" ] || [ -n "$LAB_KO" ]; } && pause_acerd; then
      if [ ! -w "$CALL" ]; then
        # Set first: a Ctrl+C right after insmod must still unload it.
        is_module_loaded_by_us=1
        if ! insmod "$LAB_KO" 2> "$OUT/lab-load.log"; then
          is_module_loaded_by_us=0
          if [ "$(read_value /sys/module/module/parameters/sig_enforce)" = Y ]; then
            probe_note="skipped: Secure Boot only accepts signed modules (sign acer-wmi-lab.ko with an enrolled MOK, or disable Secure Boot for the test)"
          else
            probe_note="skipped: insmod failed (see lab-load.log)"
          fi
        fi
      fi
      if [ -w "$CALL" ]; then
        echo "running read-only firmware calls"
        run_probes
        probe_note="run: $(grep -c '^###' "$OUT/probes.txt") calls, $(grep -c 'AE_OK' "$OUT/probes.txt") returned AE_OK"
        [ "$is_acerd_frozen" = 1 ] && probe_note="$probe_note; acerd paused meanwhile"
      fi
    fi
    cleanup
  fi
fi

# --- summary --------------------------------------------------------------
# describe_dmi_type_170: DMI type 170 (0xAA, the hotkey function table acer_wmi reads) and
# whether it lists the keyboard backlight, decoded as acer-wmi-extras does:
# after the header, five u16 bitmaps of the functions present (communication,
# application, media, display, others), then { code, 2, u16 bit } entries;
# code 0x84 is the keyboard backlight.
describe_dmi_type_170() {
  has_command dmidecode || { echo "unknown (no dmidecode)"; return; }
  # shellcheck disable=SC2046
  set -- $(dmidecode -t 170 -u 2>/dev/null |
    awk '/Header and Data:/ { on = 1; next } on && /^\t\t[0-9A-Fa-f][0-9A-Fa-f]( |$)/ { print; next } on { exit }')
  [ $# -ge 14 ] || { echo "absent"; return; }
  others=$(( 0x${13} | (0x${14} << 8) ))
  shift 14
  while [ $# -ge 4 ]; do
    if [ $((0x$1)) -eq 132 ] && [ $((0x$2)) -eq 2 ]; then
      bit=$(( 0x$3 | (0x$4 << 8) ))
      if [ $((others & bit)) -ne 0 ]; then backlight_state=present; else backlight_state=absent; fi
      printf 'present; keyboard backlight %s (others 0x%04x, 0x84 -> bit 0x%04x)\n' "$backlight_state" "$others" "$bit"
      return
    fi
    shift 4
  done
  printf 'present; keyboard backlight not listed (others 0x%04x)\n' "$others"
}
get_guid_name() {
  case "$1" in
    7A4DDFE7-5B5D-40B4-8595-4408E0CC7F56) echo "AcerGamingFunction (modes, fans, sensors, lighting)" ;;
    61EF69EA-865C-4BC3-A502-A0DEBA0CB531) echo "APGeAction (keyboard timeout, USB charging)" ;;
    79772EC5-04B1-4BFD-843C-61E7F77B6CC9) echo "battery control (charge limit, calibration)" ;;
    FE1DBBDA-3014-4856-870C-5B3A744BF341) echo "UtilityFunction" ;;
    1EA0BC57-521E-461B-A7A9-5D36F141A82A) echo "AcerGenericMethod" ;;
    676AA15E-6A47-4D9F-A2CC-1E6D18D14026) echo "acer_wmi events (hotkeys)" ;;
    6AF4F258-B401-42FD-BE91-3D4AC2D7C0D3) echo "acer_wmi WMID v1" ;;
    95764E09-FB56-4E83-B31A-37761F60994A) echo "acer_wmi WMID device detection" ;;
    67C3371D-95A3-4C37-BB61-DD47B491DAAB) echo "acer_wmi AMW0" ;;
    05901221-D566-11D1-B2F0-00A0C9062910) echo "binary MOF" ;;
    *) echo "?" ;;
  esac
}
{
  echo "acerctl hardware report v$REPORT_VERSION, $(date +%F)"
  echo
  echo "model:        $(read_value /sys/class/dmi/id/sys_vendor) $(read_value /sys/class/dmi/id/product_name) ($(read_value /sys/class/dmi/id/product_family))"
  echo "board:        $(read_value /sys/class/dmi/id/board_name)"
  echo "BIOS / EC:    $(read_value /sys/class/dmi/id/bios_version) ($(read_value /sys/class/dmi/id/bios_date)) / EC $(read_value /sys/class/dmi/id/ec_firmware_release)"
  echo "CPU:          $(grep -m1 'model name' /proc/cpuinfo | cut -d: -f2- | sed 's/^ //')"
  echo "GPU:          $(lspci 2>/dev/null | grep -E 'VGA|3D' | cut -d: -f3- | sed 's/^ //' | tr '\n' ';')"
  echo "system:       $(. /etc/os-release 2>/dev/null; echo "$PRETTY_NAME"), kernel $(uname -r)"
  echo "secure boot:  $(mokutil --sb-state 2>/dev/null | head -1 || echo unknown); sig_enforce=$(read_value /sys/module/module/parameters/sig_enforce)"
  echo
  if [ -d /sys/module/acer_wmi ]; then
    echo "acer_wmi:     loaded ($(for parameter in /sys/module/acer_wmi/parameters/*; do printf '%s=%s ' "$(basename "$parameter")" "$(read_value "$parameter")"; done))"
  else
    blocking_files=$(grep -lsE '^[[:space:]]*(blacklist[[:space:]]+acer[_-]wmi|install[[:space:]]+acer[_-]wmi)' /etc/modprobe.d/* /usr/lib/modprobe.d/* /run/modprobe.d/* | tr '\n' ' ')
    grep -qE 'blacklist=[^ ]*acer[_-]wmi' /proc/cmdline && blocking_files="$blocking_files kernel command line"
    echo "acer_wmi:     not loaded${blocking_files:+ (blocked by: $blocking_files)}"
  fi
  platform_profiles=""; for profile_dir in /sys/class/platform-profile/*; do [ -d "$profile_dir" ] && platform_profiles="$platform_profiles$(read_value "$profile_dir/name"): $(read_value "$profile_dir/choices") [$(read_value "$profile_dir/profile")]; "; done
  echo "profiles:     ${platform_profiles:-none}"
  fans=""; for fan_file in /sys/class/hwmon/hwmon*/fan*_input; do [ -r "$fan_file" ] && fans="$fans$(read_value "$(dirname "$fan_file")/name")/$(basename "$fan_file")=$(read_value "$fan_file") "; done
  echo "fans:         ${fans:-none visible}"
  batteries=""; for battery_dir in /sys/class/power_supply/BAT*; do
    [ -d "$battery_dir" ] || continue
    batteries="$batteries$(basename "$battery_dir") $(read_value "$battery_dir/capacity")% $(read_value "$battery_dir/status")"
    for threshold_name in charge_control_start_threshold charge_control_end_threshold charge_types; do
      [ -r "$battery_dir/$threshold_name" ] && batteries="$batteries, $threshold_name=$(read_value "$battery_dir/$threshold_name")"
    done
    batteries="$batteries; "
  done
  echo "battery:      ${batteries:-none}"
  keyboard_leds=$(ls -d /sys/class/leds/*kbd_backlight* 2>/dev/null | xargs -r -n1 basename | tr '\n' ' ')
  echo "kbd LED:      ${keyboard_leds:-none}"
  hid=$(grep -lsh '^HID_ID=.*:00001025:' /sys/bus/hid/devices/*/uevent | xargs -r -n1 dirname | xargs -r -n1 basename | tr '\n' ' ')
  echo "Acer HID:     ${hid:-none}"
  lighting=""; for lighting_file in kbd_rgb kbd_rgb_zones lightbar_rgb logo_rgb; do
    [ -r "/sys/devices/platform/acer-wmi-extras/$lighting_file" ] && lighting="$lighting$lighting_file=$(read_value "/sys/devices/platform/acer-wmi-extras/$lighting_file"); "
  done
  lighting_devices=$lighting
  [ -r /sys/module/acer_wmi_extras/parameters/lighting_set ] && lighting="${lighting}lighting_set=$(read_value /sys/module/acer_wmi_extras/parameters/lighting_set)"
  echo "lighting:     ${lighting:-none in acer-wmi-extras}"
  usb_keyboards=$(grep -lsiE '^HID_ID=0003:000004F2:00000117$' /sys/bus/hid/devices/*/uevent | xargs -r -n1 dirname | xargs -r -n1 basename | tr '\n' ' ')
  echo "USB RGB kbd:  ${usb_keyboards:-none (04F2:0117)}"
  # The test of acerctl's own commands writes, so it is not part of this
  # read-only report.
  if [ -n "$lighting_devices$usb_keyboards" ]; then
    echo "lighting test: RGB lighting found; with acerctl installed, please also run 'acerctl test lighting' and attach its report to the issue ($LIGHTING_TEST_URL)"
  fi
  echo "DMI type 170: $(describe_dmi_type_170)"
  other_tools_found=$(other_tools)
  echo "other tools:  ${other_tools_found:-none found}"
  echo
  echo "WMI devices:"
  for wmi_device in /sys/bus/wmi/devices/*; do
    [ -d "$wmi_device" ] || continue
    wmi_guid=$(read_value "$wmi_device/guid")
    driver=$(basename "$(readlink "$wmi_device/driver" 2>/dev/null)" 2>/dev/null)
    printf '  %s  %-16s %s\n' "$wmi_guid" "${driver:--}" "$(get_guid_name "$wmi_guid")"
  done
  echo
  echo "firmware probes: $probe_note"
} > "$OUT/summary.txt" 2>/dev/null

cat > "$OUT/README.txt" <<EOF
acerctl hardware report v$REPORT_VERSION. Every file can be opened with a text
editor except the raw firmware tables (acpi/*.dat, bmof-*.bin).

summary.txt         the short version; paste it into the issue
system.txt          kernel, distribution, Secure Boot, PCI/USB devices, modules
dmi.txt             model and BIOS identification (serials and UUIDs removed)
wmi.txt, bmof-*     WMI devices and the firmware's WMI class definitions
acpi/               DSDT and SSDT tables (MSDM, with the Windows key, is not copied)
acer_wmi.txt, platform_profile.txt, hwmon.txt, power_supply.txt, leds.txt,
misc.txt, input.txt, hid.txt, dmesg.txt
                    what the kernel already exposes for this laptop
probes.txt          read-only WMI calls (full report only)
issue-url.txt       link to a new "Hardware report" issue with the text fields filled in

Not collected: hostname, user name, serial numbers, UUIDs, MAC addresses.
EOF

# Last line of defense: mask anything shaped like a MAC address.
for report_file in "$OUT"/*.txt; do
  sed -i -E 's/([0-9A-Fa-f]{2}:){5}[0-9A-Fa-f]{2}/xx:xx:xx:xx:xx:xx/g' "$report_file"
done

# Issue link with the form's text fields already filled in (GitHub prefills
# input/textarea fields from the URL; only the archive is left to attach).
encode_url() {
  LC_ALL=C awk 'BEGIN { for (i = 0; i < 256; i++) ord[sprintf("%c", i)] = i }
    { s = (NR > 1 ? "\n" : "") $0; for (i = 1; i <= length(s); i++) { c = substr(s, i, 1)
        if (c ~ /[A-Za-z0-9._~-]/) printf "%s", c; else printf "%%%02X", ord[c] } }'
}
PRODUCT="$(read_value /sys/class/dmi/id/sys_vendor) $(read_value /sys/class/dmi/id/product_name)"
issue_link="$ISSUE_URL&title=$(printf 'Hardware report: %s' "$PRODUCT" | encode_url)"
issue_link="$issue_link&model=$(printf '%s' "$(read_value /sys/class/dmi/id/product_name)" | encode_url)"
SUMMARY_QUERY="&summary=$(encode_url < "$OUT/summary.txt")"
# Stay well below GitHub's URL limit (414 URI Too Long).
[ $(( ${#issue_link} + ${#SUMMARY_QUERY} )) -lt 7000 ] && issue_link="$issue_link$SUMMARY_QUERY"
printf '%s\n' "$issue_link" > "$OUT/issue-url.txt"

tar -czf "$OUT.tar.gz" -C "$DEST" "$NAME"
if [ -n "${SUDO_USER:-}" ]; then chown -R "$SUDO_USER": "$OUT" "$OUT.tar.gz"; fi
echo
cat "$OUT/summary.txt"
echo
echo "report: $OUT.tar.gz"
[ "$SHOULD_PROBE" = 1 ] || echo "tip: the full report ('sudo sh $0 --probes') adds the firmware calls, the most useful part"
command -v acerctl >/dev/null 2>&1 && echo "tip: 'acerctl test' tries acerctl's own features here; its report is what lists the model as tested"
echo "review it if you like, then open this link (model and summary already filled in)"
echo "and drag the .tar.gz into the form:"
echo
echo "$issue_link"
