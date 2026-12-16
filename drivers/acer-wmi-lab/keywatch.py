#!/usr/bin/env python3
"""Watch input key events, raw scancodes, Acer HID reports, platform_profile and
the kernel log while a key is pressed.
Run as root on the host:  sudo python3 -I drivers/acer-wmi-lab/keywatch.py [seconds]
Press the key under test (and nothing else) while it runs: EV_KEY lines show the
keycode, MSC_SCAN lines the raw scancode (what a hwdb entry maps), and 'hidraw'
lines the input reports of Acer (1025) HID devices, which carry vendor events
that never become key events."""
import glob, os, select, struct, sys, time, subprocess

watch_seconds = int(sys.argv[1]) if len(sys.argv) > 1 else 15
EV_KEY, EV_MSC, MSC_SCAN = 1, 4, 4
INPUT_EVENT_FORMAT = 'llHHi'  # struct input_event on x86_64
INPUT_EVENT_SIZE_BYTES = struct.calcsize(INPUT_EVENT_FORMAT)

def read_input_device_name(event_path):
    event_node = os.path.basename(event_path)
    try:
        return open(f'/sys/class/input/{event_node}/device/name').read().strip()
    except OSError:
        return '?'

input_devices = {}
for event_path in sorted(glob.glob('/dev/input/event*')):
    try:
        file_descriptor = os.open(event_path, os.O_RDONLY | os.O_NONBLOCK)
    except OSError:
        continue
    input_devices[file_descriptor] = (event_path, read_input_device_name(event_path))

hidraw_nodes = {}
for hidraw_dir in sorted(glob.glob('/sys/class/hidraw/hidraw*')):
    try:
        uevent = open(hidraw_dir + '/device/uevent').read()
    except OSError:
        continue
    if ':00001025:' not in uevent:
        continue
    hidraw_path = '/dev/' + os.path.basename(hidraw_dir)
    try:
        hidraw_nodes[os.open(hidraw_path, os.O_RDONLY | os.O_NONBLOCK)] = hidraw_path
    except OSError:
        pass

PLATFORM_PROFILE_PATH = '/sys/class/platform-profile/platform-profile-0/profile'
def read_platform_profile():
    try: return open(PLATFORM_PROFILE_PATH).read().strip()
    except OSError: return 'n/a'

start_time = time.time()
last_profile = read_platform_profile()
print(f'watching {len(input_devices)} input devices and {len(hidraw_nodes)} Acer hidraw nodes for {watch_seconds}s; platform_profile={last_profile}')
print('press the key now...')
while time.time() - start_time < watch_seconds:
    readable_fds, _, _ = select.select(list(input_devices) + list(hidraw_nodes), [], [], 0.25)
    for file_descriptor in readable_fds:
        if file_descriptor in hidraw_nodes:
            try:
                report = os.read(file_descriptor, 128)
            except OSError:
                continue
            print(f'  {time.time()-start_time:6.2f}s  hidraw {hidraw_nodes[file_descriptor]}  {report.hex(" ")}')
            continue
        try:
            data = os.read(file_descriptor, INPUT_EVENT_SIZE_BYTES * 64)
        except OSError:
            continue
        for offset in range(0, len(data) - INPUT_EVENT_SIZE_BYTES + 1, INPUT_EVENT_SIZE_BYTES):
            seconds, microseconds, event_type, code, value = struct.unpack_from(INPUT_EVENT_FORMAT, data, offset)
            event_path, device_name = input_devices[file_descriptor]
            if event_type == EV_KEY:
                print(f'  {time.time()-start_time:6.2f}s  {device_name!r:32} {event_path}  keycode={code} value={value}')
            elif event_type == EV_MSC and code == MSC_SCAN:
                print(f'  {time.time()-start_time:6.2f}s  {device_name!r:32} {event_path}  MSC_SCAN=0x{value & 0xffffffff:x}')
    current_profile = read_platform_profile()
    if current_profile != last_profile:
        print(f'  {time.time()-start_time:6.2f}s  platform_profile changed: {last_profile} -> {current_profile}')
        last_profile = current_profile
print('--- kernel log (last 10 s) ---')
subprocess.run(['sh', '-c', 'dmesg | tail -n 8'])
