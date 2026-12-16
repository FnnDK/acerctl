#!/bin/sh
# Signs, loads and exercises acer-wmi-extras. Run as root on the host.
# The writes are reversible and end in the current state (timeout 30 s, USB 30 %,
# LCD overdrive and the boot sound as they were, where the firmware has them).
set -u
MODULE_DIR=$(cd "$(dirname "$0")" && pwd)
KERNEL_DIR=/usr/src/kernels/$(uname -r)
DEVICE_DIR=/sys/devices/platform/acer-wmi-extras
rmmod acer_wmi_extras 2>/dev/null
"$KERNEL_DIR/scripts/sign-file" sha256 /etc/pki/akmods/private/private_key.priv /etc/pki/akmods/certs/public_key.der "$MODULE_DIR/acer-wmi-extras.ko" || exit 1
insmod "$MODULE_DIR/acer-wmi-extras.ko" || exit 1
sleep 0.5
dmesg | grep -E 'acer-wmi-extras' | tail -n 2
echo "--- attributes"; ls "$DEVICE_DIR" | grep -vE '^(driver|driver_override|modalias|power|subsystem|uevent|hwmon)$'
for attribute in kbd_backlight_timeout kbd_backlight_state usb_charging supported_profiles supported_profiles_mask lcd_overdrive boot_sound; do
  [ -e "$DEVICE_DIR/$attribute" ] && printf '%-26s = %s\n' "$attribute" "$(cat "$DEVICE_DIR/$attribute")"
done
HWMON_DIR=$(ls -d "$DEVICE_DIR"/hwmon/hwmon* 2>/dev/null | head -1)
if [ -n "$HWMON_DIR" ]; then
  echo "--- hwmon $(cat "$HWMON_DIR/name")"
  for hwmon_file in temp1_input in0_input curr1_input; do printf '%-12s = %s\n' "$hwmon_file" "$(cat "$HWMON_DIR/$hwmon_file" 2>&1)"; done
fi
echo "--- write test"
echo 0  > "$DEVICE_DIR/kbd_backlight_timeout" && printf 'timeout after 0  -> %s\n' "$(cat "$DEVICE_DIR/kbd_backlight_timeout")"
echo 30 > "$DEVICE_DIR/kbd_backlight_timeout" && printf 'timeout after 30 -> %s\n' "$(cat "$DEVICE_DIR/kbd_backlight_timeout")"
echo 20 > "$DEVICE_DIR/usb_charging" && printf 'usb after 20     -> %s\n' "$(cat "$DEVICE_DIR/usb_charging")"
echo 30 > "$DEVICE_DIR/usb_charging" && printf 'usb after 30     -> %s\n' "$(cat "$DEVICE_DIR/usb_charging")"
echo 15 > "$DEVICE_DIR/usb_charging" 2>/dev/null && echo "BUG: 15 accepted" || echo "usb 15 rejected (ok)"
# a 0/1 switch, where the firmware has it: flipped, then put back
flip_and_restore() {
  [ -e "$DEVICE_DIR/$1" ] || return 0
  initial=$(cat "$DEVICE_DIR/$1")
  echo $((1 - initial)) > "$DEVICE_DIR/$1" && printf '%s after %s -> %s\n' "$1" $((1 - initial)) "$(cat "$DEVICE_DIR/$1")"
  echo "$initial" > "$DEVICE_DIR/$1" && printf '%s after %s -> %s\n' "$1" "$initial" "$(cat "$DEVICE_DIR/$1")"
}
flip_and_restore lcd_overdrive
flip_and_restore boot_sound
echo "done"
