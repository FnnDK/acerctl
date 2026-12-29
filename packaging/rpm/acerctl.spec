# Built from the source archive of tools/release.sh (vendored Go modules and
# the frontend already built), so nothing is downloaded during the build.
# The kernel modules are in acerctl-kmod.spec (akmod-acerctl).
%global debug_package %{nil}

Name:           acerctl
Version:        0.4.1
Release:        1%{?dist}
Summary:        Daemon and CLI for the firmware features of Acer laptops

License:        GPL-3.0-or-later
URL:            https://github.com/FnnDK/acerctl
Source0:        %{url}/releases/download/v%{version}/acerctl-%{version}.tar.gz

ExclusiveArch:  x86_64
BuildRequires:  golang >= 1.26
BuildRequires:  gcc
BuildRequires:  pkgconfig(gtk+-3.0)
BuildRequires:  pkgconfig(webkit2gtk-4.1)
BuildRequires:  systemd-rpm-macros
BuildRequires:  desktop-file-utils
Requires:       dbus
Requires:       polkit
Recommends:     akmod-acerctl
%{?systemd_requires}

%description
acerd is a system daemon that exposes the firmware features of Acer laptops
(operating modes, fans, keyboard backlight, USB charging, battery charge limit
and calibration, RGB lighting where present) over D-Bus, next to the in-tree
acer_wmi driver; acerctl is its command-line client. Each feature appears only
when the firmware offers it.

%package        tray
Summary:        Tray icon and Sense key agent of acerctl
Requires:       %{name}%{?_isa} = %{version}-%{release}

%description    tray
acer-tray is the session agent of acerctl: tray icon with quick modes and
scenarios, and the Sense key's "open the app". It is started by the app
packages (nitro-, predator- or acer-control-center).

%package     -n acerctl-kmod-common
Summary:        Common files of the acerctl kernel modules
BuildArch:      noarch
Requires:       %{name} = %{version}-%{release}

%description -n acerctl-kmod-common
Loads acer-wmi-extras at boot (acer-wmi-battery loads through its WMI alias).
The modules themselves come from akmod-acerctl.

%package     -n nitro-control-center
Summary:        Nitro Control Center, the acerctl app for Acer Nitro laptops
Requires:       %{name}%{?_isa} = %{version}-%{release}
Requires:       %{name}-tray%{?_isa} = %{version}-%{release}
Conflicts:      predator-control-center
Conflicts:      acer-control-center

%description -n nitro-control-center
Desktop app of acerctl with the Nitro branding (red [N]). The same app ships
as predator-control-center and acer-control-center; install the one of your
laptop's product line.

%package     -n predator-control-center
Summary:        Predator Control Center, the acerctl app for Acer Predator laptops
Requires:       %{name}%{?_isa} = %{version}-%{release}
Requires:       %{name}-tray%{?_isa} = %{version}-%{release}
Conflicts:      nitro-control-center
Conflicts:      acer-control-center

%description -n predator-control-center
Desktop app of acerctl with the Predator branding (blue-grey [P]). The same app
ships as nitro-control-center and acer-control-center; install the one of your
laptop's product line.

%package     -n acer-control-center
Summary:        Acer Control Center, the acerctl app for the other Acer lines
Requires:       %{name}%{?_isa} = %{version}-%{release}
Requires:       %{name}-tray%{?_isa} = %{version}-%{release}
Conflicts:      nitro-control-center
Conflicts:      predator-control-center

%description -n acer-control-center
Desktop app of acerctl with the Acer branding (green [a]), for Aspire, Swift
and the other non-gaming lines. The same app ships as nitro-control-center and
predator-control-center; install the one of your laptop's product line.

%prep
%autosetup -n acerctl-%{version}

%build
export GOFLAGS="-mod=vendor -trimpath -buildmode=pie"
export CGO_CFLAGS="%{optflags} -Wno-deprecated-declarations"
export CGO_LDFLAGS="%{build_ldflags}"
LDFLAGS="-linkmode=external -B gobuildid"
mkdir -p _bin
# go-nvml leaves the nvml* symbols undefined and relies on lazy binding: they
# resolve only after it dlopens libnvidia-ml.so.1. With the distro's -z now,
# ld.so resolves them at startup and acerd exits 127 ("undefined symbol").
(cd daemon && CGO_LDFLAGS="$CGO_LDFLAGS -Wl,-z,lazy" go build -ldflags "$LDFLAGS -X main.Version=%{version}" -o ../_bin/acerd ./cmd/acerd)
(cd daemon && go build -ldflags "$LDFLAGS" -o ../_bin/acerctl ./cmd/acerctl)
(cd daemon && go build -ldflags "$LDFLAGS" -o ../_bin/acer-tray ./cmd/acer-tray)
# what "wails build" does, without the wails CLI: the frontend is already in gui/frontend/dist
(cd gui && go build -tags desktop,production,webkit2_41 -ldflags "$LDFLAGS" -o ../_bin/control-center .)

%install
install -Dpm 0755 _bin/acerd %{buildroot}%{_bindir}/acerd
install -Dpm 0755 _bin/acerctl %{buildroot}%{_bindir}/acerctl
install -Dpm 0755 _bin/acer-tray %{buildroot}%{_bindir}/acer-tray
install -Dpm 0644 packaging/acerd.service %{buildroot}%{_unitdir}/acerd.service
sed -i 's|/usr/local/bin/|%{_bindir}/|' %{buildroot}%{_unitdir}/acerd.service
install -Dpm 0644 packaging/io.github.fnndk.Acerd1.conf %{buildroot}%{_datadir}/dbus-1/system.d/io.github.fnndk.Acerd1.conf
install -Dpm 0644 packaging/io.github.fnndk.Acerd1.service %{buildroot}%{_datadir}/dbus-1/system-services/io.github.fnndk.Acerd1.service
install -Dpm 0644 packaging/80-acerctl.preset %{buildroot}%{_presetdir}/80-acerctl.preset
install -Dpm 0644 packaging/io.github.fnndk.acerd.policy %{buildroot}%{_datadir}/polkit-1/actions/io.github.fnndk.acerd.policy
install -Dpm 0644 packaging/61-acerctl-keyboard.hwdb %{buildroot}%{_udevhwdbdir}/61-acerctl-keyboard.hwdb
install -dm 0755 %{buildroot}%{_modulesloaddir}
echo acer_wmi_extras > %{buildroot}%{_modulesloaddir}/acerctl.conf

# one copy of the app per flavor: it picks its branding from its own file name
for f in Nitro:nitro:n Predator:predator:p Acer:acer:a; do
  name=${f%%%%:*}; rest=${f#*:}; bin=${rest%%:*}-control-center; logo=${rest#*:}
  id=io.github.fnndk.${name}ControlCenter
  install -Dpm 0755 _bin/control-center %{buildroot}%{_bindir}/$bin
  desktop-file-install --dir=%{buildroot}%{_datadir}/applications packaging/$id.desktop
  install -Dpm 0644 assets/logo/$logo-icon-cut.svg %{buildroot}%{_datadir}/icons/hicolor/scalable/apps/$id.svg
  # the tray agent starts with the session of whichever app is installed
  sed -e "s|^Name=.*|Name=${name} Control Center (tray)|" -e "s|^Icon=.*|Icon=$id|" \
      -e 's|/usr/local/bin/|%{_bindir}/|' packaging/io.github.fnndk.AcerTray.desktop > tray.desktop
  install -Dpm 0644 tray.desktop %{buildroot}%{_sysconfdir}/xdg/autostart/$id.Tray.desktop
done

%check
# acerd must load without the NVIDIA driver (see -z lazy in %build)
./_bin/acerd -h 2>/dev/null
desktop-file-validate %{buildroot}%{_datadir}/applications/*.desktop

%post
%systemd_post acerd.service
%udev_hwdb_update

%preun
%systemd_preun acerd.service

%postun
%systemd_postun_with_restart acerd.service
%udev_hwdb_update

%files
%license LICENSE
%doc README.md docs/api-dbus.md docs/firmware-wmi.md
%{_bindir}/acerd
%{_bindir}/acerctl
%{_unitdir}/acerd.service
%{_datadir}/dbus-1/system.d/io.github.fnndk.Acerd1.conf
%{_datadir}/dbus-1/system-services/io.github.fnndk.Acerd1.service
%{_presetdir}/80-acerctl.preset
%{_datadir}/polkit-1/actions/io.github.fnndk.acerd.policy
%{_udevhwdbdir}/61-acerctl-keyboard.hwdb

%files tray
%license LICENSE
%{_bindir}/acer-tray

%files -n acerctl-kmod-common
%license drivers/LICENSE
%{_modulesloaddir}/acerctl.conf

%files -n nitro-control-center
%license LICENSE
%{_bindir}/nitro-control-center
%{_datadir}/applications/io.github.fnndk.NitroControlCenter.desktop
%{_datadir}/icons/hicolor/scalable/apps/io.github.fnndk.NitroControlCenter.svg
%config(noreplace) %{_sysconfdir}/xdg/autostart/io.github.fnndk.NitroControlCenter.Tray.desktop

%files -n predator-control-center
%license LICENSE
%{_bindir}/predator-control-center
%{_datadir}/applications/io.github.fnndk.PredatorControlCenter.desktop
%{_datadir}/icons/hicolor/scalable/apps/io.github.fnndk.PredatorControlCenter.svg
%config(noreplace) %{_sysconfdir}/xdg/autostart/io.github.fnndk.PredatorControlCenter.Tray.desktop

%files -n acer-control-center
%license LICENSE
%{_bindir}/acer-control-center
%{_datadir}/applications/io.github.fnndk.AcerControlCenter.desktop
%{_datadir}/icons/hicolor/scalable/apps/io.github.fnndk.AcerControlCenter.svg
%config(noreplace) %{_sysconfdir}/xdg/autostart/io.github.fnndk.AcerControlCenter.Tray.desktop

%changelog
* Tue Dec 29 2026 FnnDK <fernando.resende.k@gmail.com> - 0.4.1-1
- Laptop test: a sleeping NVIDIA GPU is woken to read its temperature,
  instead of being skipped
- App: the laptop test's shut-down step for USB charging is a yellow
  notice, in the dialog and in Settings, until the laptop was restarted

* Mon Dec 28 2026 FnnDK <fernando.resende.k@gmail.com> - 0.4.0-1
- acerctl test, and "Test this laptop" in the app's Settings: tries every
  feature the laptop offers, puts the settings back and writes a report
- AMD laptops: the modes come from Acer's platform profile, not from the
  processor driver's; where the Acer firmware has none, the processor's
  three modes are offered as such
- Lighting: keyboards and light bar can be changed, with the formats
  RaptorSense confirmed; the lid logo stays read-only until a test. The
  Predator Helios 300 PH317-56's USB keyboard is supported
- Tests: the Nitro ANV16-41 joins the model fixtures

* Thu Dec 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.3.1-1
- Tray: starts again on Fedora; in 0.3.0 it exited at start with an
  undefined NVIDIA library symbol, linked in through the Turbo key code

* Thu Dec 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.3.0-1
- Updates: the app and acerctl update list the ten newest releases and
  pre-releases and install any of them, older ones included; release
  notes open in a dialog
- LCD overdrive and boot animation and sound toggles, on models whose
  firmware reports them
- Predator mode key: Turbo on and back, following the power rules
- Lighting backends for the firmware keyboard, light bar and logo and the
  PH16-71's USB keyboard, read-only until a test on hardware
- App: the scenario editor warns when App Sync is off
- Tray: the active scenario in the main menu and an icon for each mode
- Tests: the Aspire AV15-51 joins the model fixtures

* Wed Dec 16 2026 FnnDK <fernando.resende.k@gmail.com> - 0.2.0-1
- App: the Monitor shows each series' current, minimum, average and
  maximum under its chart, and the values under the pointer
- App: its own dropdowns and colour picker, the same on every desktop
- App: scenarios pick their apps from the installed applications, can be
  deactivated, and the active one shows on the Dashboard
- App: the Lighting page draws the keyboard (with or without the numeric
  keypad) and, on models with a light bar or a lid logo, the laptop seen
  from behind; each part shows an animated preview of its effect
- acerd --simulate gains the Aspire AG15-71P and the Predator PH16-72
- Go, Python and shell code follow the project's naming conventions; no
  change in behaviour

* Tue Dec 08 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.11-1
- Updates from the app: acerd finds a newer release on GitHub and installs
  it with the package manager after an administrator password (new polkit
  action io.github.fnndk.acerd.update); only releases whose SHA256SUMS is
  signed by the project's key are installed
- The daily update check is off by default; acerd.service now allows
  AF_INET and AF_INET6 for the check and the download
- acerctl update, an Updates card in the app's settings, and an update
  item and notifications in the tray

* Thu Nov 26 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.10-1
- acerd follows only the latest power-profiles-daemon profile instead of
  replaying every change in order: desktop picks queued behind slow tuned
  switches no longer make the mode switch by itself without end
- Setup offers to remove an acer_wmi blacklist left by another tool, only
  on the user's own choice
- acerd logs why it falls back to the driver's profile list

* Wed Oct 21 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.9-1
- acerd retries the firmware's profile list for up to 2 s before taking the
  driver's, so a failed read right after boot no longer offers Turbo on
  laptops whose firmware has none

* Tue Oct 20 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.8-1
- 0.1.7 was tagged but never released (its build failed on the test
  transcripts); 0.1.8 carries its changes:
- acerd keeps the desktop power mode in sync when tuned-ppd starts in the same
  instant at boot: the unit is ordered after tuned-ppd and acerd connects to a
  power-profiles service that appears later
- acerctl status and the app's About show whether the power mode is in sync
- Setup is re-read when the app opens; the modules item tells a missing
  package, missing kernel headers and a failed build apart

* Mon Oct 19 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.6-1
- acerd keeps the laptop awake (logind inhibitor) while the battery calibrates
- App: the battery care card hides when the firmware offers neither the charge
  limit nor calibration

* Sun Oct 18 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.5-1
- acerctl setup: the app's setup steps in the CLI (acer_wmi option, Secure Boot
  key, kernel modules); acerctl status shows when something is left

* Sun Oct 18 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.4-1
- Released with acerctl-kmod 0.1.4; acerd --root DIR reads the kernel files
  under DIR (the known-model tests)

* Sat Oct 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.3-1
- Released with acerctl-kmod 0.1.3; no changes in these packages

* Sat Oct 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.2-1
- acerd starts on demand (D-Bus activation) and is enabled at install (preset)
- Setup screen: acer_wmi option and Secure Boot key enrollment from the app
- acerd starts again: built with lazy binding (it exited 127 under -z now)

* Wed Oct 14 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.1-1
- First RPM: daemon, CLI, tray, the three app flavors and kmod-common
