# Hardware reports

acerctl shows each feature only when the laptop's firmware offers it, so supporting a new model mostly means learning what its firmware exposes. `tools/survey.sh` collects exactly that, without access to the machine: you run it, review the result if you like, and attach it to a [Hardware report](https://github.com/FnnDK/acerctl/issues/new?template=hardware-report.yml) issue.

## Running it

```bash
git clone https://github.com/FnnDK/acerctl.git
cd acerctl
sudo sh tools/survey.sh
```

It first asks which report to make: **Full** (the default: press Enter) or **Files only**. It then takes a few seconds, prints a summary, writes `acer-report-<model>-<date>.tar.gz` in the current directory and prints a link to a new *Hardware report* issue with the model and the summary already filled in (also saved as `issue-url.txt`): open it and drag the `.tar.gz` into the form.

The full report also asks the firmware what it supports by calling about 90 **read-only** ("Get") WMI methods through the research module in `drivers/acer-wmi-lab`, which is built, loaded for the calls and unloaded at the end. This is the most useful part of the report (supported fans, sensors, modes, lighting, battery functions). It needs:

- `make`, a C compiler and the headers of the running kernel (`kernel-devel` on Fedora, `linux-headers-$(uname -r)` on Debian/Ubuntu, `linux-headers` on Arch);
- **Secure Boot off**, or a module signed with a key you have enrolled (MOK);
- no other Acer WMI module loaded (`linuwu_sense`, `facer`): concurrent WMI calls can corrupt each other's results on some firmware.

If the acerctl daemon is running, the script pauses it for the calls (`systemctl freeze acerd`) and resumes it right after, also when you interrupt the script with Ctrl+C. Nothing in its settings changes; the app and the tray just wait for those few seconds.

If something is missing, the script says what and still writes the rest of the report, which is useful on its own. The **Files only** report only reads files and needs nothing beyond a standard Linux install. `--probes` (full) and `--no-probes` (files only) skip the question.

On image-based systems without a compiler on the host (Fedora Silverblue, Bluefin, Kinoite…), build the module in a toolbox and pass it to the script:

```bash
toolbox run sh -c 'sudo dnf install -y gcc make kernel-devel-$(uname -r) && make -C drivers/acer-wmi-lab KDIR=/usr/src/kernels/$(uname -r)'
sudo sh tools/survey.sh --lab-module drivers/acer-wmi-lab/acer-wmi-lab.ko
```

## What is collected

| File | Contents |
|---|---|
| `summary.txt` | Model, BIOS/EC version, CPU/GPU, distribution, Secure Boot, what the kernel already exposes, DMI type 170 and whether it lists a keyboard backlight, the RGB lighting found (`acer-wmi-extras` attributes, a known USB keyboard), other Acer tools found (Linuwu-Sense, Div-Acer-Manager-Max, acer-predator-turbo), list of WMI devices, probe result |
| `dmi.txt` | Model and BIOS identification, including the Acer OEM DMI tables (types 170–172) |
| `wmi.txt`, `bmof-*.bin` | WMI devices and the firmware's own WMI class definitions (binary MOF) |
| `acpi/*.dat` | DSDT and SSDT tables (where the WMI methods are implemented) |
| `acer_wmi.txt`, `platform_profile.txt`, `hwmon.txt`, `power_supply.txt`, `leds.txt`, `input.txt`, `misc.txt`, `dmesg.txt` | What the kernel and its drivers already show for this laptop |
| `hid.txt` | HID devices (vendor:product, name) and their report descriptors (some models switch modes or lighting through the embedded controller's HID device) |
| `system.txt` | Kernel version, distribution, PCI/USB device list, loaded modules |
| `probes.txt` | Raw answers to the read-only firmware calls (full report only) |
| `issue-url.txt` | The prefilled issue link |

**Not collected:** hostname, user name, serial numbers, UUIDs (including the root filesystem UUID in the kernel command line), MAC addresses, Bluetooth addresses, and the ACPI `MSDM` table (which holds the Windows product key). Everything except the raw firmware tables is plain text you can open and check before sending.

## Safety

- The script never writes to the firmware and never changes a setting. The files-only report only reads files under `/sys` and `/proc` and runs standard tools (`dmidecode`, `lspci`, `lsusb`).
- The full report only calls methods whose names start with "Get", using the method IDs that `acer_wmi` and the public Acer Linux projects already use on many models. The research module stays loaded only during the calls, and a running `acerd` is paused, not restarted, for them.
- As with any software here, there is no warranty (see `LICENSE`).

## What happens next

We decode the firmware tables, compare them with the models already known and reply in the issue: which features can work right away, which need driver changes, and, if needed, a specific test to run. A test that changes a setting is only ever proposed with a format already validated on another model and a way to undo it.

## Testing acerctl on the laptop

The report above tells what the firmware offers; it does not try acerctl. Once acerctl is installed, `acerctl test` does, and its report is what moves a model to **Tested** in the README:

```bash
acerctl test                     # everything this laptop offers
acerctl test fans lighting       # only some areas (acerctl help lists them)
acerctl test --no-questions      # only what can be measured
```

**Settings → Test this laptop** in the app is the same test. Its card says whether the laptop was tested, keeps the last complete result, from the app or the terminal, and can send it later. It works from the running `acerd`, needs no root (the battery and display settings may ask for the administrator password) and takes a few minutes. The list shows every check and marks each one as it goes:

| Mark | Meaning |
|---|---|
| ✓ | measured, or you saw it work |
| ✗ | tried, and it does not work |
| ? | the firmware keeps the setting, but its effect was not seen (boot sound, a step or question you skipped) |
| – | not tried, with the reason (a mode whose step you skipped, calibration, which takes hours) |

What it measures: the CPU, GPU and battery readings; each mode, set and read back after two seconds; each fan, whose speed at 40 % has to fall well below full speed; the 80 % limit, which has to stop the charging. What it asks: whether the keyboard light goes out by itself, the lighting's colours, speed and direction, and a press of the Sense and Turbo keys.

Some checks need a step from you, which the test asks for near the end. It goes on by itself once the laptop sees it done, and any step can be skipped:

- **Charger out, then in again**: Eco only exists on battery, Quiet and Turbo only on the charger.
- **Battery at 80 %**, to see the limit hold (40 % for Turbo): the test waits while it charges and shows the charge. With the battery full it first waits on battery until it is below 98 %.
- **Laptop off, with a phone on the USB port**, for USB charging while off: do it after the test ends. The next `acerctl test`, or the card in Settings, asks whether the phone charged and completes the result. Until you answer or skip it, USB charging stays on if it was off.

Every setting goes back to what it was, also when you stop it (Ctrl+C, the Stop button or closing the app); the last line says so, or names what did not go back. A fan stays slow only during its own check, and none is slowed down with the CPU above 80 °C. With a scenario active, or during a battery calibration, the test does not start. A USB keyboard cannot be read, so when acerctl never set its lighting it is left plain white at half brightness.

The report (`acerctl-test-<model>-<date>.txt`, or **Copy report** in the app) has the model, BIOS, kernel, distribution, the acerctl version and the results; no host or user name, serial number or address. Send it as a [Test report](https://github.com/FnnDK/acerctl/issues/new?template=test-report.yml); the link acerctl prints, or **Open on GitHub**, fills the form in.

## Lighting test

acerctl writes the 4-zone keyboards, the light bars and the Predator PH16-71's USB keyboard with the formats [RaptorSense](https://github.com/aaronparayil/RaptorSense) confirmed on a PH16-71 and an AN515-57, and the Predator PH317-56's USB keyboard with the one an owner captured, but no laptop with RGB has run acerctl's own commands yet. When a report shows lighting (the summary's `lighting:` and `USB RGB kbd:` lines, followed by a `lighting test:` hint), please run `acerctl test lighting` and attach its report to the issue.

**The lid logo needs one more step.** Its format comes from one public project only, so the logo stays read-only: the app's Lighting page shows what it reads, with a notice that changes are off and a link here, and `acerctl light` marks it read-only. This script turns its changes on for the test only:

```bash
sudo sh tools/lighting-test.sh
```

It stops `acerd`, reloads `acer-wmi-extras` with `lighting_set=1`, runs `acerctl test lighting` with the logo included, adds what the firmware reported before and after, and reloads the module without the switch. Attach the `lighting-test-<model>-<date>.txt` it writes to the issue. To keep the logo's changes on afterwards, until a release turns them on: `echo 'options acer_wmi_extras lighting_set=1' | sudo tee /etc/modprobe.d/acerctl-lighting.conf`, then reboot.
