#!/usr/bin/env bash
#
# WrongProxy development launcher (Go backend + Vite frontend).
#
# Usage:
#   ./dev.sh start        start in the background (default)
#   ./dev.sh start --fg   start in the foreground; Ctrl-C stops both
#   ./dev.sh stop         stop tracked processes and listeners on dev ports
#   ./dev.sh restart      stop, then start in the background
#   ./dev.sh status       show process/listener state (always exits 0)
#
set -euo pipefail
cd "$(dirname "$0")"

ROOT_DIR="$(pwd)"
WEBUI_DIR="$ROOT_DIR/webui"
DEV_DIR="$ROOT_DIR/.wrongstack/dev"
PID_FILE="$DEV_DIR/dev.pid"
LOG_FILE="$DEV_DIR/dev.log"
BACKEND_BIN="$DEV_DIR/wrongproxy-dev"
BACKEND_PORT=8000
VITE_PORT=5173

mkdir -p "$DEV_DIR"

command_name="${1:-start}"
mode="${2:-}"

# --- environment -------------------------------------------------------------

load_env() {
  [[ -f "$ROOT_DIR/.env" ]] || return 0

  local line key value
  while IFS= read -r line || [[ -n "$line" ]]; do
    [[ -z "$line" || "$line" =~ ^[[:space:]]*# ]] && continue
    line="${line#export }"
    [[ "$line" == *=* ]] || continue

    key="${line%%=*}"
    value="${line#*=}"
    key="${key//[[:space:]]/}"
    [[ "$key" =~ ^[A-Za-z_][A-Za-z0-9_]*$ ]] || continue

    value="${value#"${value%%[![:space:]]*}"}"
    value="${value%"${value##*[![:space:]]}"}"
    if [[ "$value" == \"*\" && "$value" == *\" ]]; then
      value="${value:1:${#value}-2}"
    elif [[ "$value" == \'*\' && "$value" == *\' ]]; then
      value="${value:1:${#value}-2}"
    fi

    [[ -n "$value" ]] || continue
    [[ -n "${!key:-}" ]] || export "$key=$value"
  done < "$ROOT_DIR/.env"
}

load_env

# --- process helpers ---------------------------------------------------------

require_tools() {
  local tool
  for tool in go node npm lsof; do
    command -v "$tool" >/dev/null 2>&1 || {
      echo "[dev] missing dependency: $tool" >&2
      exit 1
    }
  done
}

listener_pids() {
  local port="$1"
  lsof -nP -iTCP:"$port" -sTCP:LISTEN -t 2>/dev/null || true
}

pid_alive() {
  local pid="${1:-}"
  [[ "$pid" =~ ^[0-9]+$ ]] && kill -0 "$pid" 2>/dev/null
}

read_pids() {
  supervisor_pid=""
  backend_pid=""
  vite_pid=""

  [[ -f "$PID_FILE" ]] || return 0
  # Format: supervisor backend vite
  read -r supervisor_pid backend_pid vite_pid < "$PID_FILE" || true

  [[ "$supervisor_pid" =~ ^[0-9]+$ ]] || supervisor_pid=""
  [[ "$backend_pid" =~ ^[0-9]+$ ]] || backend_pid=""
  [[ "$vite_pid" =~ ^[0-9]+$ ]] || vite_pid=""
}

wait_for_pid_exit() {
  local pid="$1" attempts="${2:-50}" i=0
  while pid_alive "$pid" && (( i < attempts )); do
    sleep 0.1
    (( i += 1 ))
  done
  ! pid_alive "$pid"
}

terminate_pid() {
  local pid="$1"
  pid_alive "$pid" || return 0
  kill -TERM "$pid" 2>/dev/null || true
  if ! wait_for_pid_exit "$pid" 30; then
    kill -KILL "$pid" 2>/dev/null || true
    wait_for_pid_exit "$pid" 20 || true
  fi
}

# Kill all listeners on the two dedicated development ports. This is
# intentional: `stop` must also recover orphan processes after a crash or a
# stale/missing PID file, which was the old launcher's main failure mode.
clear_dev_ports() {
  local port pid
  for port in "$BACKEND_PORT" "$VITE_PORT"; do
    for pid in $(listener_pids "$port"); do
      echo "[dev] stopping listener on :$port (pid=$pid)"
      terminate_pid "$pid"
    done
  done
}

# --- commands ----------------------------------------------------------------

build_backend() {
  echo "[dev] building backend..."
  go build -trimpath -o "$BACKEND_BIN" ./cmd/wrongproxy
}

ensure_webui_deps() {
  if [[ ! -d "$WEBUI_DIR/node_modules" ]]; then
    echo "[dev] installing webui dependencies..."
    (cd "$WEBUI_DIR" && npm install)
  fi
}

start_background() {
  read_pids
  if pid_alive "$supervisor_pid" || [[ -n "$(listener_pids "$BACKEND_PORT")" ]]; then
    echo "[dev] already running or :$BACKEND_PORT is occupied; use ./dev.sh restart" >&2
    status_instance
    exit 1
  fi

  ensure_webui_deps
  build_backend
  : > "$LOG_FILE"

  # Portable supervisor: no `setsid` (not available on macOS). It owns two
  # directly tracked children and writes all three PIDs before waiting.
  nohup bash -c '
    root="$1"
    webui="$2"
    backend_bin="$3"
    pid_file="$4"

    backend_pid=""
    vite_pid=""
    cleanup() {
      trap - EXIT INT TERM
      [[ -n "$backend_pid" ]] && kill -TERM "$backend_pid" 2>/dev/null || true
      [[ -n "$vite_pid" ]] && kill -TERM "$vite_pid" 2>/dev/null || true
      wait "$backend_pid" 2>/dev/null || true
      wait "$vite_pid" 2>/dev/null || true
      rm -f "$pid_file"
    }
    trap cleanup EXIT INT TERM

    "$backend_bin" &
    backend_pid=$!
    (cd "$webui" && exec npm run dev) &
    vite_pid=$!
    printf "%s %s %s\n" "$$" "$backend_pid" "$vite_pid" > "$pid_file"

    while kill -0 "$backend_pid" 2>/dev/null && kill -0 "$vite_pid" 2>/dev/null; do
      sleep 0.5
    done
    exit 1
  ' -- "$ROOT_DIR" "$WEBUI_DIR" "$BACKEND_BIN" "$PID_FILE" \
    >> "$LOG_FILE" 2>&1 < /dev/null &
  local spawned_pid=$!
  disown "$spawned_pid" 2>/dev/null || true

  local i
  for i in {1..50}; do
    read_pids
    if pid_alive "$supervisor_pid" && pid_alive "$backend_pid" && pid_alive "$vite_pid"; then
      break
    fi
    sleep 0.1
  done

  read_pids
  if ! pid_alive "$supervisor_pid" || ! pid_alive "$backend_pid" || ! pid_alive "$vite_pid"; then
    echo "[dev] failed to start; last log lines:" >&2
    tail -30 "$LOG_FILE" >&2 || true
    rm -f "$PID_FILE"
    exit 1
  fi

  # Require the backend listener as the final readiness check.
  for i in {1..50}; do
    [[ -n "$(listener_pids "$BACKEND_PORT")" ]] && break
    sleep 0.1
  done
  if [[ -z "$(listener_pids "$BACKEND_PORT")" ]]; then
    echo "[dev] backend did not listen on :$BACKEND_PORT; last log lines:" >&2
    tail -30 "$LOG_FILE" >&2 || true
    stop_instance
    exit 1
  fi

  echo "[dev] started (supervisor=$supervisor_pid backend=$backend_pid vite=$vite_pid)"
  echo "[dev] backend  → http://localhost:$BACKEND_PORT"
  echo "[dev] frontend → http://localhost:$VITE_PORT"
  echo "[dev] log      → $LOG_FILE"
}

start_foreground() {
  ensure_webui_deps
  build_backend

  backend_pid=""
  vite_pid=""
  cleanup_foreground() {
    trap - EXIT INT TERM
    [[ -n "$backend_pid" ]] && terminate_pid "$backend_pid"
    [[ -n "$vite_pid" ]] && terminate_pid "$vite_pid"
    rm -f "$PID_FILE"
  }
  trap cleanup_foreground EXIT INT TERM

  "$BACKEND_BIN" &
  backend_pid=$!
  (cd "$WEBUI_DIR" && exec npm run dev) &
  vite_pid=$!
  printf "%s %s %s\n" "$$" "$backend_pid" "$vite_pid" > "$PID_FILE"

  echo "[dev] foreground (backend=$backend_pid vite=$vite_pid); Ctrl-C stops both"
  while pid_alive "$backend_pid" && pid_alive "$vite_pid"; do
    sleep 0.5
  done
}

stop_instance() {
  read_pids
  local had_process=0

  # Stop children before the supervisor, because the supervisor's trap also
  # attempts cleanup. All operations are idempotent.
  if pid_alive "$backend_pid"; then
    echo "[dev] stopping backend (pid=$backend_pid)"
    terminate_pid "$backend_pid"
    had_process=1
  fi
  if pid_alive "$vite_pid"; then
    echo "[dev] stopping Vite (pid=$vite_pid)"
    terminate_pid "$vite_pid"
    had_process=1
  fi
  if pid_alive "$supervisor_pid"; then
    echo "[dev] stopping supervisor (pid=$supervisor_pid)"
    terminate_pid "$supervisor_pid"
    had_process=1
  fi

  # Always sweep ports so stale/missing PID files no longer make stop useless.
  if [[ -n "$(listener_pids "$BACKEND_PORT")$(listener_pids "$VITE_PORT")" ]]; then
    clear_dev_ports
    had_process=1
  fi

  rm -f "$PID_FILE"
  if [[ "$had_process" -eq 1 ]]; then
    echo "[dev] stopped"
  else
    echo "[dev] nothing to stop"
  fi
}

status_instance() {
  read_pids
  local backend_listeners vite_listeners
  backend_listeners="$(listener_pids "$BACKEND_PORT" | tr '\n' ' ')"
  vite_listeners="$(listener_pids "$VITE_PORT" | tr '\n' ' ')"

  if pid_alive "$supervisor_pid" && pid_alive "$backend_pid" && pid_alive "$vite_pid"; then
    echo "[dev] running (supervisor=$supervisor_pid backend=$backend_pid vite=$vite_pid)"
  elif [[ -n "$backend_listeners$vite_listeners" ]]; then
    echo "[dev] untracked listener(s): :$BACKEND_PORT [$backend_listeners] :$VITE_PORT [$vite_listeners]"
  else
    echo "[dev] not running"
  fi
  return 0
}

require_tools

case "$command_name" in
  start)
    if [[ "$mode" == "--fg" ]]; then
      start_foreground
    elif [[ -z "$mode" ]]; then
      start_background
    else
      echo "dev.sh: unsupported start option '$mode'" >&2
      exit 2
    fi
    ;;
  stop)
    stop_instance
    ;;
  restart)
    stop_instance
    start_background
    ;;
  status)
    status_instance
    ;;
  help|-h|--help)
    sed -n '3,12p' "$0"
    ;;
  *)
    echo "dev.sh: unknown command '$command_name' (start | stop | restart | status)" >&2
    exit 2
    ;;
esac
