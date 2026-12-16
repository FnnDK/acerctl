#!/bin/sh
# Read-only health check of the kernel layer (run anywhere; no root needed).
set -eu
EXTRAS_DIR=/sys/devices/platform/acer-wmi-extras
echo "kernel: $(uname -r)"
echo "acer_wmi: predator_v4=$(cat /sys/module/acer_wmi/parameters/predator_v4 2>/dev/null) force_caps=$(cat /sys/module/acer_wmi/parameters/force_caps 2>/dev/null)"
for module in acer_wmi acer_wireless acer_wmi_battery acer_wmi_extras acer_wmi_lab; do [ -d "/sys/module/$module" ] && echo "loaded: $module" || echo "absent: $module"; done
profile_dir=$(ls -d /sys/class/platform-profile/platform-profile-* 2>/dev/null | head -1)
[ -n "$profile_dir" ] && echo "platform-profile: $(cat "$profile_dir/profile") [choices: $(cat "$profile_dir/choices")]" || echo "platform-profile: none"
for hwmon_dir in /sys/class/hwmon/hwmon*; do
  case "$(cat "$hwmon_dir/name" 2>/dev/null)" in
    acer) echo "hwmon acer: fan1=$(cat "$hwmon_dir/fan1_input") fan2=$(cat "$hwmon_dir/fan2_input") temp1=$(cat "$hwmon_dir/temp1_input") pwm=$(ls "$hwmon_dir" | grep -c '^pwm[0-9]$') pwm1_enable=$(cat "$hwmon_dir/pwm1_enable" 2>/dev/null)";;
    acer_battery) echo "hwmon acer_battery: temp=$(cat "$hwmon_dir/temp1_input") mV=$(cat "$hwmon_dir/in0_input") mA=$(cat "$hwmon_dir/curr1_input")";;
  esac
done
[ -d "$EXTRAS_DIR" ] && echo "extras: timeout=$(cat "$EXTRAS_DIR/kbd_backlight_timeout") kbd_on=$(cat "$EXTRAS_DIR/kbd_backlight_state") usb=$(cat "$EXTRAS_DIR/usb_charging") profiles=[$(cat "$EXTRAS_DIR/supported_profiles")] lcd_overdrive=$(cat "$EXTRAS_DIR/lcd_overdrive" 2>/dev/null || echo absent) boot_sound=$(cat "$EXTRAS_DIR/boot_sound" 2>/dev/null || echo absent)"
BATTERY_DIR=/sys/bus/wmi/drivers/acer-wmi-battery
[ -d "$BATTERY_DIR" ] && echo "battery: health_mode=$(cat "$BATTERY_DIR/health_mode") calibration=$(cat "$BATTERY_DIR/calibration_mode") temp=$(cat "$BATTERY_DIR/temperature")"
command -v systemctl >/dev/null && systemctl is-enabled acer-wmi-modules.service 2>/dev/null | sed 's/^/unit acer-wmi-modules: /'
command -v tuned-adm >/dev/null && tuned-adm active 2>/dev/null
exit 0
