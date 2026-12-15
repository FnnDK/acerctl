#!/usr/bin/env python3
"""Read-only queries to the EC's vendor HID channel (report 0xA0 of 1025:174B).

Newer non-gaming Acer laptops (e.g. Aspire AG15-71P) expose operating modes and
battery settings through the EC's HID-over-I2C device 1025:174B instead of WMI.
Commands go out as a 65-byte feature report (report ID 0xA0) and the answer is
read back with a get-feature on the same report ID:

  request:  A0 | 00 A0 | id(lo) id(hi) | sub | args...
  response: A0 | status(lo) status(hi) (0xE000 = OK) | id echo (2 bytes) | data...

Only query sub-functions are sent: everything that sets a value (sub 0x01) is
refused, except for id 0x0008, where the sub byte selects what to read. The
battery serial number in the battery information answer is masked.
Run as root on the host:

  sudo python3 -I tools/ec-hid-probe.py             # all queries
  sudo python3 -I tools/ec-hid-probe.py -n          # print requests, touch nothing
  sudo python3 -I tools/ec-hid-probe.py -o out.txt  # also save the output
"""
import argparse, fcntl, glob, os, sys, time

VENDOR_ID, PRODUCT_ID = 0x1025, 0x174B
REPORT_ID = 0xA0
REPORT_SIZE_BYTES = 65      # report ID + 64 bytes
STATUS_OK = 0xE000

# (label, command id, sub-function, arguments).
QUERIES = [
    ('HID spec version',             0x0000, 0x00, []),
    ('battery boost status',         0x0000, 0x02, [0, 0, 0]),
    ('AC status',                    0x0000, 0x03, [0, 0, 0]),
    ('OC profile capability',        0x0000, 0x04, [0, 0, 0]),
    ('system usage mode capability', 0x0000, 0x05, [0, 0, 0]),
    ('system usage mode limit',      0x0000, 0x06, [0, 0, 0]),
    ('PD adaptor capability',        0x0000, 0x07, [0, 0, 0]),
    ('current system usage mode',    0x0001, 0x02, [0, 0, 0]),
    ('fan table capability',         0x0004, 0x02, [0, 0, 0]),
    ('fan control status',           0x0004, 0x02, [0, 0, 2]),
    # The last argument (battery index?) is not confirmed.
    ('battery information',          0x0B00, 0x02, [0, 0, 0]),
    ('battery boundary',             0x0B03, 0x02, [0, 0, 0]),
    # Not confirmed on hardware yet: expected layouts are in the summary code.
    ('OC profile',                   0x0002, 0x02, [0]),
    ('keyboard backlight',           0x000A, 0x02, [2]),   # device 2
    ('panel DFR mode',               0x000A, 0x02, [3]),   # device 3
    ('system health 1',              0x0008, 0x01, [0]),
    ('system health 2',              0x0008, 0x02, [0]),
    ('BSOC table row 1',             0x000B, 0x02, [1, 1]),
]

# Commands whose sub byte 0x01 is a read selector rather than a set.
SUB1_READ_COMMAND_IDS = {0x0008}
# Commands sent with the unused bytes set to 0xFF instead of 0x00.
FF_PADDED_COMMAND_IDS = {0x000B}

# Modes offered at each capability level (byte 5 of the capability answer).
# The byte each mode takes in the set command is not confirmed yet.
MODES_BY_CAPABILITY_LEVEL = {
    0: 'Normal', 1: 'Normal', 2: 'Normal',
    3: 'Silent, Normal, Performance',
    4: 'Silent, Normal, Performance, Turbo',
    5: 'Eco, Silent, Normal, Performance, Turbo',
}


def build_ioctl_request(number, size_bytes):
    # _IOC(_IOC_READ | _IOC_WRITE, 'H', number, size_bytes)
    return (3 << 30) | (size_bytes << 16) | (ord('H') << 8) | number


HIDIOCSFEATURE = build_ioctl_request(0x06, REPORT_SIZE_BYTES)
HIDIOCGFEATURE = build_ioctl_request(0x07, REPORT_SIZE_BYTES)


def find_device():
    wanted_hid_id = 'HID_ID=0018:%08X:%08X' % (VENDOR_ID, PRODUCT_ID)
    for hidraw_dir in sorted(glob.glob('/sys/class/hidraw/hidraw*')):
        try:
            uevent = open(hidraw_dir + '/device/uevent').read()
            report_descriptor = open(hidraw_dir + '/device/report_descriptor', 'rb').read()
        except OSError:
            continue
        if wanted_hid_id in uevent.upper().split('\n') and b'\x85' + bytes([REPORT_ID]) in report_descriptor:
            return '/dev/' + os.path.basename(hidraw_dir)
    return None


def build_request(command_id, sub_function, arguments):
    if sub_function == 0x01 and command_id not in SUB1_READ_COMMAND_IDS:
        raise ValueError('set sub-functions are not allowed')
    buffer = bytearray([0xFF if command_id in FF_PADDED_COMMAND_IDS else 0x00] * REPORT_SIZE_BYTES)
    body = [REPORT_ID, 0x00, 0xA0, command_id & 0xFF, command_id >> 8, sub_function] + arguments
    buffer[:len(body)] = bytes(body)
    return buffer


def format_hex(data):
    return ' '.join('%02x' % byte_value for byte_value in data)


def read_u16_le(data, offset):
    return data[offset] | data[offset + 1] << 8


def main():
    parser = argparse.ArgumentParser(description=__doc__.split('\n')[0])
    parser.add_argument('-d', '--device', help='hidraw node (default: autodetect %04X:%04X)' % (VENDOR_ID, PRODUCT_ID))
    parser.add_argument('-n', '--dry-run', action='store_true', help='print the requests only')
    parser.add_argument('-o', '--output', help='also write the output to this file')
    options = parser.parse_args()

    output_lines = []
    def emit_line(line=''):
        print(line)
        output_lines.append(line)

    device_path = options.device or find_device()
    emit_line('acerctl ec-hid-probe, %s' % time.strftime('%Y-%m-%d %H:%M:%S'))
    try:
        emit_line('model: %s' % open('/sys/class/dmi/id/product_name').read().strip())
    except OSError:
        pass
    emit_line('device: %s' % (device_path or 'not found'))
    if not device_path and not options.dry_run:
        emit_line('no hidraw node for %04X:%04X with report 0x%02X' % (VENDOR_ID, PRODUCT_ID, REPORT_ID))
        return 1

    file_descriptor = None if options.dry_run else os.open(device_path, os.O_RDWR)
    answers = {}
    try:
        for label, command_id, sub_function, arguments in QUERIES:
            request = build_request(command_id, sub_function, arguments)
            emit_line('\n### %s (id 0x%04X, sub 0x%02X)' % (label, command_id, sub_function))
            emit_line('  >> %s' % format_hex(request[:12]))
            if file_descriptor is None:
                continue
            try:
                fcntl.ioctl(file_descriptor, HIDIOCSFEATURE, bytes(request))
                time.sleep(0.02)   # give the EC time to prepare the answer
                response = bytearray(REPORT_SIZE_BYTES)
                response[0] = REPORT_ID
                fcntl.ioctl(file_descriptor, HIDIOCGFEATURE, response)
            except OSError as error:
                emit_line('  error: %s' % error)
                continue
            status = response[1] | response[2] << 8
            echo = response[3] | response[4] << 8
            if command_id == 0x0B00:
                response[32:34] = b'\0\0'   # battery serial number, kept out of reports
            for i in range(0, REPORT_SIZE_BYTES, 24):
                emit_line('  %s %s' % ('<<' if i == 0 else '  ', format_hex(response[i:i + 24])))
            emit_line('  status 0x%04X%s, id echo 0x%04X%s, data[5..]: %s' % (
                status, ' (OK)' if status == STATUS_OK else '',
                echo, '' if echo == command_id else ' (mismatch)', format_hex(response[5:13])))
            if status == STATUS_OK:
                answers[label] = response
            time.sleep(0.05)
    finally:
        if file_descriptor is not None:
            os.close(file_descriptor)

    current_mode_response = answers.get('current system usage mode')
    battery_response = answers.get('battery information')
    battery_boundary_response = answers.get('battery boundary')
    if answers:
        emit_line('\n## summary')
    is_new_layout = False
    version_response = answers.get('HID spec version')
    if version_response:
        # The version is u16 5-6 when bytes 7-8 are 0xFFFF, otherwise u16 7-8
        # (with byte 5 = 0, the sub echo). Shown as low byte . high byte.
        # Expected: from 0.6 on, or with a non-zero low byte, the id 0x0000
        # answers echo the sub in byte 5 and carry the value in bytes 7-8
        # instead of 5-6 (the Aspire AG15-71P, old layout, has 00 04 in 5-6).
        version = (read_u16_le(version_response, 5) if read_u16_le(version_response, 7) == 0xFFFF else
                   read_u16_le(version_response, 7) if version_response[5] == 0 else None)
        if version is None:
            emit_line('data version: unrecognized answer')
        else:
            is_new_layout = (version & 0xFF) != 0 or version >> 8 > 5
            emit_line('data version: %d.%d (0x%04X) -> %s layout for id 0x0000 answers' % (
                version & 0xFF, version >> 8, version, 'new' if is_new_layout else 'old'))
    sub_function_by_label = {query[0]: query[2] for query in QUERIES}

    def read_system_value(label):
        system_response = answers.get(label)
        if system_response is None:
            return None
        if is_new_layout:
            return read_u16_le(system_response, 7) if system_response[5] == sub_function_by_label[label] else None
        return read_u16_le(system_response, 5)

    level = read_system_value('system usage mode capability')
    if level is not None:
        emit_line('mode capability level: %d -> %s' % (level, MODES_BY_CAPABILITY_LEVEL.get(level, 'unknown level')))
    if current_mode_response:
        emit_line('current mode byte: 0x%02X' % current_mode_response[5])
    for label in ('battery boost status', 'AC status', 'OC profile capability',
                  'system usage mode limit', 'PD adaptor capability'):
        # AC status: 0x04 on the charger and 0x00 on battery on the Aspire AG15-71P.
        value = read_system_value(label)
        if value is not None:
            emit_line('%s: 0x%04X' % (label, value))
    if battery_response:
        # Smart Battery registers as LE u16, offsets matched against
        # /sys/class/power_supply and the WMI battery readings on the Aspire
        # AG15-71P. Byte 32 (serial number) is masked above. The current is
        # positive while discharging (no sign convention seen yet for charging).
        read_battery_u16 = lambda offset: battery_response[offset] | battery_response[offset + 1] << 8
        current_milliamps = read_battery_u16(14) - 0x10000 if read_battery_u16(14) & 0x8000 else read_battery_u16(14)
        emit_line('battery: %d mV, %d mA, %d mAh remaining, %d mAh full, %.1f °C' % (
            read_battery_u16(12), current_milliamps, read_battery_u16(16), read_battery_u16(20),
            read_battery_u16(10) / 10 - 273.15))
        emit_line('battery design: %d mAh, %d mV; cells: %s mV' % (
            read_battery_u16(26), read_battery_u16(28), ' '.join(str(read_battery_u16(offset)) for offset in (36, 38, 40))))
    if battery_boundary_response:
        # Enabled flag, upper and lower limit (only zeros seen so far).
        emit_line('battery boundary: enabled=%d upper=%d lower=%d' % (
            battery_boundary_response[7] == 1, battery_boundary_response[8], battery_boundary_response[9]))

    # Expected layouts below are not confirmed on hardware yet.
    oc_profile_response = answers.get('OC profile')
    if oc_profile_response:
        # Twelve fields of unknown meaning: byte 6, u16 7..15, bytes 17..19, u16 20..24.
        fields = ([oc_profile_response[6]] + [read_u16_le(oc_profile_response, offset) for offset in (7, 9, 11, 13, 15)] +
                  list(oc_profile_response[17:20]) + [read_u16_le(oc_profile_response, offset) for offset in (20, 22, 24)])
        emit_line('OC profile fields: %s' % ' '.join(str(field) for field in fields))
    keyboard_backlight_response = answers.get('keyboard backlight')
    if keyboard_backlight_response and keyboard_backlight_response[6] == 2:
        # Device 2: u16 7-8 a flag (1 when set), 9-10 brightness, 11-12 auto-off in seconds.
        emit_line('keyboard backlight: flag=%d brightness=%d auto-off=%d s' % (
            read_u16_le(keyboard_backlight_response, 7), read_u16_le(keyboard_backlight_response, 9),
            read_u16_le(keyboard_backlight_response, 11)))
    panel_dfr_response = answers.get('panel DFR mode')
    if panel_dfr_response and panel_dfr_response[6] == 3:
        # Device 3: u16 7-8 the mode (1 or 2, meaning unknown).
        emit_line('panel DFR mode: %d' % read_u16_le(panel_dfr_response, 7))
    for label, offset in (('system health 1', 6), ('system health 2', 8)):
        health_response = answers.get(label)
        if health_response:
            emit_line('%s: 0x%04X' % (label, read_u16_le(health_response, offset)))
    bsoc_response = answers.get('BSOC table row 1')
    if bsoc_response:
        # Byte 6 row count and byte 7 row echo (order not certain), then charge
        # in %, current in units of 100 mA and power in units of 1 W.
        emit_line('BSOC table row 1: bytes 6-7 %s, %d %%, %d mA, %d mW' % (
            format_hex(bsoc_response[6:8]), bsoc_response[8], bsoc_response[9] * 100, bsoc_response[10] * 1000))

    if options.output:
        with open(options.output, 'w') as output_file:
            output_file.write('\n'.join(output_lines) + '\n')
    return 0


if __name__ == '__main__':
    sys.exit(main())
