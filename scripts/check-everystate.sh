#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd -P)"

SYNC_COMMIT="da20c8801"
EVERYSTATE_VERSION="0.4.13"
RELEASE_URL="https://github.com/mattzcarey/everystate/releases/download/v${EVERYSTATE_VERSION}"
CACHE_DIR="${XDG_CACHE_HOME:-$HOME/.cache}/einfach-mail-formal/everystate-${EVERYSTATE_VERSION}"
SPEC_DIR="$REPO_ROOT/formal"

COVERED_PATHS=(
  "internal/application/shared/reservations.go"
  "internal/application/shared/recovery.go"
  "internal/application/mail/send.go"
  "internal/application/mail/drafts.go"
  "internal/application/mail/empty_folder.go"
  "internal/application/mail/folders.go"
  "internal/application/mail/sync.go"
  "internal/application/mail/actions.go"
  "internal/application/mail/workflow.go"
  "internal/application/mail/permanent_delete.go"
  "internal/application/mail/categories.go"
  "internal/application/mail/classification.go"
  "internal/persistence/mail/pending_send.go"
  "internal/persistence/mail/pending_draft.go"
  "internal/persistence/mail/sync.go"
  "internal/persistence/mail/messages.go"
  "internal/application/calendar/workflow.go"
  "internal/persistence/calendar/writes.go"
  "internal/persistence/calendar/sync.go"
  "internal/ui/calendar/actions.go"
  "internal/ui/calendar/composer.go"
  "internal/application/account/cancellation.go"
  "internal/application/account/session.go"
  "internal/application/account/workflow.go"
  "internal/providers/ews/provider/account.go"
  "internal/providers/ews/autodiscover/discover.go"
  "internal/providers/ews/autodiscover/redirect.go"
  "internal/providers/ews/autodiscover/seed.go"
  "internal/application/account/discovery_seed.go"
)

# select_model sets MODEL_SPEC and MODEL_CONFIG for a named model. The cache
# model runs the config without its open known finding; see
# formal-verify-cache-lifecycle for that finding.
select_model() {
  case "$1" in
    cache) MODEL_SPEC="$SPEC_DIR/CacheLifecycle.tla" MODEL_CONFIG="$SPEC_DIR/CacheLifecycle.without-known-finding.cfg" ;;
    mail) MODEL_SPEC="$SPEC_DIR/MailWriteSafety.tla" MODEL_CONFIG="$SPEC_DIR/MailWriteSafety.cfg" ;;
    calendar) MODEL_SPEC="$SPEC_DIR/CalendarWriteSafety.tla" MODEL_CONFIG="$SPEC_DIR/CalendarWriteSafety.cfg" ;;
    account) MODEL_SPEC="$SPEC_DIR/AccountLifecycle.tla" MODEL_CONFIG="$SPEC_DIR/AccountLifecycle.cfg" ;;
    *) die "unknown model: $1 (want all, cache, mail, calendar, or account)" ;;
  esac
}

die() {
  echo "error: $*" >&2
  exit 2
}

usage() {
  printf '%s\n' \
    "Usage: check-everystate.sh [options]" \
    "" \
    "Runs the pinned everystate v${EVERYSTATE_VERSION} TLA+ model checker." \
    "" \
    "Options:" \
    "  --model <name>     all | cache | mail | calendar | account (default: all)" \
    "  --spec <path>      TLA+ module to check instead of a named model" \
    "  --config <path>    config file (default: the module's .cfg, or the model's config)" \
    "  --workers <n>      worker threads, or auto (default: 1)" \
    "  --check-sync       check whether covered Go files changed since sync commit $SYNC_COMMIT" \
    "  -h, --help         show this help" \
    "" \
    "Environment:" \
    "  EVERYSTATE_BIN     use this everystate binary instead of the pinned download"
}

# select_asset sets ASSET and ASSET_SHA256 for this machine.
select_asset() {
  [[ "$(uname -s)" == "Linux" ]] || die "no pinned everystate build for $(uname -s)/$(uname -m); set EVERYSTATE_BIN"
  case "$(uname -m)" in
    x86_64)
      ASSET="everystate-linux-x64.tar.gz"
      ASSET_SHA256="5eed54097e679e41b8e669b2b701eaf6c9b56167fd51589d611f8330968f9691"
      ;;
    aarch64|arm64)
      ASSET="everystate-linux-arm64.tar.gz"
      ASSET_SHA256="932de13ec3686c40b46abca388408d61f9de7dba7a893144565ea3f658e16231"
      ;;
    *) die "no pinned everystate build for $(uname -s)/$(uname -m); set EVERYSTATE_BIN" ;;
  esac
}

sha256_of() {
  sha256sum "$1" | awk '{print $1}'
}

# ensure_everystate sets EVERYSTATE to a verified everystate binary. Only the
# release tarball is cached, and its SHA-256 is checked against the pinned
# constant on every run. The binary is extracted from that verified tarball into
# the per-run scratch directory, so no cached binary can be swapped.
ensure_everystate() {
  if [[ -n "${EVERYSTATE_BIN:-}" ]]; then
    [[ -x "$EVERYSTATE_BIN" ]] || die "EVERYSTATE_BIN is not executable: $EVERYSTATE_BIN"
    EVERYSTATE="$EVERYSTATE_BIN"
    return
  fi
  select_asset
  local asset="$ASSET" expected="$ASSET_SHA256" tarball
  tarball="$CACHE_DIR/$asset"
  mkdir -p "$CACHE_DIR"

  if [[ ! -f "$tarball" ]]; then
    local tmp_tarball="$tarball.tmp.$$"
    echo "Downloading everystate v${EVERYSTATE_VERSION} ($asset) ..." >&2
    if ! curl -fsSL "$RELEASE_URL/$asset" -o "$tmp_tarball"; then
      rm -f "$tmp_tarball"
      die "failed to download $RELEASE_URL/$asset"
    fi
    if [[ "$(sha256_of "$tmp_tarball")" != "$expected" ]]; then
      rm -f "$tmp_tarball"
      die "SHA-256 mismatch for downloaded $asset (expected $expected)"
    fi
    mv -f "$tmp_tarball" "$tarball"
  fi
  [[ "$(sha256_of "$tarball")" == "$expected" ]] || die "SHA-256 mismatch for $tarball (expected $expected)"

  mkdir -p "$TMP_DIR/bin"
  tar -xzf "$tarball" --no-same-owner -C "$TMP_DIR/bin" everystate || die "failed to extract everystate from $tarball"
  [[ -f "$TMP_DIR/bin/everystate" && ! -L "$TMP_DIR/bin/everystate" ]] || die "extracted everystate is not a regular file"
  chmod 0755 "$TMP_DIR/bin/everystate"
  EVERYSTATE="$TMP_DIR/bin/everystate"
}

cmd_check_sync() {
  if ! git -C "$REPO_ROOT" rev-parse --verify "${SYNC_COMMIT}^{commit}" >/dev/null 2>&1; then
    die "sync commit $SYNC_COMMIT not found in $REPO_ROOT"
  fi
  local committed_changes worktree_changes
  committed_changes="$(git -C "$REPO_ROOT" diff --name-only "${SYNC_COMMIT}..HEAD" -- "${COVERED_PATHS[@]}")"
  worktree_changes="$(git -C "$REPO_ROOT" status --porcelain -- "${COVERED_PATHS[@]}")"
  if [[ -n "$committed_changes" || -n "$worktree_changes" ]]; then
    echo "SYNC STALE: write-safety covered Go files changed since commit $SYNC_COMMIT:"
    if [[ -n "$committed_changes" ]]; then
      echo "Committed diff (${SYNC_COMMIT}..HEAD):"
      printf '%s\n' "$committed_changes" | sed 's/^/  - /'
    fi
    if [[ -n "$worktree_changes" ]]; then
      echo "Working tree changes:"
      printf '%s\n' "$worktree_changes" | sed 's/^/  /'
    fi
    return 1
  fi
  echo "SYNC OK: write-safety covered Go files match sync commit $SYNC_COMMIT."
}

# run_check <label> <spec> <config> runs one check in a scratch copy of the
# spec directory so generated files never reach the repository.
run_check() {
  local label="$1" spec="$2" config="$3"
  [[ -f "$spec" ]] || die "spec file not found: $spec"
  [[ -f "$config" ]] || die "config file not found: $config"
  local work="$TMP_DIR/$label"
  mkdir -p "$work"
  cp -a "$(dirname "$spec")"/. "$work"/
  cp -f "$config" "$work/$(basename "$config")"

  echo "=== everystate: $label ($(basename "$spec") with $(basename "$config"), workers $WORKERS) ==="
  local log="$work/everystate.log" rc start end
  start="$(date +%s.%N)"
  set +e
  (cd "$work" && "$EVERYSTATE" -workers "$WORKERS" -config "$(basename "$config")" "$(basename "$spec")") >"$log" 2>&1
  rc=$?
  set -e
  end="$(date +%s.%N)"
  cat "$log"
  local distinct seconds
  distinct="$(sed -n 's/.* \([0-9][0-9]*\) distinct states found.*/\1/p' "$log" | tail -n 1)"
  seconds="$(awk -v s="$start" -v e="$end" 'BEGIN { printf "%.2f", e - s }')"
  if [[ "$rc" -eq 0 ]]; then
    echo "EVERYSTATE PASS: $label (${distinct:-?} distinct states, ${seconds}s)"
  else
    echo "EVERYSTATE FAIL: $label (exit status $rc, ${seconds}s)"
  fi
  echo ""
  return "$rc"
}

MODEL=""
SPEC=""
CONFIG=""
WORKERS="1"
CHECK_SYNC=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --model) [[ $# -ge 2 ]] || die "$1 requires a value"; MODEL="$2"; shift 2 ;;
    --spec) [[ $# -ge 2 ]] || die "$1 requires a value"; SPEC="$2"; shift 2 ;;
    --config) [[ $# -ge 2 ]] || die "$1 requires a value"; CONFIG="$2"; shift 2 ;;
    --workers) [[ $# -ge 2 ]] || die "$1 requires a value"; WORKERS="$2"; shift 2 ;;
    --check-sync) CHECK_SYNC=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done

if [[ "$CHECK_SYNC" -eq 1 ]]; then
  cmd_check_sync
  exit $?
fi

[[ "$WORKERS" =~ ^([1-9][0-9]*|auto)$ ]] || die "--workers must be a positive integer or auto (got '$WORKERS')"
[[ -z "$SPEC" || -z "$MODEL" ]] || die "use either --spec or --model, not both"
if [[ -n "$MODEL" && "$MODEL" != "all" ]]; then
  select_model "$MODEL"
fi

TMP_DIR="$(mktemp -d "/tmp/einfach-mail-everystate.XXXXXX")"
trap 'rm -rf "$TMP_DIR"' EXIT

ensure_everystate
echo "everystate: $EVERYSTATE ($("$EVERYSTATE" --version 2>/dev/null | head -n 1))"
echo ""

if [[ -n "$SPEC" ]]; then
  run_check "$(basename "$SPEC" .tla)" "$SPEC" "${CONFIG:-${SPEC%.tla}.cfg}"
  exit $?
fi

MODEL="${MODEL:-all}"
if [[ "$MODEL" == "all" ]]; then
  [[ -z "$CONFIG" ]] || die "--config needs a single --model or --spec"
  models=(cache mail calendar account)
else
  models=("$MODEL")
fi

status=0
for model in "${models[@]}"; do
  select_model "$model"
  rc=0
  run_check "$model" "$MODEL_SPEC" "${CONFIG:-$MODEL_CONFIG}" || rc=$?
  if [[ "$rc" -ne 0 && "$status" -eq 0 ]]; then
    status="$rc"
  fi
done
exit "$status"
