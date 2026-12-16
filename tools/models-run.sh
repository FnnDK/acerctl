#!/bin/sh
# Runs acerd against one fixture tree (daemon/internal/hw/testdata/models/*/root)
# and prints a transcript: the status, a fixed list of acerctl commands with
# their output and exit status, the status again and every file acerd wrote.
# tools/models-test.sh runs it on the installed packages in containers and
# compares the transcript with the model's acerctl.txt; --update writes those
# from the binaries built here.
#   sh tools/models-run.sh FIXTURE_ROOT
# ACERD and ACERCTL name the binaries (default: from PATH); BUS=--session uses
# the session bus, otherwise the system bus (root, as acerd.service runs).
set -eu
SRC=$(cd "$1" && pwd)
# BUS is empty or --session, so it is expanded unquoted on purpose (empty means no argument);
# ACERD and ACERCTL are expanded the same way.
ACERD=${ACERD:-acerd} ACERCTL=${ACERCTL:-acerctl} BUS=${BUS:-}
WORK_DIR=$(mktemp -d)
acerd_pid=
trap 'if [ -n "$acerd_pid" ]; then kill "$acerd_pid" 2>/dev/null; wait "$acerd_pid" 2>/dev/null; fi; rm -rf "$WORK_DIR"' EXIT
cp -a "$SRC" "$WORK_DIR/root"
mkdir "$WORK_DIR/state"

$ACERD $BUS --no-polkit --root "$WORK_DIR/root" --state "$WORK_DIR/state/state.json" >"$WORK_DIR/acerd.log" 2>&1 &
acerd_pid=$!
i=0
until grep -q "acerd ready" "$WORK_DIR/acerd.log"; do
  i=$((i + 1))
  if [ $i -gt 100 ] || ! kill -0 "$acerd_pid" 2>/dev/null; then
    echo "acerd did not start:" >&2
    cat "$WORK_DIR/acerd.log" >&2
    exit 1
  fi
  sleep 0.1
done
sleep 1 # the state restore runs right after "ready"

# The version is the build's, not the model's.
print_status() { $ACERCTL $BUS --json status 2>&1 | sed 's/"Version": "[^"]*"/"Version": "VERSION"/'; }
run_acerctl() {
  echo "\$ acerctl $*"
  if out=$($ACERCTL $BUS "$@" 2>&1); then rc=0; else rc=$?; fi
  [ -z "$out" ] || printf '%s\n' "$out"
  echo "[exit $rc]"
}

echo "# status"
print_status
echo "# commands"
run_acerctl setup
run_acerctl mode quiet
run_acerctl mode performance
run_acerctl fan all max
run_acerctl fan cpu 40
run_acerctl fan all auto
run_acerctl kbd timeout 0
run_acerctl usb-charging 20
run_acerctl lcd-overdrive on
run_acerctl boot-sound off
run_acerctl battery limit off
run_acerctl battery limit on
run_acerctl battery calibrate start
echo "# status after"
print_status
echo "# files written"
(cd "$WORK_DIR/root" && find . -type f | sort) | while read -r file_path; do
  cmp -s "$WORK_DIR/root/$file_path" "$SRC/$file_path" 2>/dev/null || printf '%s = %s\n' "${file_path#.}" "$(cat "$WORK_DIR/root/$file_path")"
done
