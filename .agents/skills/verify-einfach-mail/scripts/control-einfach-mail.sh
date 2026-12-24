#!/usr/bin/env bash
set -euo pipefail

ORCA="${ORCA_CLI_COMMAND:-/home/frenico/.config/orca/linux-orca-cli-shim/orca}"
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../../../.." && pwd -P)"

usage() {
  cat <<'USAGE'
Usage: control-einfach-mail.sh <subcommand> [options]

Subcommands:
  build      --run-id <id>
  launch     --run-id <id> [--evidence-dir <dir>] [--preview <scenario>] [--destination <dest>]
  doctor     --run-id <id>
  state      --run-id <id> [orca get-app-state flags...]   (AT-SPI tree, read only)
  wait       --run-id <id> [orca wait flags...]
  ui         --run-id <id> <mygo-automation command> [args...]   (preview only)
  capture    --run-id <id> --name <label> [--feature <id>] [--entry <entry>]
  cleanup    --run-id <id>
  headless
USAGE
}

die() {
  echo "error: $*" >&2
  exit 1
}

validate_run_id() {
  local run_id="$1"
  [[ -n "$run_id" ]] || die "--run-id is required"
  [[ "$run_id" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid --run-id '$run_id' (allowed: [A-Za-z0-9._-])"
}

validate_label() {
  local label="$1"
  [[ -n "$label" ]] || die "--name is required"
  [[ "$label" =~ ^[A-Za-z0-9._-]+$ ]] || die "invalid --name '$label' (allowed: [A-Za-z0-9._-])"
}

scratch_dir_for() {
  printf '/tmp/einfach-mail-verify-%s' "$1"
}

default_evidence_dir_for() {
  printf '/tmp/einfach-mail-verify-evidence/%s' "$1"
}

require_orca() {
  [[ -x "$ORCA" ]] || die "Orca CLI not found or not executable at: $ORCA"
}

load_instance() {
  local run_id="$1"
  validate_run_id "$run_id"
  local scratch
  scratch="$(scratch_dir_for "$run_id")"
  local env_file="$scratch/instance.env"
  [[ -f "$env_file" ]] || die "instance not found for run-id '$run_id' ($env_file missing); run launch first"
  # shellcheck disable=SC1090
  source "$env_file"
}

verify_pid_matches_binary() {
  local pid="$1"
  local expected_bin="$2"
  [[ -n "$pid" ]] || return 1
  kill -0 "$pid" 2>/dev/null || return 1
  local proc_exe expected_real
  proc_exe="$(readlink -f "/proc/$pid/exe" 2>/dev/null || true)"
  expected_real="$(readlink -f "$expected_bin" 2>/dev/null || true)"
  [[ -n "$proc_exe" && -n "$expected_real" && "$proc_exe" == "$expected_real" ]]
}

terminate_verified_pid() {
  local pid="$1"
  local expected_bin="$2"
  if ! kill -0 "$pid" 2>/dev/null; then
    return 0
  fi
  verify_pid_matches_binary "$pid" "$expected_bin" || die "refusing to kill PID $pid: /proc/$pid/exe does not match $expected_bin"
  kill -TERM "$pid" 2>/dev/null || true
  for _ in $(seq 1 25); do
    if ! kill -0 "$pid" 2>/dev/null; then
      return 0
    fi
    sleep 0.2
  done
  verify_pid_matches_binary "$pid" "$expected_bin" || return 0
  kill -KILL "$pid" 2>/dev/null || true
  for _ in $(seq 1 10); do
    if ! kill -0 "$pid" 2>/dev/null; then
      return 0
    fi
    sleep 0.1
  done
}

# run_automation talks to the loaded instance through the session that launch
# opened. Its session file lives in the run's own cache directory.
run_automation() {
  XDG_CACHE_HOME="$XDG_ROOT/cache" MYGO_AUTOMATION_SESSION=default "$(dirname "$BINARY")/mygo-automation" "$@"
}

# build_binary <run-id> <automation: 0|1>. With automation, a build overlay adds
# MyGo's automation plugin to package main without a file in the repository,
# and the plugin's client is built from the same pinned module.
build_binary() {
  local run_id="$1" automation="${2:-0}"
  validate_run_id "$run_id"
  local scratch bin_dir binary git_rev
  scratch="$(scratch_dir_for "$run_id")"
  bin_dir="$scratch/bin"
  binary="$bin_dir/einfach-mail"
  mkdir -p "$bin_dir"
  chmod 700 "$scratch"
  local overlay_flags=()
  if [[ "$automation" == 1 ]]; then
    printf 'package main\n\nimport _ "github.com/egoist/mygo/plugins/automation"\n' >"$scratch/automation.go.overlay"
    python3 -I -c '
import json, sys
print(json.dumps({"Replace": {sys.argv[1]: sys.argv[2]}}))
' "$REPO_ROOT/zz_verify_automation.go" "$scratch/automation.go.overlay" >"$scratch/overlay.json"
    overlay_flags=("-overlay=$scratch/overlay.json")
    (cd "$REPO_ROOT" && CGO_ENABLED=0 go build -o "$bin_dir/mygo-automation" github.com/egoist/mygo/plugins/automation/cmd/mygo-automation)
  fi
  (cd "$REPO_ROOT" && CGO_ENABLED=0 go build "${overlay_flags[@]}" -o "$binary" .)
  git_rev="$(git -C "$REPO_ROOT" rev-parse --short HEAD)"
  printf '%s\n' "$git_rev" >"$bin_dir/git.rev"
  printf 'BINARY=%s\nGIT_REV=%s\n' "$binary" "$git_rev"
}

run_orca_with_json() {
  require_orca
  local has_json=0
  local arg
  for arg in "$@"; do
    if [[ "$arg" == "--json" ]]; then
      has_json=1
    elif [[ "$arg" == "--restore-window" ]]; then
      die "refusing --restore-window without explicit user agreement"
    fi
  done
  if [[ "$has_json" -eq 1 ]]; then
    "$ORCA" "$@"
  else
    "$ORCA" "$@" --json
  fi
}

cmd_build() {
  local run_id=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --run-id) run_id="${2:-}"; shift 2 ;;
      *) die "unknown flag for build: $1" ;;
    esac
  done
  build_binary "$run_id"
}

cmd_launch() {
  require_orca
  local run_id="" evidence_dir="" preview_scenario="" preview_dest=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --run-id) run_id="${2:-}"; shift 2 ;;
      --evidence-dir) evidence_dir="${2:-}"; shift 2 ;;
      --preview) preview_scenario="${2:-}"; shift 2 ;;
      --destination) preview_dest="${2:-}"; shift 2 ;;
      *) die "unknown flag for launch: $1" ;;
    esac
  done
  validate_run_id "$run_id"
  [[ -n "${DISPLAY:-}${WAYLAND_DISPLAY:-}" ]] || die "no DISPLAY or WAYLAND_DISPLAY in environment"

  local scratch xdg_root bin_dir binary git_rev log_path env_file
  scratch="$(scratch_dir_for "$run_id")"
  xdg_root="$scratch/xdg"
  bin_dir="$scratch/bin"
  binary="$bin_dir/einfach-mail"
  log_path="$scratch/app.log"
  env_file="$scratch/instance.env"
  [[ -n "$evidence_dir" ]] || evidence_dir="$(default_evidence_dir_for "$run_id")"

  if [[ -f "$env_file" ]]; then
    # shellcheck disable=SC1090
    source "$env_file"
    if [[ -n "${PID:-}" ]] && verify_pid_matches_binary "$PID" "${BINARY:-$binary}"; then
      die "run-id '$run_id' already has a live instance (PID=$PID); run cleanup or choose a new --run-id"
    fi
  fi

  local automation=0 socket="$scratch/automation.sock"
  [[ -z "$preview_scenario" ]] || automation=1

  mkdir -p "$xdg_root/config" "$xdg_root/data" "$xdg_root/cache" "$evidence_dir"
  build_binary "$run_id" "$automation" >/dev/null
  git_rev="$(cat "$bin_dir/git.rev")"

  local launch_env=(
    "XDG_CONFIG_HOME=$xdg_root/config"
    "XDG_DATA_HOME=$xdg_root/data"
    "XDG_CACHE_HOME=$xdg_root/cache"
  )
  if [[ -n "$preview_scenario" ]]; then
    launch_env+=("EINFACH_MAIL_UI_PREVIEW_SCENARIO=$preview_scenario" "MYGO_AUTOMATION=$socket")
  fi
  if [[ -n "$preview_dest" ]]; then
    launch_env+=("EINFACH_MAIL_UI_PREVIEW_DESTINATION=$preview_dest")
  fi

  env -u MYGO_AUTOMATION "${launch_env[@]}" "$binary" </dev/null >"$log_path" 2>&1 &
  local pid=$!

  python3 -c '
import json, shlex, sys
keys = ["RUN_ID", "PID", "BINARY", "GIT_REV", "XDG_ROOT", "LOG_PATH", "EVIDENCE_DIR", "REPO_ROOT", "AUTOMATION"]
vals = sys.argv[1:]
for k, v in zip(keys, vals):
    print(f"{k}={shlex.quote(v)}")
' "$run_id" "$pid" "$binary" "$git_rev" "$xdg_root" "$log_path" "$evidence_dir" "$REPO_ROOT" "$automation" >"$env_file"

  local wait_json=""
  if ! wait_json="$("$ORCA" computer wait --app "pid:$pid" --window-title "Einfach Mail" --timeout 15000 --json 2>&1)"; then
    terminate_verified_pid "$pid" "$binary" || true
    echo "$wait_json" >&2
    die "Einfach Mail window did not become ready on AT-SPI (see $log_path)"
  fi

  if [[ "$automation" == 1 ]]; then
    for _ in $(seq 1 50); do
      [[ -S "$socket" ]] && break
      sleep 0.1
    done
    if ! XDG_CACHE_HOME="$xdg_root/cache" MYGO_AUTOMATION_SESSION=default "$bin_dir/mygo-automation" open --socket "$socket" >/dev/null; then
      terminate_verified_pid "$pid" "$binary" || true
      die "automation socket did not open (see $log_path)"
    fi
  fi

  python3 -c '
import json, sys
wait_data = json.loads(sys.argv[1])
out = {
  "ok": True,
  "runId": sys.argv[2],
  "pid": int(sys.argv[3]),
  "gitRev": sys.argv[4],
  "binary": sys.argv[5],
  "xdgRoot": sys.argv[6],
  "logPath": sys.argv[7],
  "evidenceDir": sys.argv[8],
  "wait": wait_data.get("result", {}).get("wait"),
  "windows": wait_data.get("result", {}).get("windows"),
}
print(json.dumps(out, indent=2))
' "$wait_json" "$run_id" "$pid" "$git_rev" "$binary" "$xdg_root" "$log_path" "$evidence_dir"
}

cmd_doctor() {
  require_orca
  local run_id=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --run-id) run_id="${2:-}"; shift 2 ;;
      *) die "unknown flag for doctor: $1" ;;
    esac
  done
  load_instance "$run_id"

  kill -0 "$PID" 2>/dev/null || die "process PID=$PID is not alive"
  verify_pid_matches_binary "$PID" "$BINARY" || die "/proc/$PID/exe does not match $BINARY"

  local current_rev
  current_rev="$(git -C "$REPO_ROOT" rev-parse --short HEAD)"
  [[ "$current_rev" == "$GIT_REV" ]] || die "repo HEAD ($current_rev) differs from running build ($GIT_REV); relaunch after rebuilding"

  python3 -c '
import os, sys
pid, xdg_root = sys.argv[1], sys.argv[2]
raw = open(f"/proc/{pid}/environ", "rb").read().split(b"\0")
env = {}
for item in raw:
    if b"=" in item:
        k, v = item.split(b"=", 1)
        env[k.decode("utf-8", "replace")] = v.decode("utf-8", "replace")
for var in ("XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME"):
    val = env.get(var, "")
    if not val.startswith(xdg_root + "/"):
        sys.stderr.write(f"error: {var}={val!r} is not isolated under {xdg_root!r}\n")
        sys.exit(1)
' "$PID" "$XDG_ROOT"

  if [[ "${AUTOMATION:-0}" == 1 ]]; then
    run_automation windows | grep -qF '"Einfach Mail"' || die "automation session does not list the Einfach Mail window"
  fi

  local win_json state_json
  win_json="$("$ORCA" computer list-windows --app "pid:$PID" --json)"
  state_json="$("$ORCA" computer get-app-state --app "pid:$PID" --no-screenshot --json)"

  python3 -c '
import json, sys
win_data = json.loads(sys.argv[1])
state_data = json.loads(sys.argv[2])
windows = win_data.get("result", {}).get("windows", [])
if not any(w.get("title") == "Einfach Mail" for w in windows):
    sys.stderr.write("error: window titled Einfach Mail missing from list-windows\n")
    sys.exit(1)
tree = state_data.get("result", {}).get("snapshot", {}).get("treeText", "")
if not tree.strip():
    sys.stderr.write("error: empty accessibility treeText from get-app-state\n")
    sys.exit(1)
print(json.dumps({
    "ok": True,
    "runId": sys.argv[3],
    "pid": int(sys.argv[4]),
    "gitRev": sys.argv[5],
    "xdgRoot": sys.argv[6],
    "evidenceDir": sys.argv[7],
    "windowCount": len(windows),
    "elementCount": state_data.get("result", {}).get("snapshot", {}).get("elementCount"),
}, indent=2))
' "$win_json" "$state_json" "$RUN_ID" "$PID" "$GIT_REV" "$XDG_ROOT" "$EVIDENCE_DIR"
}

cmd_forward() {
  local sub="$1"
  shift
  local run_id=""
  local forward=()
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --run-id) run_id="${2:-}"; shift 2 ;;
      *) forward+=("$1"); shift ;;
    esac
  done
  load_instance "$run_id"
  verify_pid_matches_binary "$PID" "$BINARY" || die "PID $PID is no longer running $BINARY; inspect cleanup/relaunch"
  run_orca_with_json computer "$sub" --app "pid:$PID" "${forward[@]}"
}

cmd_ui() {
  local run_id=""
  local forward=()
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --run-id) run_id="${2:-}"; shift 2 ;;
      --session|--session=*) die "refusing $1: ui only drives the instance of --run-id" ;;
      *) forward+=("$1"); shift ;;
    esac
  done
  load_instance "$run_id"
  [[ "${AUTOMATION:-0}" == 1 ]] || die "run-id '$run_id' is not a preview instance; only preview instances can be driven"
  verify_pid_matches_binary "$PID" "$BINARY" || die "PID $PID is no longer running $BINARY; inspect cleanup/relaunch"
  case "${forward[0]:-}" in
    snapshot|diff|windows|window|press|focus|fill|act|click|pointer|wheel|type|key|menu|wait|screenshot) ;;
    *) die "unsupported ui command '${forward[0]:-}'" ;;
  esac
  run_automation "${forward[@]}"
}

cmd_capture() {
  require_orca
  local run_id="" name="" feature="" entry=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --run-id) run_id="${2:-}"; shift 2 ;;
      --name) name="${2:-}"; shift 2 ;;
      --feature) feature="${2:-}"; shift 2 ;;
      --entry) entry="${2:-}"; shift 2 ;;
      *) die "unknown flag for capture: $1" ;;
    esac
  done
  load_instance "$run_id"
  validate_label "$name"
  verify_pid_matches_binary "$PID" "$BINARY" || die "PID $PID is not running $BINARY"

  mkdir -p "$EVIDENCE_DIR"
  local state_file="$EVIDENCE_DIR/$name.state.json"
  local a11y_file="$EVIDENCE_DIR/$name.a11y.txt"
  local png_file="$EVIDENCE_DIR/$name.png"
  local meta_file="$EVIDENCE_DIR/$name.meta.json"

  "$ORCA" computer get-app-state --app "pid:$PID" --no-screenshot --json >"$state_file"

  local snapshot_file="" shot_file=""
  if [[ "${AUTOMATION:-0}" == 1 ]]; then
    snapshot_file="$EVIDENCE_DIR/$name.snapshot.txt"
    shot_file="$png_file"
    run_automation snapshot >"$snapshot_file"
    run_automation screenshot "$shot_file" >/dev/null
  fi

  python3 -c '
import datetime, json, sys
from pathlib import Path

state_path, a11y_path, meta_path = map(Path, sys.argv[1:4])
snapshot_path, png_path = sys.argv[4:6]
run_id, git_rev, pid, feature, entry = sys.argv[6:11]
data = json.loads(state_path.read_text(encoding="utf-8"))
res = data.get("result", {})
tree = res.get("snapshot", {}).get("treeText", "")
a11y_path.write_text(tree + ("\n" if tree and not tree.endswith("\n") else ""), encoding="utf-8")

meta = {
    "runId": run_id,
    "feature": feature,
    "entry": entry,
    "gitRev": git_rev,
    "pid": int(pid),
    "capturedAt": datetime.datetime.now(datetime.timezone.utc).isoformat(),
    "elementCount": res.get("snapshot", {}).get("elementCount"),
    "artifacts": {
        "stateJson": str(state_path),
        "a11yTree": str(a11y_path),
        "uiSnapshot": snapshot_path or None,
        "screenshotPng": png_path or None,
        "metaJson": str(meta_path),
    },
}
meta_path.write_text(json.dumps(meta, indent=2) + "\n", encoding="utf-8")
print(json.dumps(meta, indent=2))
' "$state_file" "$a11y_file" "$meta_file" "$snapshot_file" "$shot_file" "$RUN_ID" "$GIT_REV" "$PID" "$feature" "$entry"
}

cmd_cleanup() {
  local run_id=""
  while [[ $# -gt 0 ]]; do
    case "$1" in
      --run-id) run_id="${2:-}"; shift 2 ;;
      *) die "unknown flag for cleanup: $1" ;;
    esac
  done
  validate_run_id "$run_id"
  local scratch
  scratch="$(scratch_dir_for "$run_id")"
  if [[ ! -d "$scratch" ]]; then
    echo "no scratch dir for run-id '$run_id' ($scratch)"
    return 0
  fi

  local pid="" binary="" xdg_root="$scratch/xdg" evidence_dir=""
  evidence_dir="$(default_evidence_dir_for "$run_id")"
  if [[ -f "$scratch/instance.env" ]]; then
    # shellcheck disable=SC1090
    source "$scratch/instance.env"
    pid="${PID:-}"
    binary="${BINARY:-}"
    xdg_root="${XDG_ROOT:-$xdg_root}"
    evidence_dir="${EVIDENCE_DIR:-$evidence_dir}"
  fi

  if [[ -n "$pid" ]]; then
    terminate_verified_pid "$pid" "$binary"
  fi

  local win_state="$xdg_root/config/einfach-mail/window-state.json"
  local win_state_saved="false"
  [[ -f "$win_state" ]] && win_state_saved="true"

  rm -rf "$scratch"

  python3 -c '
import json, os, sys
ev_dir = sys.argv[4]
files = sorted(os.listdir(ev_dir)) if os.path.isdir(ev_dir) else []
print(json.dumps({
    "ok": True,
    "runId": sys.argv[1],
    "stoppedPid": int(sys.argv[2]) if sys.argv[2] else None,
    "windowStateSavedBeforeCleanup": sys.argv[3] == "true",
    "scratchRemoved": sys.argv[5],
    "evidenceDir": ev_dir,
    "survivingEvidenceFiles": files,
}, indent=2))
' "$run_id" "$pid" "$win_state_saved" "$evidence_dir" "$scratch"
}

cmd_headless() {
  cd "$REPO_ROOT"
  CGO_ENABLED=0 go test -count=1 . ./internal/app ./internal/ui/...
  for pkg in . internal/app internal/ui/theme internal/ui/icons internal/ui/components internal/ui/settings internal/ui/account internal/ui/workspace internal/ui/mail internal/ui/calendar internal/ui/contacts; do
    go tool mygo vet "$pkg"
  done
}

sub="${1:-}"
[[ -n "$sub" ]] || { usage >&2; exit 2; }
shift

case "$sub" in
  build) cmd_build "$@" ;;
  launch) cmd_launch "$@" ;;
  doctor) cmd_doctor "$@" ;;
  state) cmd_forward "get-app-state" "$@" --no-screenshot ;;
  wait) cmd_forward "wait" "$@" ;;
  ui) cmd_ui "$@" ;;
  capture) cmd_capture "$@" ;;
  cleanup) cmd_cleanup "$@" ;;
  headless) cmd_headless ;;
  -h|--help|help) usage ;;
  *) die "unknown subcommand '$sub'" ;;
esac
