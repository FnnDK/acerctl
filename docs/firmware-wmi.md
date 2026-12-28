# Acer "Sense" firmware: WMI interfaces, EC and capabilities

Technical reference for what the BIOS of an Acer Nitro/Predator exposes to the operating system and how much of it Linux already covers. Reference machine: **Acer Nitro ANV15-52** (BIOS V1.31, i7-13620H, RTX 4060), kernel 7.2.9. Sources: the machine's own ACPI tables and BMOF blobs (`DSDT`, `SSDT10`, decoded with `iasl` and `bmf2mof`), kernel source (`drivers/platform/x86/acer-wmi.c`, `drivers/platform/wmi/core.c`, v7.2), the [Linuwu-Sense](https://github.com/0x7375646F/Linuwu-Sense) and [acer-wmi-battery](https://github.com/frederik-h/acer-wmi-battery) projects, and calls made with the `drivers/acer-wmi-lab` research module.

## 1. What Linux already covers on this machine

| Feature | Path | Notes |
|---|---|---|
| Thermal modes | `acer_wmi predator_v4=1` → `/sys/class/platform-profile/` | The driver lists 5 fixed profiles (`low-power quiet balanced balanced-performance performance`) without reading the firmware mask; this model has only 4 (see §7). Linux `performance` = Acer Turbo. |
| Fan RPM, temperatures | hwmon `acer` (`fan1`=CPU, `fan2`=GPU, `temp1` CPU, `temp2` GPU, `temp3` external) | GPU reads 0 while the dGPU is powered off. |
| Manual/max fan | hwmon `acer` `pwm1`/`pwm2` + `pwm*_enable` (0 max, 1 manual, 2 auto) | Only with the `.pwm` quirk or `force_caps=0x1C26` (bits wireless, bluetooth, function-mode, profile, hwmon, pwm). The model is not in the driver's DMI table. |
| Airplane mode key | `acer_wireless` (ACPI `10251229`) + `acer_wmi` rfkill | — |
| Sense key (NitroSense button) | PS/2 keyboard, scancode `0xF5` → `KEY_PROG1` (148) via systemd hwdb | **Not** a WMI event on this model; up to user space. |
| Turbo / mode key | none on this model | On the Predators it is a WMI event that `acer_wmi` acts on (§14). |
| Fn hotkeys | EC `_Qxx` → `HKEV` → WMI event `676AA15E…` handled by `acer_wmi` (0x84 = keyboard backlight toggle, 0x61/0x62/0x63 brightness) | — |
| 80 % charge limit, calibration, battery temperature | `acer-wmi-battery` (battery GUID, methods 19/20/21) | Out-of-tree module, coexists with `acer_wmi`. |
| Audio, Wi-Fi, GPU | `sof-hda-dsp` + Realtek, `mt7921`, `nvidia`/`i915` | — |

## 2. BIOS WMI classes (BMOF, "Version 2.93")

| Class | GUID | ACPI method | Methods |
|---|---|---|---|
| **AcerGamingFunction** | `7A4DDFE7-5B5D-40B4-8595-4408E0CC7F56` | `WMBH` | 1 SetGamingProfile(u64) · 2 SetGamingLED(u8[16]) · 3 GetGamingProfile(u32→u64) · 4 GetGamingLED · 5 GetGamingSysInfo(u32→u64) · 6/7 Set/GetGamingRgbKb · 8/9 Set/GetGamingProfileSetting · 10/11 Set/GetGamingLEDBehavior · 12/13 Set/GetGamingLEDColor · 14/15 Set/GetGamingFanBehavior · 16/17 Set/GetGamingFanSpeed · 18/19 Set/GetGamingFanTable · 20/21 Set/GetGamingKBBacklight(u8[16]) · 22/23 Set/GetGamingMiscSetting · 24/25 Set/GetCPUOverclockingProfile(u8 + u8[512]) |
| **BatteryControl** | `79772EC5-04B1-4BFD-843C-61E7F77B6CC9` | `WMBE` | 19 GetBattInfoInterface(SBS index, battery→u32) · 20 GetBatteryHealthControlStatus · 21 SetBatteryHealthControl · 22/23 Get/SetBatteryFunctionData (adaptive charging, "BAC") |
| **APGeAction** | `61EF69EA-865C-4BC3-A502-A0DEBA0CB531` | `WMAA` | 1 SetFunction(u64→u32) · 2 GetFunction(u32→u64). This is the `WMID_GUID3` that `acer_wmi` uses for Wi-Fi/Bluetooth status on every Acer. |
| AcerGenericMethod | `1EA0BC57-521E-461B-A7A9-5D36F141A82A` | `WMAE` | Set/GetFunction, GetStorageInformation |
| UtilityFunction | `FE1DBBDA-3014-4856-870C-5B3A744BF341` | `WMBL` | passwords, BIOS settings, 11/12 Get/SetLedIndicator, diagnostics |
| BIOSSetting / AcerBiosConfigurationTool / MethodForPowerShell | `F75F5666…` / `4BB53443…` / `48E699DB…` | `WMBK`/`WMAC`/`WMBP` | BIOS settings (out of scope) |
| Events | `676AA15E…` (APGeEvent), `A9D77EF6…`, `2E6B3CE2…` | `_WED` | `EventDetail[8]` |

## 3. How the firmware implements it

- **Almost everything is SMM.** `WMBH` copies the input buffer to `WMIB`, the method id to `MTID` and triggers an SMI (port `PSSP`, value 0xD0). The fan, keyboard and settings logic lives in the firmware, not in AML — buffer formats can only be found by experiment.
- **Exception: sensors.** Method 5 (`GetGamingSysInfo`) calls `EC0.GGSI`: cmd 0 → mask of supported sensors (`0x0227` = ids 1, 2, 3, 6, 10), cmd 1 → reading (index in byte 1: 1 CPU temp `CTMP`, 2 CPU fan `CPUF`, 3 external temp `ETP2`, 6 GPU fan `GPUF`, 10 GPU temp `GTMP`), cmd 2 → AC status (`BTST`). This is the path `acer_wmi`'s hwmon uses.
- **The thermal profile also reprograms the GPU.** `SetGamingMiscSetting` with index 0x0B adjusts DPTF in AML (`ODV0`, `Notify(\_SB.IETM, 0x88)`) and the NVIDIA `NPCF` controller (`AMAT`/`ATPP`/`ACBT` from the tables `M1*` quiet, `M2*` balanced, `M3*` performance, `M5*` eco; `NVWM`=1 in quiet/eco). There is no table for Turbo (5) on this model.
- **And the processor's power limits** (measured on the ANV15-52, i7-13620H, on AC, 2026-12-28, one mode at a time through `acerd`): the firmware rewrites the package limits in MMIO (`/sys/class/powercap/intel-rapl-mmio:0`), the sustained one (PL1) and the short-term one (PL2). The result is the same with `thermald` stopped, so it does not come from Linux. The MSR copy (`intel-rapl:0`) does not follow the mode; the lower of the two applies. These are the limits set, not the power drawn under load.

  | Mode | PL1 | PL2 |
  |---|---|---|
  | `quiet` | 35 W | 64 W |
  | `balanced` | 45 W | 115 W |
  | `balanced-performance` | 55 W | 115 W |

  The CPU's energy preference (`energy_performance_preference`: `power`, `balance_performance`, `performance`) changes too, but through the sync with tuned-ppd (`docs/api-dbus.md` §11).
- **Memory-mapped EC RAM** (`OperationRegion (ERAM, SystemMemory, 0xFE708500, 0x100)`): `KBBL` 0x48.0 (keyboard backlight on), `BTST` 0x48.5 (AC), `ETP2` 0x52, `FANT` 0x54 (4 bits), `CTMP` 0x58, `GTMP` 0x59, `CPUF` 0x5C (16 bits), `KBST` 0x69.1, `GPUF` 0x6A, `ACTP` 0x6D, `BTMD` 0x70, `NPWM` 0xF5. Direct access would require `ioremap`; prefer WMI.
- **Response convention:** little-endian buffers with **byte 0 = status** (0 ok, 1 not supported, 2 invalid parameter) and the value in the following bytes.

## 4. AcerGamingFunction — known formats

| Method | Input | Output / semantics |
|---|---|---|
| 5 GetGamingSysInfo | byte 0 = cmd (0/1/2), byte 1 = sensor index | cmd 0: mask in bytes 3-4; cmd 1: value in bytes 1-2 (temp °C; 16-bit RPM); cmd 2: AC in byte 5 |
| 23 GetGamingMiscSetting | byte 0 = index | byte 1 = value. Indexes that respond on this model: 0x07 (0xFF), 0x08 (1), **0x0A profile mask**, **0x0B current profile**. 1-6, 9, 12, 13, 15, 16 → not supported; 0, 14, 17+ → invalid. (0x05/0x07 = OC in `acer-wmi`; 0x06 = boot animation and sound, §4.1 — not supported here.) |
| 22 SetGamingMiscSetting | byte 0 = index, byte 1 = value | profile: 0 quiet, 1 balanced, 4 performance, 5 turbo, 6 eco; 0x06 boot animation and sound: 1 on, 0 off (§4.1) |
| 15 GetGamingFanBehavior | u16 fan bitmap (**id 1 = bit 0, id 4 = bit 3**) | byte 1: 2-bit mode per fan index (bitmap 0x09 → `0x41` = both auto) |
| 14 SetGamingFanBehavior | u16 bitmap + 2-bit mode at `16 + 2·i` (1 auto, 2 max, 3 manual) | e.g. `0x410009` both auto, `0x820009` both max, `0xC30009` both manual |
| 17 GetGamingFanSpeed / 16 Set | byte 0 = fan id (1 CPU, 4 GPU), byte 1 = speed (`pct·256/100`) | only ids 1 and 4 respond |
| 19 GetGamingFanTable | — | not supported on this model (status 1) |
| 3 GetGamingProfile(0) | — | `00 00 00 01 00 00 ff 00`: byte 6 is the LCD overdrive state, 0xFF here = not available (§13) |
| 21 GetGamingKBBacklight, 7 GetGamingRgbKb | — | status 1 for any input: no RGB/zone keyboard API (single-color backlight) |
| 4/11/13 LEDs | — | status 1/2: no Turbo key LED, light bar or logo |
| 25 GetCPUOverclockingProfile | — | ReturnCode 1: no CPU OC |

### 4.1 Boot animation and sound (misc setting 0x06)

The animation and sound some models play at power-on are switched by misc setting 6. The format below is [Linuwu-Sense](https://github.com/0x7375646F/Linuwu-Sense)'s (`boot_animation_sound` in `src/linuwu_sense.c`); this project has not run it on hardware that has the feature.

| Call | Input | Answer |
|---|---|---|
| 23 GetGamingMiscSetting | u32 `0x00000006` | byte 0 status, byte 1 value: `00 01` on (Linuwu reads the whole answer as `0x100`), `00 00` off |
| 22 SetGamingMiscSetting | u64 `0x0106` on, `0x0006` off | byte 0 status |

- **What the firmware answers.** Nitro ANV15-52: status 1 (not supported), measured with the Get probes of §4. Nitro AN515-58: the AML sends index 6 to SMM for both Get and Set (§12), so its answer is not known. Linuwu-Sense has no detection: it shows the attribute on every model of its `predator_v4`/`nitro_v4` quirk lists, the ANV15-52 included, where its reads would give -1.
- **Detection in `acer-wmi-extras`.** The `boot_sound` attribute (0/1, read-write) exists only when the Get answers status 0 with value 0 or 1 twice in a row at load time (up to four tries, 100 ms apart). Unlike the overdrive's whole 8-byte answer (§13), a 0 or 1 in byte 1 is easy to get from a call racing another module (§9), and a stray status 0 must not show the switch; an answer of 1 (not supported) ends the probe at once.
- **Write.** Linuwu's values, then a read. The write counts only when the value read back is the one written; otherwise the attribute returns an error and logs `boot sound N not taken: …`. Writing the previous value undoes a change. Like overdrive, `acerd` assumes the firmware keeps it and neither restores it at boot nor puts it in scenarios.
- **Before the write is trusted**, an owner of a laptop whose probe line says `boot sound: yes` should: send `tools/survey.sh --probes` with `acerd` stopped (it records the Get of misc index 6); write `0` to `/sys/devices/platform/acer-wmi-extras/boot_sound` and reboot (no animation or sound); write `1` and reboot (both back). `drivers/acer-wmi-extras/test.sh` flips the value and puts it back.

## 5. APGeAction — decoding (validated with reversible writes)

Buffer: byte 0 = function, bytes 1-2 = selector/payload, byte 5 = value. Get = method 2 with u32; Set = method 1 with u64.

| Function | Get | Response | Set |
|---|---|---|---|
| Keyboard backlight | `01 84 08 00` (0x088401) | `00 [00] [08 = on] 00 00 [timeout in s]` | `02 84 08 00 00 [s]`: `0x088402` disables the timeout, `0x1E0000088402` = 30 s |
| USB charging while the laptop is off | `04 00 00 00` | `00 [0f on / 1f off] [limit %]` | `04 0f 1e` 30 %, `04 0f 14` 20 %, `04 0f 0a` 10 %, `04 1f 0a` off |
| AC adapter status | `0a 00 00 00` | `00 [01 on AC / 00 on battery]` (measured 2026-10-20: 1 → 0 → 1 unplugging and replugging the charger, matching `power_supply` `online`) | — |
| fn 3 / fn 7 | `03..` / `07 02..` | 0x11C0 / 0 | meaning unknown |

Bit 0x08 of the keyboard response is the same one `WMID.GOTS(0x84)` returns when `KBBL == 1`. SMM error codes: 0xE1 (not supported), 0xE2 (invalid parameter), 0xE4.

**Keyboard backlight presence comes from DMI, not from this call.** It answers status 0 on laptops without a keyboard backlight too: on the Aspire AG15-71P `00 00 00 00 32 1e 00 00` (bit 0x08 clear, byte 4 = 0x32 of unknown meaning, timeout 30 s), and its AML `GOTS` has no 0x84 case at all, only 0x83 (touchpad, `TOUP`). Bit 0x08 is most likely the on/off state rather than presence, since `GOTS` is also the payload of WMI event 0xBC (`_WED` → `EVBC`) sent on these toggles, so it cannot tell a missing backlight from one switched off. DMI OEM type 0xAA (the hotkey function table, `struct hotkey_function_type_aa` in `acer_wmi`) lists the functions present: after the 4-byte header, five u16 bitmaps (communication, application, media, display, others), then 4-byte entries `{ code, 2, u16 bit }` giving each function's bit. Code 0x84 is the keyboard backlight (the same code as its hotkey event and the APGe selector), 0x83 the touchpad, 0x61–0x64 display. Aspire (82 bytes, 17 entries): display `0x000B` with 61/62/63 present; others `0x0002`, so 83 is present and **84 → `0x0008` absent**. Nitro ANV15-52 (58 bytes, 11 entries, all present): others `0x100A` with 82 → `0x0002`, **84 → `0x0008`** and 8D → `0x1000`. The bit of a code differs between models (0x41 is `0x0001` on the Nitro, `0x0004` on the Aspire), so it is read from the entry, not assumed. `acer-wmi-extras` hides the timeout and state only when the table lists 0x84 as absent; without the table or the entry it keeps the WMI answer.

## 6. BatteryControl

- 20/21 (health control): `uFunctionList` bit 0 = 80 % limit, bit 1 = calibration; structures in `acer-wmi-battery`. The state lives in the EC and survives reboots.
- 19 `GetBattInfoInterface(index, battery=1)`: the index is the **Smart Battery (SBS) command**: 0x08 temperature (0.1 K), 0x09 voltage (mV), 0x0A current (mA, signed); 0x03 BatteryMode. Unsupported indexes return 1.
- 22/23 (adaptive charging): ReturnCode 1 on this model.

## 7. ANV15-52 capabilities (read from the firmware)

- Profiles: mask 0x0A = **0x53** → Quiet (0), Balanced (1), Performance (4), Eco (6). **No Turbo (5)**; consistent with the missing `M4*` table in `NPCF`.
- Fans: auto / max / manual per fan (ids 1 and 4); no curve.
- Keyboard: single color; configurable 30 s timeout (APGe). Whether it has a numeric keypad (it does) is not reported anywhere: no WMI method answers it, no DMI type 170 code describes the layout (§5), and `atkbd` advertises every keypad key on any keyboard. `acerd` takes it from the screen size in the model name (`numpad`, api-dbus §3).
- Off-state USB charging: 0/10/20/30 %.
- Battery: 80 % limit, calibration, voltage/current/temperature; no adaptive charging.
- None: RGB/zones, extra LEDs, CPU OC, fan table, LCD overdrive (method 3 answers 0xFF, §13), boot animation and sound (misc setting 6 answers status 1, §4.1).

### Validation of the `acer-wmi-extras` module (ANV15-52, 2026-10-12)

Detection at probe: `kbd timeout: yes, usb charging: yes, profiles: yes (mask 0x53), battery: yes`. Reads: timeout 30 s, backlight on, USB 30 %, profiles `low-power quiet balanced balanced-performance`; hwmon `acer_battery`: 25.6 °C, 16 440 mV, 0 mA. Writes: timeout 30→0→30, USB 30→20→30 with consistent reads; 15 % rejected with `-EINVAL`.

## 8. Mainline `acer-wmi`: facts and candidate patches

- **By kernel version** (checked in the torvalds tree, 2026-10-14): `predator_v4` and its `platform_profile` from **6.9** (absent in 6.8); fan control (`ACER_CAP_PWM`, hwmon `pwmN`) from **6.19** (absent in 6.18). Older kernels still load `acer_wmi` (hotkeys, rfkill) and our companion modules, which build from 5.15 on (`tools/modules-matrix.sh`). What that means per distribution: Debian 12 (6.1) and Ubuntu 22.04 (5.15) and 24.04 GA (6.8) have neither; Debian 13 (6.12) has the modes but not fan control; Ubuntu 24.04 HWE and 26.04 (7.0) and Fedora 44 (7.2) have both.
- `acer_predator_v4_platform_profile_probe` does `set_bit` on all 5 profiles without querying `ACER_WMID_MISC_SETTING_SUPPORTED_PROFILES` (0x0A), a constant that is defined but unused (its comment says "Unreliable on some models"; on the AN515-58 the AML hard-codes it and it matches what the firmware programs, §12).
- The quirk table (checked in master, 2026-11-18) has the **Nitro AN515-58** (`quirk_acer_nitro_an515_58`: `hwmon`, `platform_profile`, `pwm`), so it gets modes and fan control with no module option; still with the 5 fixed profiles.
- Mapping: `performance`=Turbo 5, `balanced-performance`=Performance 4, `balanced`=1, `quiet`=0, `low-power`=Eco 6.
- The driver ignores `WMID_AC_EVENT`; `platform_profile_cycle()` goes through every choice (Eco on AC, Turbo on battery). The AC/battery rule belongs in user space.
- Upstream candidates: (1) DMI entry `Nitro ANV15-52` → `predator_v4` + `pwm`; (2) profile probe reading 0x0A; (3) battery hook `charge_control_end_threshold`; (4) **serialize WMI calls** (a mutex in `acer_wmi` around `WMI_gaming_execute_u64`/`WMID_gaming_*`, or better, in the WMI core per `PNP0C14` device), because concurrent calls to different methods corrupt the responses (§9). No brand flags: the variation is per model.
- Watch out for `tuned`/`tuned-ppd`: `throughput-performance` writes `performance` (= Turbo); keep `balanced` on models without Turbo.

## 9. Coexistence rules for out-of-tree modules

- Use only the legacy GUID-based API (`wmi_evaluate_method`, `wmi_has_guid`; `EXPORT_SYMBOL_GPL` → GPL module). The 7.2 WMI core does not prevent several modules from calling the same GUID; `acer_wmi` uses the same API and does not bind a driver to the gaming GUID. Exception: `acer-wmi-battery` binds to `79772EC5…` (no other driver uses it) only to get a `struct device` for the `power_supply` extension; the calls still go through the legacy API.
- Do not bind to the event GUID `676AA15E…` or install a legacy handler on it (already taken by `acer_wmi`, `AE_ALREADY_ACQUIRED`).
- Serialize your own calls (mutex): there is no lock between modules when invoking `WMAB`/`WMBH`.
- **Measured (2026-10-12): concurrent WMI calls corrupt the responses.** The AML methods (`WMAA`, `WMAB`, `WMAE`, `WMBE`, `WMBH`) are `Serialized`, which only prevents two executions of the *same* method; different methods run in parallel and share the SMM path. Reading `platform-profile` every 5 ms while another process read `kbd_backlight_state` (APGe, `WMAA`), 30 of 578 reads came back wrong (`quiet` = value 0, or `-EOPNOTSUPP` for a value outside the table); with `pwm1` (`WMBH`, same method) alongside, 8 of 654; with no explicit concurrency, 2 of 333 (collisions with the daemon). Consequences: (a) the daemon serializes all its sysfs accesses with a mutex and only accepts as an "external change" a known value read twice; (b) any external reader (`sensors`, `cat` on sysfs) may get garbage until patch (4) of §8; (c) `acer-wmi-extras` already has its own mutex, but it does not cover `acer_wmi`.
- Secure Boot: sign the `.ko` files with the akmods MOK; lockdown `integrity` blocks writable debugfs → interfaces in sysfs.

## 10. Related projects

- [Linuwu-Sense](https://github.com/0x7375646F/Linuwu-Sense) (GPL-3): replaces `acer_wmi`; reference for constants (fans, APGe, 4-zone RGB, battery).
- [acer-wmi-battery](https://github.com/frederik-h/acer-wmi-battery): standalone battery module (vendored in `drivers/`).
- [Div-Acer-Manager-Max](https://github.com/PXDiv/Div-Acer-Manager-Max) (GPL-3): Avalonia GUI + Python daemon on top of Linuwu.
- [wobqqq/predator-sense](https://github.com/wobqqq/predator-sense): CLI + DKMS on top of Linuwu.
- [cleyton1986/predator-sense](https://github.com/cleyton1986/predator-sense) (GPL-3.0): Rust GUI + `facer` module; its `PH16-71-FINDINGS.md` is the main source of §11.
- [nekro-sense](https://github.com/fredac100/nekro-sense) (GPL-3.0): Linuwu fork for the PHN16-72 (4-zone keyboard, logo).

## 11. Predator lighting (public sources; not verified here)

No Predator has been tested by this project. The simulated Predators (`acerd --simulate PHN16-72`, `PH16-71` or `PH16-72`) reproduce what these public projects report (the PH16-72 is a mock with both a light bar and a logo, as its product photos show):

- [cleyton1986/predator-sense](https://github.com/cleyton1986/predator-sense) (GPL-3.0), `PH16-71-FINDINGS.md`, measured on a **Predator PH16-71** (sections cited as PS §n);
- [Linuwu-Sense](https://github.com/0x7375646F/Linuwu-Sense) `four_zone_mode` / `per_zone_mode`, and [nekro-sense](https://github.com/fredac100/nekro-sense) (GPL-3.0, its fork for the **PHN16-72**: 4-zone keyboard and RGB logo);
- [RaptorSense](https://github.com/aaronparayil/RaptorSense) (GPL-3.0-or-later, a Windows app), `docs/protocol.md`, measured on a **Predator PH16-71** (BIOS V1.18: the light bar, the USB keyboard) and a **Nitro AN515-57** (BIOS V1.22: the 4-zone keyboard), with an owner's report for the **PHN16-71** (cited as RS).

| Method | Layout | Notes |
|---|---|---|
| 20 SetGamingKBBacklight (u8[16]) | 0 effect, 1 speed, 2 brightness 0–100, 3 = 8 on a keyboard wave (else 0), 4 direction, 5–7 R G B, 8 device: 0 keyboard, 3 light bar, **9 target**: 1 keyboard, 2 light bar (logo on the PHN16-72) | Bytes 3 and 8 as RS sends them on the AN515-57 and the PH16-71's light bar (Linuwu sends byte 8 = 3 for the keyboard as well; RS knows that order as *StaticFirst*, from a PHN14-51). PH16-71 (PS §4, §6): bytes 3, 8 and 10–15 are ignored; effects 0x08–0xFE are a silent no-op; brightness 0 is dark |
| 2 SetGamingLED | keyboard: u64 `0x08 \| 0x0F << 40` (bit 3 takes updates, bits 40–43 pick zones 1–4), after a `GetGamingSysInfo(0)` read; light bar: 12 bytes `10 00 00 00 00 00 FF FF FF 15 00 00` | RS: the AN515-57 shows zone colours only after it; the PHN16-71 lit with it refused, so its answer is only logged. The light bar's trigger starts each of its changes (RS, after jma-studio-rgb-keyboard) |
| 21 GetGamingKBBacklight | argument (u64) = target; answer: [0] status, [1] effect, [2] speed, [3] brightness, [5] direction, [6..8] R G B, [9] zone count | keyboard and light bar keep separate states (PS §6); status 1 on the ANV15-52 (§4) |
| 6 SetGamingRgbKb (u64) / 7 Get | keyboard `[zone, R, G, B]`, zone 1/2/4/8; Get answers `[status, R, G, B]`; light bar `[0, R, G, B, 8, zone]`, zone 1 left, 2 centre, 4 right | Keyboard, *ZonesFirst* (RS, confirmed on the AN515-57 and by a PHN16-71 owner): method 2 on, one method 6 per zone, then method 20 static (colour 0) at the brightness. PH16-71: stored and read back at zones 1, 2 and 4, but nothing lights (its keyboard is USB; PS §6, §9). Light bar: the plain keyboard packing does not work there (RS) |
| 12 SetGamingLEDColor / 13 Get | set `[1, R, G, B, brightness 0–100, on]`; get argument `1`, answer `[status, R, G, B, brightness, on]` | PHN16-72 lid logo (nekro-sense `set_logo_status`/`get_logo_status`), which also sends method 20 with byte 0 = on and target 2: its target 2 is the logo's switch, not a light bar. Status 1/2 on the ANV15-52 (§4) |

- **Effects** (byte 0, Linuwu-Sense): 0 static, 1 breathing, 2 neon, 3 wave, 4 shifting, 5 zoom, 6 meteor, 7 twinkling. Speed 1–9 on the keyboard (unused by static), direction 1 = right to left, 2 = left to right; neon and wave carry no colour.
- **Light bar, PH16-71** (PS §4, §10, predator-sense `light_bar.rs`): its own effect numbers, not the keyboard's: **0xFF static** (read back as 0; jma-studio-rgb-keyboard reports it not working on this chassis, so `acer-wmi-extras` sets a solid colour RS's way, below), 1 breathing, 2 neon, 3 rainbow, 4 wave, 5 ripple, 6 scanner, 7 strobe; neon and rainbow ignore the colour, wave uses it; byte 4 (direction) is always 1. Speed 1–5, brightness 0–100; effect 0 is a solid colour, not off, so off is brightness 0. After boot or after being dark it stays off until **one breathing frame** is sent, although the readback already shows the new state. RS (confirmed on Windows): each change is one round of the method 2 trigger, then method 20 (an effect, `[effect, speed, brightness, 0, 1, R, G, B, 3, 2]`, a higher speed faster, 0–10 accepted), or for a solid colour method 20 `[0, 0, brightness, 0, 0, 0, 0, 0, 3, 2]` and method 6 in each of its three zones; sent 3 times, 65 ms apart, for a sure change. The trigger may be what the breathing frame stands in for; `acerd` keeps sending that frame until a test shows it is not needed.
- **USB keyboard, PH16-71** (Chicony `04F2:0117`, PS §7, predator-sense `keyboard_rgb.rs`): three 8-byte feature reports (`HIDIOCSFEATURE`, behind report number 0) on the hidraw node of its lighting interface, the one whose report descriptor starts `06 02 ff` (vendor page 0xFF02, USB interface 3): `B1 00 00 00 00 00 00 4E`, `14 00 00 RR GG BB 00 CK`, `08 02 <effect> <speed> <brightness 0-0x32> 01 <dir> CK`, where CK is the complement of the sum of bytes 0–6. RS sends the same three reports and effect ids (after [TrueSense](https://github.com/Order52/truesense), verified on a PH16-71 with BIOS V1.18), with speed 0 the fastest and 11 the slowest. Effects: 01 static, 02 breathing, 03 wave, 05 snake, 06 ripple, 08 rainbow, 0A rain, 12 lightning, 25 spot, 26 stars, 27 fireball, 28 snow, 29 heartbeat (only wave and rainbow ignore the colour, only wave takes a direction, static has no speed); speed 1 is the fastest and 9 the slowest; direction 1 right, 2 left. Query `88` answers the effect, speed, brightness and direction but not the colour, so the colour cannot be read back. It has its own ~30 s idle timer (feature report `30 01 <on> ..`, PS §24), which the keyboard timeout of §5 does not reach. 
- **USB keyboard, Helios 300 PH317-56** (the same `04F2:0117` and vendor page 0xFF02): the same three reports with other constants, from [an owner's USB capture and script](https://github.com/JafarAkhondali/acer-predator-turbo-and-rgb-keyboard-linux-module/issues/91) (2023): `3A 00 00 00 00 00 00 C5`, `14 00 01 RR GG BB 00 CK`, `08 04 <effect> <speed> <brightness 0-0x32> 02 <dir> CK`. The colour goes to slot 1 and the effect names it as 2, where the PH16-71 uses slot 0 and 1. The script's fixed last bytes are CK for one state (`ED` for white, `B9` for static at speed 5 and full brightness). predator-sense sends this keyboard `08 00 <effect> <speed> <brightness> <colour 1-7> 00 BE`, one of seven preset colours and no reset or colour report, and [an owner says it works](https://github.com/cleyton1986/predator-sense/issues/72); `BE` is CK too, for static at speed 5, full brightness and colour 1, so it looks like the same command with another control byte, not a separate family. `acerd` sends the capture's bytes, with 0 as the direction of effects that take none. It offers the effects the script describes the way the PH16-71 names them (01, 02, 03, 05, 06, 08, 0A, 26, 28) and leaves out 12 and 29 (described as a heart and a fire) and 25 and 27 (absent). The script is unclear on the speed scale and on the direction values, so `acerd` assumes the PH16-71's; the lighting test asks about both. Nothing the devices report is known to tell the two apart, so `acerd` goes by the product name. It leaves the USB keyboard out on the other PH315 and PH317, where nobody has published what it takes.
- **Boot and resume** (PS §20, §22): the PH16-71 loses its lighting; `acerd` reapplies the last effect it set (`state.json`), with the light bar's breathing frame first.
- **Keys** (PS §14, §15, §25): the mode key is WMI event 0x7 / key 5, cycled by `acer_wmi` with `predator_v4` (the profile indices are those of §4: 0, 1, 4, 5, 6); how `acerd` handles it is §14. The PredatorSense key arrives as HID usage `0xFF81` on the keyboard's interface 2, with no evdev key: `acerd`'s Sense key detection (`KEY_PROG1`) does not see it yet.

How `acerd` maps this (`daemon/internal/hw/light*.go`): devices `keyboard`, `lightbar`, `logo`; effect names as above, plus the USB keyboard's (`snake`, `ripple`, `rainbow`, `rain`, `lightning`, `spot`, `stars`, `fireball`, `snow`, `heartbeat`); brightness always in percent (scaling to 0–0x32 is the USB backend's job); speed higher is faster (the USB backend turns it around); direction `left` = 1, `right` = 2 on the EC keyboard, the other way round on the USB keyboard, as each source names them. The simulated Predators use the same device descriptions.

**Backends (2026-12-16; no machine tested yet).** `acer-wmi-extras` calls the Get methods at load and creates an attribute for each one the firmware answers with status 0: `kbd_rgb` and `lightbar_rgb` (method 21 targets 1 and 2; "`<effect> <speed> <brightness> <direction> <rrggbb>`"), `kbd_rgb_zones` (method 7 zone 1; "`<rrggbb> ×4`", zones 1, 2, 4, 8), `logo_rgb` (method 13; "`<brightness> <rrggbb>`", brightness 0 while the logo is off), and logs a `lighting:` line. Writing them calls methods 20, 6 and 12, with method 2 before the keyboard zones and in every light bar round (each `lightbar_rgb` write is the 3 rounds of RS; effect 0 or 0xFF is the solid colour, set in all three zones). `acerd` makes a device of each: the keyboard (4 zones with `kbd_rgb_zones`), the light bar, or the logo instead of the light bar when `logo_rgb` exists (the PHN16-72's target 2 is the logo's switch); and finds the USB keyboard by `HID_ID` `0003:000004F2:00000117` and the `06 02 ff` descriptor on `/sys/class/hidraw`, which replaces the firmware's keyboard target (a store with no LEDs on the PH16-71).

**Set is on where RS confirmed the format, off for the logo.** The keyboards (the firmware's 4-zone one and the PH16-71's USB keyboard) and the light bar are written by default: RS confirmed their formats on a PH16-71 and an AN515-57 (and an owner on a PHN16-71), the way LCD overdrive and the boot sound use public formats this project has not run (§13, §4.1). The lid logo's format comes from nekro-sense alone, so `logo_rgb` is read-only unless `acer-wmi-extras` is loaded with `lighting_set=1`, and `acerd` offers the logo read-only (`locked: true` on its device in `capabilities.lighting`: the app shows what it reads with a notice on how to run the test, `SetLight` answers `NotAllowed`, nothing is restored). Still unproven: this project's own code has not run on any of these laptops; status 0 alone is no proof of the hardware on firmware with shared AML (§12: the AN515-58 answers methods 6/7 and 20/21 with a single-colour keyboard, and RS reports the 2025 Helios Neo and Nitro with an ENE keyboard controller, `0CF2:5130`, taking the 4-zone calls with status 0 without lighting); the logo rule above is an inference; the PH317-56's USB keyboard format comes from one owner's capture, with its speed and direction assumed; and any other laptop with this USB ID gets the PH16-71's commands. The worst expected case is a change that does not light, or an odd state until a reboot. `tools/lighting-test.sh` confirms acerctl's commands on a machine: on a laptop with a logo it turns the switch on first; it saves the readback, makes visible changes through `acerctl`, asks what the owner sees, writes the saved state back and, if it turned the switch on, turns it off again. Once a report and test confirm the logo, a later change can turn it on by default.

## 12. Nitro AN515-58 (hardware report, issue #2)

Source: a user's survey v3 report ([issue #2](https://github.com/FnnDK/acerctl/issues/2): BIOS V2.21 06/09/2026, EC 2.12, board `Jimny_ADH`, i5-12450H, RTX 3050 Mobile, CachyOS kernel 7.3.0), its DSDT/SSDT decoded with `iasl`. The report has no probes (`acerd` was running), so everything here comes from the ACPI tables and from what the kernel exposed; the project has not called anything on this machine. Fixture: `daemon/internal/hw/testdata/models/AN515-58`.

**The gaming method is in AML, not SMM.** Unlike the ANV15-52 (§3), `WMBH` (`SSDT14`) handles most methods itself on EC registers (field unit `PECM`, system memory at 0xFE0B0800) and only sends methods 1, 3, 8–15 and 24/25, and misc settings 2, 6 and 8 (and 9 when read), to SMM (`WSMI`). So most formats can be read from the table:

| Method | What the AML does |
|---|---|
| 5 GetGamingSysInfo | cmd 0: mask **0x0227** hard-coded (as on the ANV15-52: CPU temp 1, CPU fan 2, external temp 3, GPU fan 6, GPU temp 10); cmd 1 → `EC0.GGSI`: 1 `CTML`, 2 `C1FR`, 3 `SKTB`, 6 `G1FR`, 9 `G2FR`, 10 `SKTC`; cmd 2 → `BBMS` |
| 23 GetGamingMiscSetting | 0x0A → **0x13** hard-coded: Quiet (0), Balanced (1), Performance (4); no Turbo, no Eco. 0x0B → `OPMS` (current profile), 0x01 → `TKST`, 0x0F → `FMKY` (1 or 2), 0x0C → 0, 0x0D/0x0E → status 3, 0x10 and any other index → 0xFF; 2, 6, 8, 9 → SMM |
| 22 SetGamingMiscSetting | 0x0B stores **any** value in `OPMS` and answers status 0; only 0, 1 and 4 set `ODV0` (DPTF; the value also depends on a GPIO, `OG00` and, in Performance, CMOS byte 0x77), then `Notify(IETM, 0x88)` and `Notify(NPCF, 0xC0/0xC1)`. 5 (Turbo) and 6 (Eco) are stored with no thermal or GPU change. 0x01 → `TKST`, 0x0F 1/2 → `FMKY` 1/0 |
| 16/17 Set/GetGamingFanSpeed | byte 0 fan id: 1 `CPUF`, 4 `GPUF`, 5 `GPU2`; byte 1 **0–100 %**, status 2 above 100 (mainline `acer_wmi` scales pwm 0–255 to percent, which fits) |
| 14/15 Set/GetGamingFanBehavior | SMM |
| 18/19 Set/GetGamingFanTable | one byte, `FTBL`; status 0 (status 1 on the ANV15-52). Meaning unknown: not used |
| 6/7 Set/GetGamingRgbKb | `[zone, R, G, B]`, zone 1/2/4/8 → `KB1x`…`KB4x`: **4 zones**. Light bar: set `[0, R, G, B, 1, zone 1/2]`, get `[0, 1, zone]` → `LB1x`/`LB2x` |
| 20/21 Set/GetGamingKBBacklight | the layout of §11: byte 0 effect `KBLE`, 1 speed `KBLS`, 2 brightness `KBBP` (0xFF keeps the current value in bytes 0–2), 4 direction `KBED` (kept when byte 3 = 8 and byte 4 = 0), 5–7 colour `KBCx`, 8 → `KLES`; byte 9 target: 1 keyboard, 2 light bar (`LB*` registers), anything else the keyboard with `KLSY` = 1. Get: argument 1 keyboard, 2 light bar |
| 2/4 Set/GetGamingLED | id 1 → `TKST` (set 0x10/0x11), 8 → `KBST`, 0x10 → `LBST` (0xF0/0xF1/0xF4/0xF5) |
| APGe (`WMAA`) | fn 4, USB charging, in AML (`SUCS`: 0x0F/0x1F with 10/20/30 %, as §5); everything else in SMM, the keyboard timeout included. `GOTS` only knows 0x83 (touchpad), as on the Aspire |

- **Status 0 does not mean the hardware exists.** The AML is shared code: it answers status 0 for a light bar, a Turbo key LED and a third fan (`GPU2`, sensor 9 `G2FR`) that the sensor mask and this chassis do not have. An RGB backend (backlog 5) cannot take a status 0 from methods 6/7 or 20/21 as detection on this firmware. The AN515-58 is sold with a red-only and with a 4-zone RGB keyboard; this unit's backlight is single-colour red (as the ANV15-52's is single-colour orange), so methods 6/7 and the colour fields of 20/21 answer here with no RGB keyboard behind them.
- **Kernel 7.3:** the quirk table knows the model (§8): `platform_profile` with the 5 fixed choices (the current one was `balanced-performance`), hwmon `acer` with fan1/fan2, pwm1/pwm2 (76 and 204 in auto, i.e. 30 % and 80 %) and temp1–3 (59/47/50 °C). Since the AML programs DPTF only for 0, 1 and 4, mask 0x13 is right here, and `acerd` offers Quiet, Balanced and Performance (`acer-wmi-extras` `supported_profiles`). A write of `performance` (Turbo) by `power-profiles-daemon` stores 5 in the EC with no thermal change; `acerd` treats it as an external write outside the allowed list and replaces it with `balanced-performance` (`rules.FromExternal`).
- **Companion modules:** `acer-wmi-extras` probe line "kbd timeout: yes, usb charging: yes, profiles: mask 0x13, battery: yes"; `acer-wmi-battery`: health and calibration modes, `charge_control_end_threshold` 80, GNOME limit as on the other models. Battery AP18E7M: design 3815 mAh × 15.4 V (58.8 Wh), full 2667 mAh (70 %).
- **DMI type 0xAA** (86 bytes, 18 entries): others `0x100E`, **0x84 → `0x0008` present** (keyboard backlight), 0x83 → `0x0002` present, 0x87 → `0x0200` and 0x88 → `0x0400` absent, 0x8A → `0x1000` present; media `0x00EF` lists 0x45 (`0x0010`) as absent.
- **Keyboard and keys:** internal i8042 keyboard; the reporter says the Sense key works (`KEY_PROG1`). The SinoWealth USB keyboard and mouse in the report are external. No EC HID device (`1025:174B`).
- **Leftovers of another tool:** `/etc/modprobe.d/blacklist-acer_wmi.conf` and the `damx-daemon`/`linuwu_sense` units (Div-Acer-Manager-Max), as on the Aspire (issue #1); `acer_wmi` had been loaded by hand. `acerd`'s setup reports and offers to remove it (item `blacklist`, `docs/api-dbus.md` §2).
- **Open:** probes (`tools/survey.sh --probes` with `acerd` stopped) for the SMM paths (method 3, misc settings 2/6/8/9, fan behaviour); what `FTBL` and `FMKY` mean.

## 13. LCD overdrive

Source: [Linuwu-Sense](https://github.com/0x7375646F/Linuwu-Sense)'s `lcd_override` attribute (`predator_lcd_override_show`/`_store`), which it creates on its Predator and `nitro_v4` models from its DMI quirk table, without asking the firmware; [Div-Acer-Manager-Max](https://github.com/PXDiv/Div-Acer-Manager-Max) shows its switch whenever that file exists. Not tried on hardware by this project: none of the laptops seen so far has it.

| Call | Value | Meaning |
|---|---|---|
| 3 GetGamingProfile, u32 `0` | `00 00 00 01 00 00 00 00` (`0x01000000`) | off |
| | `00 00 00 01 00 00 01 00` (`0x0001000001000000`) | on |
| 1 SetGamingProfile, u64 | `0x10` | off: selector 0x10 in byte 0, state in byte 6 |
| | `0x0001000000000010` | on |

Byte 0 of the answer is the status (§3); byte 3 is 1 in every answer seen, meaning unknown. Linuwu matches the two whole values and reads -1 for anything else. Answers on the laptops this project has data for:

- **ANV15-52**: `00 00 00 01 00 00 ff 00`: status 0, byte 6 = 0xFF, so no overdrive.
- **AG15-71P** (issue #1 probes): `01 00 00 00 00 00 00 00`: status 1, method not supported.
- **AN515-58**: method 3 goes to SMM (§12) and the report has no probes.

How acerctl uses it:

- **Detection** (`acer-wmi-extras`, at probe): `lcd_overdrive` exists only when GetGamingProfile(0) answers exactly one of the two values above. Any other answer (0xFF, status 1, another layout, a reply garbled by a concurrent call, §9) leaves it out. A call that fails outright is tried up to three times, 100 ms apart; if it still fails, the attribute stays hidden until the module is reloaded. A miss only costs the feature, never a write the firmware did not announce.
- **Write**: Linuwu's values, then a read. The write counts only when the state read back is the one written; otherwise the attribute returns the Set's status (or `-EIO`) and logs both answers (`lcd overdrive N not taken: …`).
- **`acerd`**: capability `lcd_overdrive`, `System.LcdOverdrive` and `System.SetLcdOverdrive` (polkit `settings`), read every 30 s and after each write (`docs/api-dbus.md` §2). It is assumed that the firmware keeps the setting, as it keeps USB charging, so `acerd` neither restores it at boot nor puts it in scenarios.

**Before the write is trusted**, someone with a laptop whose `acer-wmi-extras` probe line says `lcd overdrive: yes` should:

1. Send a hardware report with the probes (`tools/survey.sh`, full mode; it already calls GetGamingProfile 0 and 1).
2. As root, read `/sys/devices/platform/acer-wmi-extras/lcd_overdrive`, write the other value, read it back while watching fast motion on the panel, then write the first value back (`drivers/acer-wmi-extras/test.sh` does the toggle and the restore). `dmesg | grep 'lcd overdrive'` must print nothing but the probe line.
3. Reboot and read it again. The same value confirms the assumption above; a reset means `acerd` has to restore it at boot.
4. Say whether the panel changed at once or only after a reboot.

## 14. The Turbo key (mode key)

No laptop with the key has been tested by this project: the ANV15-52 has neither the key nor Turbo. Sources: the kernel's `acer-wmi.c` (`acer_wmi_notify`, `acer_thermal_profile_change`, `acer_toggle_turbo`, master of 2026-12) and `drivers/platform/wmi/core.c` (`wmi_notify_device`); [Linuwu-Sense](https://github.com/0x7375646F/Linuwu-Sense) (`turbo_sense/turbo_state`, `osd/linuwu_turbo_osd.py`); [wobqqq/predator-sense](https://github.com/wobqqq/predator-sense) (`config/linuwu_sense-options.conf`, `bin/turbo`); [cleyton1986/predator-sense](https://github.com/cleyton1986/predator-sense) `PH16-71-FINDINGS.md` §14 and §25 (PS §n, measured on a PH16-71).

**How it arrives.** It is not a keyboard key. The firmware raises the Acer WMI event (`676AA15E…`, §2) with function 0x7 (`WMID_GAMING_TURBO_KEY_EVENT`) and a key number in its `EventDetail`; there is no evdev event, not even `MSC_SCAN` (PS §25 watched every input node of a PH16-71). `acer_wmi` handles it inside its notify handler:

| Key number | Models (mainline quirks) | What `acer_wmi` does |
|---|---|---|
| 4, with `ACER_CAP_TURBO_LED` (quirk `.turbo`) | PH315-53 (no thermal profiles); PH16-72, PHN16-72, PT14-51 (with thermal profiles) | `acer_toggle_turbo()`: reads the Turbo LED (`GetGamingLED`), switches it (`SetGamingLED` `0x10001` on, `0x1` off), all fans to turbo or back to auto, and the OC misc settings to turbo or normal. The profile does not change. |
| 4 without the Turbo LED ("models without a turbo button report their mode key as 0x4"), or 5 | with a platform profile (`predator_v4`, quirks with `.platform_profile`); the PH16-71 sends 5 (PS §25) | `acer_thermal_profile_change()`: with `cycle_gaming_thermal_profile=1` (the default; the parameter is writable at run time) `platform_profile_cycle()` goes to the next of the driver's five choices, Eco on AC and Turbo on battery included (§8); with `0` it toggles Turbo (5) and the last other profile, writing 5 also where the firmware mask has no Turbo. Then `platform_profile_notify()`. |

Linuwu-Sense handles the same events; its `turbo_sense/turbo_state` (read-only, the Turbo LED state, `sysfs_notify` on each toggle) exists only for the key-4 Turbo LED path, and its GTK OSD script polls that file. wobqqq/predator-sense loads Linuwu-Sense with `cycle_gaming_thermal_profile=0`, so the button toggles Turbo (`performance`) and the profile before it.

**What user space can see.** The event's payload goes to `acer_wmi` only. A second module cannot take it: a legacy handler on the GUID fails with `AE_ALREADY_ACQUIRED` (§9), and a WMI driver bound to the GUID, which current cores call next to the legacy handler, disables the event for `acer_wmi` too when it unbinds (`WExx(0)` on remove), while older cores call only the driver. So `acer-wmi-extras` stays away from it. Two traces remain:

1. **The WMI core's netlink copy.** `wmi_notify_device` sends every WMI event as an ACPI netlink event (`acpi_bus_generate_netlink_event`; generic netlink family `acpi_event`, multicast group `acpi_mc_group`, the same messages `acpid` reads): class `wmi`, bus id the `PNP0C14` device holding the GUID, type the notification id, data 0. On the ANV15-52 that is `PNP0C14:00` (the parent in the path of `/sys/bus/wmi/devices/676AA15E-6A47-4D9F-A2CC-1E6D18D14026-0`) and `0xBC` (its `notify_id` file reads `BC`). It carries no payload: Fn hotkeys, AC changes and the gaming keys all look alike. Joining the group needs no privilege: checked as a user on the ANV15-52 (2026-12-16).
2. **The profile change** `acer_wmi` made, through `poll()` on `platform_profile`. It happens inside the handler, before the netlink copy goes out, so both arrive within milliseconds.

A `platform_profile` change that `acerd` did not make and that follows a WMI event within a second is therefore the key: in mainline nothing else changes the profile inside the event handler (`acer_wmi` ignores the AC event), and changes made through the PPD or during a resume are already told apart (`docs/api-dbus.md` §11). The key-4 Turbo LED path changes no profile, so `acerd` does not see it and leaves it to `acer_wmi`; the fans going to maximum show in `Fans.State` within 60 s. How `acerd` acts on a press is `docs/api-dbus.md` §2 and §11.

**Open, for a Predator owner** (`STATUS.md` lists the commands): which key number the key sends on each model (4 or 5), whether the ACPI netlink event arrives with each press, and whether the firmware itself changes the profile on AC events (which `acerd` guards against by ignoring presses within 2 s of a power source change).

## 15. Aspire AV15-51 (hardware report, issue #24)

Source: a user's survey v3 report with probes ([issue #24](https://github.com/FnnDK/acerctl/issues/24): BIOS V1.10 07/31/2026, EC 1.8, board `Jade_TL`, i5-1155G7 with Iris Xe only, CachyOS kernel 7.3.8, `acer_wmi` with its defaults; 94 calls, 88 `AE_OK`), its DSDT/SSDT decoded with `iasl`. The reporter's problem was a fan that does not start by itself and no fan control anywhere. Fixture: `daemon/internal/hw/testdata/models/AV15-51`. Nothing was run from acerctl on the machine.

**The gaming interface is a stub.** The class and the GUID are there (the same WMI devices as the ANV15-52 and the AG15-71P), but the SMM handler answers status 1 (not supported) or 2 (invalid parameter, §3) to every probe: GetGamingProfile, ProfileSetting, LED, LEDBehavior, LEDColor, FanBehavior (bitmaps 1, 4 and 8), FanSpeed, FanTable, KBBacklight, RgbKb, CPU overclocking and MiscSetting indexes 1–13, 15 and 16 (0, 14 and 17–40 are "invalid", as on the ANV15-52; the indexes that hold data there, 0x07, 0x08, 0x0A and 0x0B, answer "not supported" here). The AG15-71P answers the same (issue #1). The `01` in the first byte is that status, not a payload.

**Method 5 fails before it answers.** All six GetGamingSysInfo calls end in `AE_NOT_FOUND`: `WMBH` (`SSDT9`) starts method 5 with `\_SB.PC00.LPCB.EC0.PSEE = One`, and no dumped table declares `PSEE` (`SSDT9` only has an `External` for it). Past that point cmd 0 would return the hard-coded mask 0x45, as on the AG15-71P (sensors 1, 3 and 7), and `GGSI` reads `CTML`, `EST1` and `EST2` for them but answers "not supported" for the fan speeds (2 and 6). So `acer_wmi`'s hwmon sensors would not work here even with `predator_v4`, which would also create a `platform_profile` the firmware cannot serve (§8). The kernel also logs `[Firmware Bug] WMBF method block execution control method not found` for `PNP0C14:00`.

**The fan is not exposed to the OS.**

- **ACPI** (`SSDT11`): the classic thermal zone `\_TZ.TZ00` with `_AC0`–`_AC4` and five `PNP0C0B` fan devices (`FAN0`–`FAN4`) whose power resources only store a variable (`CVF0`–`CVF4`, copied by `FNCL` into `VFN0`–`VFN4`, which no table reads; the method ends in an empty `If (\ECON){}`). The fan devices have no `_FST`, `_FSL`, `_FIF` or `_FPS`, so Linux shows on/off cooling devices whose state does nothing. `TZ00._TMP` returns the constant 0x0BC2 (27.85 °C) when DTS is not enabled, which is the `acpitz` 27.8 °C of the report: the zone never heats and never asks for a fan. The telemetry device (`PTID`, `SSDT7`) lists "CPU Fan Duty Cycle" and "CPU Fan #1 Speed" labels, but its `OSDD` returns an empty package.
- **EC**: the memory-mapped EC window (`ECMM`, 0xFE0B0800, the base of the AN515-58's `PECM` in §12) has the flags `FAN1`, `FAN2`, `FANT`, `FANU` and `FSSN`, no tach or duty field. `EC0` also has `FANG(index)` and `FANW(index, value)`, which read and write an EC register through its indirect interface (`EIDR`/`EIDW`, index in `ERIB`); no table calls them and the register map is unknown. A register-level fan control would start there; acerctl does no raw EC access.
- **HID**: no EC HID device (`1025:174B`, the AG15-71P's channel for modes); the only HID device is the ELAN touchpad.

So the fan follows the EC's own curve, and there is no firmware path for fan control or modes. The report shows the CPU at 50–55 °C (coretemp, idle, on battery), below where most EC curves start a fan, so nothing in it shows a broken fan; what it does under load was asked of the reporter.

**The other interfaces.**

- **APGe** (`WMAA`): the keyboard call (`01 84 08 00`) answers 0xE2, so there is no timeout. USB charging (function 4) answers status 0 with `0f 00`, so `acer-wmi-extras` exposes `usb_charging` (it reads 0); status 0 is no proof that the laptop has the feature (§12), so it is not confirmed. Function 3 answers `00 00 11 00` and 7 `00 02 06 00`; 1, 2, 5, 6, 8, 9, 11 and 12 answer 0xE1, 0xE2 or 0xE4. AcerGenericMethod functions 1 and 2 answer 0xE4 and 0xE1.
- **BatteryControl**: health control status 0x03 (80 % limit and calibration), function data mask 0 (no adaptive charging), SBS temperature 0x0B86 (295.0 K, 21.9 °C), voltage 0x2BD0 and current 0xF6FB. `acer-wmi-battery` should give the limit and calibration as on the AG15-71P; the report was made without it.
- **DMI type 170** (78 bytes): others `0x000E`, **no 0x84 entry**. Its entries carry 1 in the second byte where the ANV15-52, AN515-58 and AG15-71P tables have 2, which `acer-wmi-extras` does not take as an entry (`TestModelsKbdDMI` follows the module). `others` has the 0x0008 bit that 0x84 has on the Nitro table, but no entry maps it, so the table says nothing either way; the call failing is what hides the timeout. The keyboard is backlit (white) on every documented variant of the model, so the reporter's is too (the maintainer's search of the SKUs, not measured here; the DMI SKU of the report is all zeros; the AV15-51-577Q switches it off by itself after a while, like the AG15-71P's). The firmware gives the OS no way to drive it: the keyboard call answers 0xE2, the type 170 table has no 0x84 entry, the report has no keyboard LED class device (`/sys/class/leds` holds only the LAN LEDs and the lock keys), and the only trace in the ACPI tables is a one-bit flag `KBLK` in the embedded controller's memory-mapped window (`PECM`, offset 0x31 bit 0, next to `WAMK`) that no method reads or writes. The backlight, and its automatic switch-off that the AG15-71P exposes through that same call, would then be handled by the EC alone, with the Fn key as the only control and no setting the firmware lets the OS change, which acerctl neither sees nor controls (hypothesis: to confirm with the reporter that Fn is its only control).
- **Keys**: an AT keyboard and "Acer WMI hotkeys"; whether the laptop has a Sense key is not known, so the fixture has none.

**What acerctl does** (`acerd --root` on the fixture): the same as on the AG15-71P (no modes, fans or keyboard backlight; 80 % limit, calibration, battery sensors, CPU temperature from `coretemp`), plus the USB charging row.

## 16. Nitro ANV16-41 (hardware report, issue #59): two platform profiles

Source: a user's survey v3 report with probes ([issue #59](https://github.com/FnnDK/acerctl/issues/59): BIOS V1.16 04/29/2026, EC 1.9, board `RZ_HKH`, Ryzen 7 8845HS with a Radeon 780M and an RTX 4060, Linux Mint 27, kernel 7.0.0-56, acerctl 0.3.1, `acer_wmi` with its defaults; 100 calls, 100 `AE_OK`). The first AMD laptop reported. Fans, modes, the Nitro key and the mode key did not work. Fixture: `daemon/internal/hw/testdata/models/ANV16-41`. The changes below have not been run on the machine.

**The firmware has it all.** Profile mask 0x73 (all five modes; the current one was index 1, Balanced), sensor mask 0x0227 as on the AN515-58, CPU fan at 1886 RPM and GPU fan stopped, both on automatic at 50 %, 4-zone keyboard colours, keyboard timeout 30 s, USB charging 30 %, 80 % limit on. No light bar, lid logo, LCD overdrive or boot sound.

**The only platform profile was AMD's.** `amd-pmf` (the SoC's power limits) registers one on its own. `acer_wmi` does not know the model and `predator_v4` was off, so it had none, nor its hwmon fans. `acerd` 0.3.1 took the first entry of the class: it listed the firmware's five modes and wrote them to `amd-pmf` (its profile read `quiet`) while the Acer mode stayed on Balanced, and the setup item that turns `predator_v4` on was held back because "a" profile existed. Now only the entry named `acer-wmi` counts for both.

**Laptops without Acer modes.** Where the firmware is known to have none (`acer-wmi-extras` loaded, no profile mask), `acerd` offers `amd-pmf`'s modes as what they are: `amd_pmf_profile_set` sends the processor one of three sets of limits (sustained and boost power, skin temperature) and tells the EC about the slider where the BIOS asks for it; fans and the NVIDIA GPU are not touched by the driver. `quiet` gets the limits of `low-power`, and `balanced-performance` those of `performance`. No such laptop has been reported yet. On this ANV16-41 they are not offered: its own modes are one setup item away.

**With both registered** (after `predator_v4=1`), from the 7.0 sources of `platform_profile.c` and `amd/pmf/sps.c`:

- `/sys/firmware/acpi/platform_profile` sets every driver to the same profile, among those all of them take. `amd-pmf` lists `low-power balanced performance` and takes `quiet` and `balanced-performance` as hidden choices, so all five Acer modes pass. Reading it gives `custom` when the drivers differ.
- The mode key ends in `platform_profile_cycle()` (§14), which fails with `-EINVAL` when the drivers differ. Writing only Acer's entry would therefore break the key, so with more than one entry `acerd` writes the ACPI file, and only Acer's entry when the file refuses the mode.

**Fan control** (`pwm`) also needs a `force_caps` value or a quirk entry; none has been checked on this model, so the setup writes `predator_v4=1` alone: modes and fan speeds, no fan control.

**Nitro key.** systemd's `60-keyboard.hwdb` (262) does not list the model, so scancode 0xF5 gets the generic Acer mapping, `KEY_PRESENTATION`, which `acerd` does not watch. That the key sends 0xF5 here is still to be confirmed by the owner before an entry goes into `packaging/61-acerctl-keyboard.hwdb`.
