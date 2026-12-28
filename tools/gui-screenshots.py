#!/usr/bin/env python3
"""Screenshots of the GUI for the README (docs/screenshots/<flavor>/).

Starts acerd on the session bus, stages it, runs the GUI under `wails dev`
in the chosen flavor and captures every page its menu shows through headless
Chrome (DevTools Protocol), then stops everything it started:

  python3 -I tools/gui-screenshots.py nitro             # simulated ANV15-52
  python3 -I tools/gui-screenshots.py predator          # simulated PH16-72 (keyboard, light bar, logo)
  python3 -I tools/gui-screenshots.py acer              # simulated Aspire AG15-71P (battery control only)
  python3 -I tools/gui-screenshots.py acer --dry-run    # this machine, read-only
  python3 -I tools/gui-screenshots.py predator --root daemon/internal/hw/testdata/models/PH16-71/root
                                                        # a fixture tree, read-only

Screenshots are always in English (a temporary XDG_CONFIG_HOME with
"lang": "en"; the user's settings are not touched), 1216x796 with the window's
transparent shadow margin. Simulated gaming models are staged like a real
machine in use: Performance mode, fans at max and three scenarios with App
Sync on (the AG15-71P has no modes, fans or keyboard for a scenario), and
the Predator's keyboard and light bar on (its logo is read-only and keeps
the simulated start). The Monitor page collects --monitor-wait seconds of
history and is shown on its 2 min window. Pages in EXTRA_SHOTS get more
captures: further down a long page, an open colour picker, a read-only
device with the toast of a change tried anyway, the app picker of a
scenario. `wails dev` also opens its own window on the desktop
meanwhile.

Needs: daemon/acerd and daemon/acerctl built (sh packaging/install-daemon.sh
build), wails, google-chrome (or chromium) and python3-websocket.
"""
import argparse, base64, json, os, shutil, signal, subprocess, sys, tempfile, time, urllib.request

ROOT_DIR = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
DEV_URL = 'http://localhost:34115/'
SCREENSHOT_SIZE_PX = (1216, 796)  # window 1180x760 + 18 px shadow margin on each side
# Staging of a simulated gaming model: (acerctl arguments...)
GAMING_STAGING = [
    ['scenario', 'save', 'Gaming', '--mode-ac', 'balanced-performance', '--mode-battery', 'balanced',
     '--fan', 'cpu=max', '--fan', 'gpu=max', '--kbd-timeout', '0',
     '--app', 'eldenring.exe', '--app', 'cyberpunk2077.exe', '--app', 'cs2'],
    ['scenario', 'save', 'Rendering', '--mode-ac', 'balanced-performance', '--fan', 'cpu=80', '--fan', 'gpu=70',
     '--app', 'blender'],
    ['scenario', 'save', 'Quiet', '--mode-ac', 'quiet', '--mode-battery', 'low-power',
     '--fan', 'cpu=auto', '--fan', 'gpu=auto', '--kbd-timeout', '30'],
    ['appsync', 'on'],
    ['scenario', 'apply', 'Gaming'],
]

LIGHTING_STAGING = [
    ['light', 'keyboard', 'wave', '--speed', '5', '--brightness', '100'],
    ['light', 'lightbar', 'breathing', '--color', '#00a2ff', '--speed', '3', '--brightness', '100'],
]


def without_keyboard_timeout(commands):
    """The staging for a model without a backlight timeout: scenarios leave it out."""
    def strip(arguments):
        kept = []
        for argument in arguments:
            if kept and kept[-1] == '--kbd-timeout':
                kept.pop()
            else:
                kept.append(argument)
        return kept
    return [strip(command) for command in commands]


# Simulated model of each flavor and the staging it gets.
SIMULATED_MACHINES = {
    'acer': ('AG15-71P', []),
    'nitro': ('ANV15-52', GAMING_STAGING),
    'predator': ('PH16-72', without_keyboard_timeout(GAMING_STAGING) + LIGHTING_STAGING),
}

# Pages that get more than their first screen: (file name suffix, JavaScript
# that sets the page up and returns whether the capture applies, JavaScript
# run after a pause or None: a panel to open, which a scroll would close).
EXTRA_SHOTS = {
    'lighting': [
        # the laptop drawing at the top, its cards below it (the last print shows the rest)
        ('-2', "(() => { const main = document.querySelector('main'), group = document.querySelector('[data-chassis-group]');"
               " if (!group || group.classList.contains('hidden')) return false;"
               " main.scrollTop += group.getBoundingClientRect().top - main.getBoundingClientRect().top"
               " - parseFloat(getComputedStyle(main).paddingTop); return true })()", None),
        # the end of the page, the last colour's picker open
        ('-color', "(() => { const main = document.querySelector('main'); main.scrollTop = main.scrollHeight;"
                   " return !!main.querySelector('.color-picker') })()",
                   "[...document.querySelectorAll('main .color-picker')].pop().click()"),
        # a device acerd keeps read-only (the logo): its card at the top, and
        # the toast of a change tried anyway
        ('-locked', "(() => { const main = document.querySelector('main'), note = main.querySelector('.light-locked');"
                    " if (!note) return false; const section = note.closest('[data-dev]');"
                    " main.scrollTop += section.closest('.card').getBoundingClientRect().top - main.getBoundingClientRect().top"
                    " - parseFloat(getComputedStyle(main).paddingTop);"
                    " const slider = section.querySelector('[data-bright]'); slider.value = 20;"
                    " slider.dispatchEvent(new Event('change')); return true })()", None),
    ],
    'scenarios': [
        # the app picker, from the first scenario's editor: the apps installed where the tool runs
        ('-apps', "(() => { const edit = document.querySelector('main [data-action=edit]');"
                  " if (!edit) return false; edit.click(); return true })()",
         "document.querySelector('.dialog [data-pick]').click()"),
    ],
    'settings': [
        # the laptop test's card at the top, the updates and About below it
        ('-2', "(() => { const main = document.querySelector('main'), card = main.querySelector('.device-test-card');"
               " main.scrollTop += card.getBoundingClientRect().top - main.getBoundingClientRect().top"
               " - parseFloat(getComputedStyle(main).paddingTop); return true })()", None),
    ],
}


def die(message):
    sys.exit('gui-screenshots: ' + message)


def has_session_bus_name(bus_name):
    reply = subprocess.run(['busctl', '--user', 'call', 'org.freedesktop.DBus', '/org/freedesktop/DBus',
                            'org.freedesktop.DBus', 'NameHasOwner', 's', bus_name], capture_output=True, text=True)
    return reply.stdout.strip() == 'b true'


def fetch_page_html():
    try:
        return urllib.request.urlopen(DEV_URL, timeout=2).read().decode('utf-8', 'replace')
    except OSError:
        return ''


def wait_for(is_ready, timeout_seconds, description):
    deadline = time.time() + timeout_seconds
    while time.time() < deadline:
        if is_ready():
            return
        time.sleep(1)
    die('timed out waiting for ' + description)


def capture_screenshots(output_dir, monitor_wait_seconds):
    import websocket  # python3-websocket
    chrome_binary = shutil.which('google-chrome') or shutil.which('chromium') or die('google-chrome or chromium not found')
    debugging_port = 9333
    chrome_profile_dir = tempfile.mkdtemp(prefix='gui-shots-chrome-')
    chrome_process = subprocess.Popen([chrome_binary, '--headless=new', f'--remote-debugging-port={debugging_port}',
                                       f'--user-data-dir={chrome_profile_dir}',
                                       f'--window-size={SCREENSHOT_SIZE_PX[0]},{SCREENSHOT_SIZE_PX[1]}', '--hide-scrollbars',
                                       '--no-first-run', '--disable-gpu', 'about:blank'],
                                      stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        targets = None
        for _ in range(50):
            try:
                targets = json.load(urllib.request.urlopen(f'http://127.0.0.1:{debugging_port}/json'))
                break
            except OSError:
                time.sleep(0.2)
        page_target = next(target for target in targets or [] if target['type'] == 'page')
        devtools_socket = websocket.create_connection(page_target['webSocketDebuggerUrl'], timeout=60, suppress_origin=True)
        last_request_id = 0

        def send_devtools_command(method, **params):
            nonlocal last_request_id
            last_request_id += 1
            devtools_socket.send(json.dumps({'id': last_request_id, 'method': method, 'params': params}))
            while True:
                message = json.loads(devtools_socket.recv())
                if message.get('id') == last_request_id:
                    if 'error' in message:
                        raise RuntimeError(message['error'])
                    return message.get('result', {})

        def evaluate_javascript(expression):
            return send_devtools_command('Runtime.evaluate', expression=expression, returnByValue=True).get('result', {}).get('value')

        send_devtools_command('Emulation.setDeviceMetricsOverride', width=SCREENSHOT_SIZE_PX[0], height=SCREENSHOT_SIZE_PX[1],
                              deviceScaleFactor=1, mobile=False)
        send_devtools_command('Emulation.setDefaultBackgroundColorOverride', color={'r': 0, 'g': 0, 'b': 0, 'a': 0})
        send_devtools_command('Page.enable')
        send_devtools_command('Page.navigate', url=DEV_URL + '#monitor')
        time.sleep(6)  # the page reloads once to pick up the language from settings.json
        language = evaluate_javascript('document.documentElement.lang')
        if language != 'en':
            die(f'the GUI came up in {language!r}, not English')
        pages = evaluate_javascript("[...document.querySelectorAll('[data-nav]')].filter(b => !b.classList.contains('hidden')).map(b => b.dataset.nav)")
        print('flavor', evaluate_javascript('document.documentElement.dataset.flavor'), 'pages', ','.join(pages))
        # `wails dev` also opens its own window, and the app keeps one sample
        # subscription for all its frontends: when that window is hidden it
        # turns the samples of this page off too. Keep asking for them.
        evaluate_javascript('setInterval(() => window.go.main.App.Monitor(1000), 1000)')
        evaluate_javascript("document.querySelector('[data-win] [data-value=\"120\"]')?.click()")
        print(f'collecting {monitor_wait_seconds} s of monitor history...', flush=True)
        time.sleep(monitor_wait_seconds)
        os.makedirs(output_dir, exist_ok=True)
        def write_screenshot(file_name):
            screenshot = send_devtools_command('Page.captureScreenshot', format='png')
            screenshot_path = os.path.join(output_dir, file_name + '.png')
            with open(screenshot_path, 'wb') as screenshot_file:
                screenshot_file.write(base64.b64decode(screenshot['data']))
            print('wrote', os.path.relpath(screenshot_path, ROOT_DIR))

        for page_name in pages:
            evaluate_javascript(f"location.hash = '#{page_name}'")
            time.sleep(3)
            evaluate_javascript('document.activeElement && document.activeElement.blur()')
            write_screenshot(page_name)
            for suffix, set_up, then in EXTRA_SHOTS.get(page_name, []):
                if not evaluate_javascript(set_up):
                    continue
                time.sleep(1)
                if then:
                    evaluate_javascript(then)
                    time.sleep(1)
                write_screenshot(page_name + suffix)
                # nothing may stay open over the next capture: a window blur
                # closes an open popover (colour picker, dropdown), Esc the
                # topmost dialog
                evaluate_javascript("window.dispatchEvent(new Event('blur'));"
                                    " for (let i = 0; i < 5 && document.querySelector('.dialog'); i++)"
                                    " document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))")
        devtools_socket.close()
    finally:
        chrome_process.terminate()
        chrome_process.wait()
        shutil.rmtree(chrome_profile_dir, ignore_errors=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__.split('\n')[0])
    parser.add_argument('flavor', choices=sorted(SIMULATED_MACHINES))
    parser.add_argument('--dry-run', action='store_true', help="use this machine's hardware read-only instead of a simulated model")
    parser.add_argument('--root', help='use this fixture tree read-only instead of a simulated model '
                                       '(daemon/internal/hw/testdata/models/<model>/root)')
    parser.add_argument('--out', help='output directory (default: docs/screenshots/<flavor>)')
    parser.add_argument('--monitor-wait', type=int, default=95, help='seconds of Monitor history before capturing (default 95)')
    options = parser.parse_args()
    output_dir = options.out or os.path.join(ROOT_DIR, 'docs', 'screenshots', options.flavor)
    acerd_path, acerctl_path = os.path.join(ROOT_DIR, 'daemon', 'acerd'), os.path.join(ROOT_DIR, 'daemon', 'acerctl')
    wails_path = shutil.which('wails') or os.path.expanduser('~/go/bin/wails')
    for binary_path in (acerd_path, acerctl_path, wails_path):
        if not os.access(binary_path, os.X_OK):
            die(f'{binary_path} not found (see the requirements in the header)')
    if has_session_bus_name('io.github.fnndk.Acerd1'):
        die('an acerd already runs on the session bus; stop it first')
    if fetch_page_html():
        die(f'something already serves {DEV_URL}; stop the other wails dev first')

    temp_dir = tempfile.mkdtemp(prefix='gui-shots-')
    config_dir = os.path.join(temp_dir, 'config')
    os.makedirs(os.path.join(config_dir, 'acerctl'))
    with open(os.path.join(config_dir, 'acerctl', 'settings.json'), 'w') as settings_file:
        json.dump({'lang': 'en'}, settings_file)
    environment = dict(os.environ, XDG_CONFIG_HOME=config_dir, ACERCTL_SESSION='1', ACERCTL_FLAVOR=options.flavor)
    environment['PATH'] = environment.get('PATH', '') + os.pathsep + os.path.dirname(wails_path)

    daemon_arguments = [acerd_path, '--session', '--no-polkit', '--state', os.path.join(temp_dir, 'state.json')]
    simulated_model, staging_commands = SIMULATED_MACHINES[options.flavor]
    is_staged = not options.dry_run and not options.root
    if options.root:
        daemon_arguments += ['--root', os.path.abspath(options.root), '--dry-run']
    else:
        daemon_arguments += ['--dry-run'] if options.dry_run else ['--simulate', simulated_model]
    daemon_log = open(os.path.join(temp_dir, 'acerd.log'), 'w')
    daemon_process = subprocess.Popen(daemon_arguments, stdout=daemon_log, stderr=daemon_log)
    wails_process = None
    try:
        wait_for(lambda: has_session_bus_name('io.github.fnndk.Acerd1'), 20, 'acerd')
        if is_staged:
            for stage_arguments in staging_commands:
                subprocess.run([acerctl_path, '--session'] + stage_arguments, check=True, stdout=subprocess.DEVNULL)
        subprocess.run([acerctl_path, '--session', 'status'], check=True)
        print('starting wails dev (it also opens a window)...', flush=True)
        wails_process = subprocess.Popen([wails_path, 'dev', '-tags', 'webkit2_41'], cwd=os.path.join(ROOT_DIR, 'gui'),
                                         env=environment, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                         start_new_session=True)
        wait_for(lambda: f'data-flavor="{options.flavor}"' in fetch_page_html(), 300, 'wails dev')
        capture_screenshots(output_dir, options.monitor_wait)
    finally:
        if wails_process:
            os.killpg(wails_process.pid, signal.SIGTERM)
            wails_process.wait()
        daemon_process.terminate()
        daemon_process.wait()
        shutil.rmtree(temp_dir, ignore_errors=True)


if __name__ == '__main__':
    main()
