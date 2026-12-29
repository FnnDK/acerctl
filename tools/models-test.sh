#!/bin/sh
# The model x distribution matrix: the packages of a release build (the RPMs
# and .debs in DIST, from tools/release.sh and tools/build-rpms.sh) installed
# in Fedora 44 and Ubuntu 24.04 containers, and in each one acerd run against
# the fixture tree of every known model (daemon/internal/hw/testdata/models:
# Nitro ANV15-52, Nitro ANV16-41, Nitro AN515-58, Aspire AG15-71P, Aspire
# AV15-51, Predator PH16-71). For each pair:
#   - transcript: tools/models-run.sh on the system bus, with the packaged
#     binaries and D-Bus policy, against the model's acerctl.txt;
#   - boot modules: the companion modules built by akmods (Fedora) or DKMS
#     (Ubuntu) for the image's kernel, and the ones that load at boot, through
#     the WMI alias of one of the model's devices or modules-load.d, against
#     the model's boot-modules.txt;
#   - the D-Bus activation file is installed (a call without acerd tries to
#     start it instead of failing with ServiceUnknown).
#   sh tools/models-test.sh DIST [image...]   default: fedora:44 ubuntu:24.04
#   sh tools/models-test.sh --update          rewrite the acerctl.txt files (and the
#                                             expected.json of the Go test) from the
#                                             code here, on a private session bus
set -eu
ROOT_DIR=$(cd "$(dirname "$0")/.." && pwd)
MODELS_DIR="$ROOT_DIR/daemon/internal/hw/testdata/models"
# MODELS is a list: word splitting is intended where it is expanded.
MODELS=$(cd "$MODELS_DIR" && for fixture in */root; do echo "${fixture%/root}"; done)

if [ "${1:-}" = --update ]; then
  BUILD_DIR=$(mktemp -d)
  trap 'rm -rf "$BUILD_DIR"' EXIT
  (cd "$ROOT_DIR/daemon" && go build -o "$BUILD_DIR/acerd" ./cmd/acerd && go build -o "$BUILD_DIR/acerctl" ./cmd/acerctl &&
    go test ./internal/hw -run TestModels -update)
  for model in $MODELS; do
    dbus-run-session -- env BUS=--session ACERD="$BUILD_DIR/acerd" ACERCTL="$BUILD_DIR/acerctl" \
      sh "$ROOT_DIR/tools/models-run.sh" "$MODELS_DIR/$model/root" >"$MODELS_DIR/$model/acerctl.txt"
    echo "updated $model"
  done
  exit 0
fi

DIST=$(cd "${1:?usage: $0 DIST [image...] | --update}" && pwd); shift
# IMAGES is a list: word splitting is intended where it is expanded.
IMAGES=${*:-"fedora:44 ubuntu:24.04"}
# $CONTAINER may be a command with arguments, so it is expanded unquoted on purpose.
if [ -z "${CONTAINER:-}" ]; then
  if command -v podman >/dev/null 2>&1; then CONTAINER=podman
  elif command -v docker >/dev/null 2>&1; then CONTAINER=docker
  elif command -v distrobox-host-exec >/dev/null 2>&1; then CONTAINER="distrobox-host-exec podman"
  else echo "needs podman or docker"; exit 1; fi
fi
OUT=${OUT:-$ROOT_DIR/.ci/models}

# Inside CHECK (it runs in the container), $aliases is a list: word splitting is intended.
CHECK='set -e
. /etc/os-release
case $ID in
fedora)
  dnf -y -q install diffutils findutils kmod dbus-daemon kernel-core kernel-devel >/dev/null
  dnf -y -q install /dist/acerctl-[0-9]*.x86_64.rpm /dist/akmod-acerctl-*.rpm /dist/acerctl-kmod-common-*.rpm >/dev/null
  kernel_version=$(ls /usr/src/kernels | sort -V | tail -1)
  akmods --force --kernels "$kernel_version" >/out/modules.log 2>&1 || { tail -20 /out/modules.log; exit 1; }
  ;;
*)
  export DEBIAN_FRONTEND=noninteractive
  apt-get update -qq
  apt-get install -y -qq linux-headers-generic diffutils kmod >/dev/null
  apt-get install -y -qq /dist/acerctl_*.deb /dist/acerctl-dkms_*.deb >/dev/null
  kernel_version=$(ls /lib/modules | sort -V | tail -1)
  package_version=$(dpkg-query -W -f="\${Version}" acerctl-dkms)
  dkms status -m acerctl -v "$package_version" -k "$kernel_version" | grep -q installed ||
    dkms install -m acerctl -v "$package_version" -k "$kernel_version" >/out/modules.log 2>&1 || { tail -20 /out/modules.log; exit 1; }
  ;;
esac
echo "kernel $kernel_version: $(modinfo -k "$kernel_version" -F version acer_wmi_battery >/dev/null && modinfo -k "$kernel_version" -n acer_wmi_battery acer_wmi_extras | tr "\n" " ")"

mkdir -p /run/dbus
dbus-uuidgen --ensure=/etc/machine-id
dbus-daemon --system --fork
if acerctl status >/out/activation.txt 2>&1; then echo "acerctl answered before acerd was started"; exit 1; fi
if grep -q "is not running" /out/activation.txt; then echo "no D-Bus activation file"; exit 1; fi

onboot=$(cat /usr/lib/modules-load.d/*.conf /etc/modules-load.d/*.conf 2>/dev/null | grep -x "acer_wmi_[a-z]*" || true)
for fixture_dir in /models/*/root; do
  model=$(basename "$(dirname "$fixture_dir")")
  aliases=$(cat "$fixture_dir"/sys/bus/wmi/devices/*/modalias)
  { for alias in $aliases; do modprobe -S "$kernel_version" -R "$alias" 2>/dev/null || true; done; echo "$onboot"; } |
    grep -x "acer_wmi_[a-z]*" | sort -u >/out/$model.boot
  sh /models-run.sh "$fixture_dir" >/out/$model.txt 2>&1 || echo "models-run.sh failed for $model" >>/out/$model.txt
done'

failed=
for image in $IMAGES; do
  out_dir="$OUT/$(echo "$image" | tr ':/' '__')"
  rm -rf "$out_dir" && mkdir -p "$out_dir"
  if ! $CONTAINER run --rm -v "$DIST:/dist:ro,z" -v "$MODELS_DIR:/models:ro,z" -v "$ROOT_DIR/tools/models-run.sh:/models-run.sh:ro,z" \
    -v "$out_dir:/out:z" "$image" sh -c "$CHECK" >"$out_dir/setup.log" 2>&1; then
    printf '%-14s FAIL  setup (%s)\n' "$image" "$out_dir/setup.log"
    tail -6 "$out_dir/setup.log" | sed 's/^/               /'
    failed="$failed $image"
    continue
  fi
  for model in $MODELS; do
    bad=
    cmp -s "$MODELS_DIR/$model/acerctl.txt" "$out_dir/$model.txt" || bad="$bad transcript"
    cmp -s "$MODELS_DIR/$model/boot-modules.txt" "$out_dir/$model.boot" || bad="$bad boot-modules"
    if [ -z "$bad" ]; then
      printf '%-14s %-10s ok\n' "$image" "$model"
    else
      printf '%-14s %-10s FAIL:%s (diff -u %s %s)\n' "$image" "$model" "$bad" "$MODELS_DIR/$model/acerctl.txt" "$out_dir/$model.txt"
      failed="$failed $image/$model"
    fi
  done
done
[ -z "$failed" ] || { echo "failed:$failed"; exit 1; }
