# akmod package of the acerctl kernel modules (acer-wmi-extras, acer-wmi-battery),
# after the RPM Fusion kmod template. akmods builds kmod-acerctl for each new
# kernel on the machine and signs it with the local akmods key when one is set
# up (Secure Boot). Pass --define "kernels $(uname -r)" to build a kmod directly.
%if 0%{?fedora}
%global buildforkernels akmod
%endif
%global debug_package %{nil}

Name:           acerctl-kmod
Version:        0.4.1
Release:        1%{?dist}
Summary:        Kernel modules of acerctl (acer-wmi-extras, acer-wmi-battery)

# acer-wmi-extras: GPL-2.0-only; acer-wmi-battery: GPL-2.0-or-later
License:        GPL-2.0-only AND GPL-2.0-or-later
URL:            https://github.com/FnnDK/acerctl
Source0:        %{url}/releases/download/v%{version}/acerctl-%{version}.tar.gz

ExclusiveArch:  x86_64
BuildRequires:  kmodtool

%{expand:%(kmodtool --target %{_target_cpu} --kmodname %{name} %{?buildforkernels:--%{buildforkernels}} %{?kernels:--for-kernels "%{?kernels}"} 2>/dev/null) }

%description
Companion modules of acerctl, next to the in-tree acer_wmi driver:
acer-wmi-extras (keyboard backlight timeout, USB charging, supported thermal
profiles, battery sensors) and acer-wmi-battery (80 % charge limit through the
power_supply charge_control_end_threshold, calibration).

%prep
%{?kmodtool_check}
kmodtool --target %{_target_cpu} --kmodname %{name} %{?buildforkernels:--%{buildforkernels}} %{?kernels:--for-kernels "%{?kernels}"} 2>/dev/null
%setup -q -c
for kernel_version in %{?kernel_versions}; do
  cp -a acerctl-%{version}/drivers _kmod_build_${kernel_version%%___*}
done

%build
for kernel_version in %{?kernel_versions}; do
  for m in acer-wmi-extras acer-wmi-battery; do
    %make_build -C "${kernel_version##*___}" M="${PWD}/_kmod_build_${kernel_version%%___*}/$m" modules
  done
done

%install
for kernel_version in %{?kernel_versions}; do
  for m in acer-wmi-extras acer-wmi-battery; do
    install -D -m 0755 _kmod_build_${kernel_version%%___*}/$m/$m.ko \
      %{buildroot}%{kmodinstdir_prefix}/${kernel_version%%___*}/%{kmodinstdir_postfix}/$m.ko
  done
done
%{?akmod_install}

%changelog
* Tue Dec 29 2026 FnnDK <fernando.resende.k@gmail.com> - 0.4.1-1
- Released with acerctl 0.4.1; no changes in the modules

* Mon Dec 28 2026 FnnDK <fernando.resende.k@gmail.com> - 0.4.0-1
- acer-wmi-extras: kbd_rgb, kbd_rgb_zones and lightbar_rgb are writable,
  with the formats RaptorSense confirmed on hardware; logo_rgb stays
  read-only unless lighting_set=1 is given

* Thu Dec 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.3.1-1
- Released with acerctl 0.3.1; no changes in the modules

* Thu Dec 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.3.0-1
- acer-wmi-extras: lcd_overdrive and boot_sound, each shown only when the
  firmware reports it
- acer-wmi-extras: kbd_rgb, kbd_rgb_zones, lightbar_rgb and logo_rgb on
  models whose firmware has them; writes stay off unless lighting_set=1
  is given, until a test on hardware

* Wed Dec 16 2026 FnnDK <fernando.resende.k@gmail.com> - 0.2.0-1
- Released with acerctl 0.2.0; the module sources follow checkpatch
  (KERNEL_VERSION spacing, DEVICE_ATTR_ADMIN_RW), no change in behaviour

* Tue Dec 08 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.11-1
- Released with acerctl 0.1.11; no changes in the modules

* Thu Nov 26 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.10-1
- Released with acerctl 0.1.10; no changes in the modules the akmod builds
  (the clang-kernel support only changes direct builds and the DKMS package)

* Wed Oct 21 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.9-1
- acer-wmi-extras: supported_profiles is there whenever the gaming WMI
  interface is, not only when the firmware answered at load time

* Tue Oct 20 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.8-1
- Released with acerctl 0.1.8; no changes in the modules

* Mon Oct 19 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.6-1
- acer-wmi-battery: health_mode and calibration_mode follow the firmware, so the
  end of a calibration shows; loading retries while the firmware reports no modes

* Sun Oct 18 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.5-1
- Released with acerctl 0.1.5; no changes in the modules

* Sun Oct 18 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.4-1
- acer-wmi-extras: no keyboard backlight timeout on laptops without a keyboard
  backlight (DMI type 170 lists it as absent), such as the Aspire AG15-71P

* Sat Oct 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.3-1
- acer-wmi-battery loads by itself again: its WMI alias is in upper case

* Sat Oct 17 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.2-1
- The modules build on kernels from 5.15 on

* Wed Oct 14 2026 FnnDK <fernando.resende.k@gmail.com> - 0.1.1-1
- First akmod package: acer-wmi-extras and acer-wmi-battery
