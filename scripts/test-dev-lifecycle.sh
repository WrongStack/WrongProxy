#!/usr/bin/env bash
# End-to-end lifecycle test for dev.sh on macOS (Darwin) and Linux.
#
# This test starts the real WrongProxy backend and Vite frontend, validates
# their listeners and tracked PIDs, restarts them, and proves stop removes
# both the PID file and every listener on the dedicated development ports.
#
# It intentionally refuses to run when :8000 or :5173 is already occupied,
# so it never disrupts a developer's existing session.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
DEV_SH="$ROOT_DIR/dev.sh"
PID_FILE="$ROOT_DIR/.wrongstack/dev/dev.pid"
BACKEND_PORT=8000
VITE_PORT=5173
TMP_DIR="$ROOT_DIR/.temp_files/dev-lifecycle-test"

mkdir -p "$TMP_DIR"

fail() {
  echo "[dev-lifecycle-test] FAIL: $*" >&2
  exit 1
}

note() {
  echo "[dev-lifecycle-test] $*"
}

listener_pids() {
  local port="$1"
  lsof -nP -iTCP:"$port" -sTCP:LISTEN -t 2>/dev/null || true
}

pid_alive() {
  local pid="${1:-}"
  [[ "$pid" =~ ^[0-9]+$ ]] && kill -0 "$pid" 2>/dev/null
}

wait_for_listener() {
  local port="$1" attempts="${2:-100}" i=0
  while (( i < attempts )); do
    [[ -n "$(listener_pids "$port")" ]] && return 0
    sleep 0.1
    (( i += 1 ))
  done
  return 1
}

wait_for_no_listener() {
  local port="$1" attempts="${2:-100}" i=0
  while (( i < attempts )); do
    [[ -z "$(listener_pids "$port")" ]] && return 0
    sleep 0.1
    (( i += 1 ))
  done
  return 1
}

read_pid_tuple() {
  [[ -f "$PID_FILE" ]] || return 1
  read -r supervisor_pid backend_pid vite_pid < "$PID_FILE" || return 1
  [[ "$supervisor_pid" =~ ^[0-9]+$ ]] || return 1
  [[ "$backend_pid" =~ ^[0-9]+$ ]] || return 1
  [[ "$vite_pid" =~ ^[0-9]+$ ]] || return 1
}

assert_tracked_processes_alive() {
  read_pid_tuple || fail "PID file missing or malformed: $PID_FILE"
  pid_alive "$supervisor_pid" || fail "supervisor PID $supervisor_pid is not alive"
  pid_alive "$backend_pid" || fail "backend PID $backend_pid is not alive"
  pid_alive "$vite_pid" || fail "Vite PID $vite_pid is not alive"
}

assert_running() {
  local status
  status="$($DEV_SH status)"
  [[ "$status" == *"[dev] running"* ]] || fail "status did not report running: $status"
  assert_tracked_processes_alive
  wait_for_listener "$BACKEND_PORT" || fail "backend listener did not appear on :$BACKEND_PORT"
  wait_for_listener "$VITE_PORT" || fail "Vite listener did not appear on :$VITE_PORT"
}

assert_stopped() {
  local status
  status="$($DEV_SH status)"
  [[ "$status" == *"[dev] not running"* ]] || fail "status did not report not running: $status"
  [[ ! -f "$PID_FILE" ]] || fail "PID file still exists after stop: $PID_FILE"
  wait_for_no_listener "$BACKEND_PORT" || fail "backend listener remains on :$BACKEND_PORT"
  wait_for_no_listener "$VITE_PORT" || fail "Vite listener remains on :$VITE_PORT"
}

cleanup() {
  "$DEV_SH" stop >/dev/null 2>&1 || true
  rm -rf "$TMP_DIR"
}
trap cleanup EXIT INT TERM

case "$(uname -s)" in
  Darwin|Linux)
    note "platform=$(uname -s)"
    ;;
  *)
    fail "unsupported platform $(uname -s); expected Darwin or Linux"
    ;;
esac

for tool in bash go node npm lsof curl; do
  command -v "$tool" >/dev/null 2>&1 || fail "missing dependency: $tool"
done

[[ -x "$DEV_SH" ]] || fail "$DEV_SH is not executable"
bash -n "$DEV_SH" || fail "dev.sh syntax check failed"

# Refuse to disturb an existing development session or unrelated listener.
for port in "$BACKEND_PORT" "$VITE_PORT"; do
  occupied="$(listener_pids "$port" | tr '\n' ' ')"
  [[ -z "$occupied" ]] || fail ":$port is already occupied by pid(s): $occupied"
done

if [[ -f "$PID_FILE" ]]; then
  read_pid_tuple || true
  if pid_alive "${supervisor_pid:-}" || pid_alive "${backend_pid:-}" || pid_alive "${vite_pid:-}"; then
    fail "live tracked process exists; stop it before running this test"
  fi
  # A stale PID file is safe to remove and is itself a state the launcher must
  # recover from.
  rm -f "$PID_FILE"
fi

note "start"
"$DEV_SH" start | tee "$TMP_DIR/start.out"
assert_running
first_tuple="$(cat "$PID_FILE")"
read -r first_supervisor first_backend first_vite <<< "$first_tuple"

# Confirm the listener is the tracked backend and that the API responds.
backend_listener="$(listener_pids "$BACKEND_PORT" | head -1)"
[[ "$backend_listener" == "$first_backend" ]] || \
  fail "backend listener PID $backend_listener does not match tracked PID $first_backend"
curl -fsS --max-time 5 "http://127.0.0.1:$BACKEND_PORT/api/stats" \
  > "$TMP_DIR/stats-before-restart.json" || fail "backend API did not respond before restart"

note "restart"
"$DEV_SH" restart | tee "$TMP_DIR/restart.out"
assert_running
second_tuple="$(cat "$PID_FILE")"
read -r second_supervisor second_backend second_vite <<< "$second_tuple"

[[ "$first_tuple" != "$second_tuple" ]] || fail "restart reused the complete PID tuple: $first_tuple"
[[ "$first_supervisor" != "$second_supervisor" ]] || fail "restart reused supervisor PID $first_supervisor"
[[ "$first_backend" != "$second_backend" ]] || fail "restart reused backend PID $first_backend"
[[ "$first_vite" != "$second_vite" ]] || fail "restart reused Vite PID $first_vite"

backend_listener="$(listener_pids "$BACKEND_PORT" | head -1)"
[[ "$backend_listener" == "$second_backend" ]] || \
  fail "restarted backend listener PID $backend_listener does not match tracked PID $second_backend"
curl -fsS --max-time 5 "http://127.0.0.1:$BACKEND_PORT/api/stats" \
  > "$TMP_DIR/stats-after-restart.json" || fail "backend API did not respond after restart"

note "stop"
"$DEV_SH" stop | tee "$TMP_DIR/stop.out"
assert_stopped

note "PASS: start, status, restart, stop, PID cleanup, and listener cleanup"
