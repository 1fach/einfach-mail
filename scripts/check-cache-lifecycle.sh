#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd -P)"
REPO_ROOT="$(cd "$SCRIPT_DIR/.." && pwd -P)"

SYNC_COMMIT="11fba9e"
TLA2TOOLS_URL="https://github.com/tlaplus/tlaplus/releases/download/v1.7.4/tla2tools.jar"
TLA2TOOLS_SHA256="936a262061c914694dfd669a543be24573c45d5aa0ff20a8b96b23d01e050e88"

DEFAULT_SPEC="$REPO_ROOT/formal/CacheLifecycle.tla"
DEFAULT_CONFIG="$REPO_ROOT/formal/CacheLifecycle.cfg"
CACHE_DIR="${XDG_CACHE_HOME:-$HOME/.cache}/einfach-mail-formal"
DEFAULT_JAR="$CACHE_DIR/tla2tools-1.7.4.jar"

COVERED_PATHS=(
  "internal/persistence/store/lifecycle.go"
  "internal/persistence/store/store.go"
  "internal/persistence/store/flock.go"
  "internal/persistence/store/paths.go"
  "internal/persistence/store/rollback.go"
  "internal/persistence/store/migrations.go"
  "internal/persistence/store/compatibility.go"
  "internal/persistence/crypto/key.go"
)

die() {
  echo "error: $*" >&2
  exit 2
}

usage() {
  printf '%s\n' \
    "Usage: check-cache-lifecycle.sh [options]" \
    "" \
    "Options:" \
    "  --spec <path>      TLA+ module path (default: $DEFAULT_SPEC)" \
    "  --config <path>    TLC config path (default: $DEFAULT_CONFIG)" \
    "  --workers <n>      TLC worker count (default: 1)" \
    "  --check-sync       Check whether covered Go files changed since sync commit $SYNC_COMMIT" \
    "  -h, --help         Show this help"
}

resolve_java() {
  local java_bin="${JAVA:-}"
  if [[ -z "$java_bin" ]]; then
    if command -v java >/dev/null 2>&1; then
      java_bin="$(command -v java)"
    elif [[ -x "/usr/lib/jvm/java-25-temurin-jdk/bin/java" ]]; then
      java_bin="/usr/lib/jvm/java-25-temurin-jdk/bin/java"
    fi
  fi
  [[ -n "$java_bin" && -x "$java_bin" ]] || die "Java runtime not found; set JAVA=/path/to/java (Java 11+)"
  printf '%s' "$java_bin"
}

verify_sha256() {
  local file="$1"
  local actual
  actual="$(sha256sum "$file" | awk '{print $1}')"
  [[ "$actual" == "$TLA2TOOLS_SHA256" ]] || die "SHA-256 mismatch for $file: expected $TLA2TOOLS_SHA256, got $actual"
}

ensure_tla2tools() {
  local jar_path="${TLA2TOOLS:-$DEFAULT_JAR}"
  if [[ ! -f "$jar_path" ]]; then
    mkdir -p "$(dirname "$jar_path")"
    local tmp_jar="${jar_path}.tmp.$$"
    echo "Downloading tla2tools v1.7.4 to $jar_path ..." >&2
    if ! curl -fsSL "$TLA2TOOLS_URL" -o "$tmp_jar"; then
      rm -f "$tmp_jar"
      die "failed to download tla2tools v1.7.4 from $TLA2TOOLS_URL"
    fi
    verify_sha256 "$tmp_jar"
    mv -f "$tmp_jar" "$jar_path"
  else
    verify_sha256 "$jar_path"
  fi
  printf '%s' "$jar_path"
}

cmd_check_sync() {
  if ! git -C "$REPO_ROOT" rev-parse --verify "${SYNC_COMMIT}^{commit}" >/dev/null 2>&1; then
    die "sync commit $SYNC_COMMIT not found in $REPO_ROOT"
  fi

  local committed_changes worktree_changes
  committed_changes="$(git -C "$REPO_ROOT" diff --name-only "${SYNC_COMMIT}..HEAD" -- "${COVERED_PATHS[@]}")"
  worktree_changes="$(git -C "$REPO_ROOT" status --porcelain -- "${COVERED_PATHS[@]}")"

  if [[ -n "$committed_changes" || -n "$worktree_changes" ]]; then
    echo "SYNC STALE: covered Go files changed since commit $SYNC_COMMIT:"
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

  echo "SYNC OK: covered Go files match sync commit $SYNC_COMMIT."
  return 0
}

SPEC="$DEFAULT_SPEC"
CONFIG="$DEFAULT_CONFIG"
WORKERS="1"
CHECK_SYNC=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    --spec) SPEC="${2:-}"; shift 2 ;;
    --config) CONFIG="${2:-}"; shift 2 ;;
    --workers) WORKERS="${2:-}"; shift 2 ;;
    --check-sync) CHECK_SYNC=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "unknown option: $1" ;;
  esac
done

if [[ "$CHECK_SYNC" -eq 1 ]]; then
  cmd_check_sync
  exit $?
fi

[[ -f "$SPEC" ]] || die "spec file not found: $SPEC"
[[ -f "$CONFIG" ]] || die "config file not found: $CONFIG"
[[ "$WORKERS" =~ ^[1-9][0-9]*$ ]] || die "--workers must be a positive integer (got '$WORKERS')"

JAVA_BIN="$(resolve_java)"
JAR_PATH="$(ensure_tla2tools)"

TMP_DIR="$(mktemp -d "/tmp/einfach-mail-tlc.XXXXXX")"
TMP_META="$TMP_DIR/meta"
TMP_WORK="$TMP_DIR/work"
mkdir -p "$TMP_META" "$TMP_WORK"
trap 'rm -rf "$TMP_DIR"' EXIT

# Copy spec directory modules and target files into scratch so TLC trace files never pollute git.
SPEC_DIR="$(cd "$(dirname "$SPEC")" && pwd -P)"
cp -a "$SPEC_DIR"/. "$TMP_WORK"/ 2>/dev/null || true
cp -f "$SPEC" "$TMP_WORK/$(basename "$SPEC")"
cp -f "$CONFIG" "$TMP_WORK/$(basename "$CONFIG")"

echo "Java: $("$JAVA_BIN" -version 2>&1 | head -n 1)"
echo "TLC jar: $JAR_PATH (sha256 verified)"
echo "Spec: $SPEC"
echo "Config: $CONFIG"
echo "Workers: $WORKERS"
echo ""

set +e
(cd "$TMP_WORK" && "$JAVA_BIN" -XX:+UseParallelGC -cp "$JAR_PATH" tlc2.TLC \
  -workers "$WORKERS" \
  -metadir "$TMP_META" \
  -config "$(basename "$CONFIG")" \
  "$(basename "$SPEC")")
TLC_RC=$?
set -e

echo ""
echo "TLC exited with status $TLC_RC"
exit "$TLC_RC"
