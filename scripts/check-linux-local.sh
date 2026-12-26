#!/usr/bin/env bash
# Runs the Linux local gate. The cheap checks always run in full. The slow
# ones (race tests and the everystate models) run only where the change
# matters, unless --all asks for everything.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$REPO_ROOT"

usage() {
  printf '%s\n' \
    "Usage: check-linux-local.sh [options]" \
    "" \
    "Compares the working tree with the merge base of HEAD and origin/main." \
    "Race tests run for the affected packages only. The everystate models run" \
    "only when formal/ or scripts/check-everystate.sh changed." \
    "" \
    "Options:" \
    "  --all       run every stage in full" \
    "  --plan      print the scope and exit" \
    "  -h, --help  show this help"
}

RUN_ALL=0
PLAN_ONLY=0
for arg in "$@"; do
  case "$arg" in
    --all) RUN_ALL=1 ;;
    --plan) PLAN_ONLY=1 ;;
    -h | --help) usage; exit 0 ;;
    *) echo "error: unknown option: $arg" >&2; usage >&2; exit 2 ;;
  esac
done

GATE_START=$SECONDS
STAGE_NAME=""
STAGE_START=0

stage_end() {
  if [[ -n "$STAGE_NAME" ]]; then
    echo "--- $STAGE_NAME: $((SECONDS - STAGE_START)) s"
    STAGE_NAME=""
  fi
}

stage() {
  stage_end
  STAGE_NAME="$1"
  STAGE_START=$SECONDS
  echo "=== $1 ==="
}

stage_skip() {
  stage_end
  echo "=== $1: skipped. $2 ==="
}

stage "0. Scope"
# One JSON array of every package, shared by the scope and the import boundary check.
import_graph="$(go list -json ./... | python3 -c '
import json
import sys

decoder = json.JSONDecoder()
data = sys.stdin.read()
packages = []
pos = 0
while True:
    while pos < len(data) and data[pos].isspace():
        pos += 1
    if pos >= len(data):
        break
    obj, pos = decoder.raw_decode(data, pos)
    packages.append(obj)
json.dump(packages, sys.stdout)
')"

# The scope: it prints "key<TAB>value" lines. Any doubt means a full run.
scope="$(python3 -c '
import json
import os
import subprocess
import sys

MODULE = "einfach-mail"
FULL_RUN_FILES = ("go.mod", "go.sum", "scripts/check-linux-local.sh")
MODEL_FILES = ("scripts/check-everystate.sh",)
MODEL_DIRS = ("formal/",)
HARMLESS_DIRS = ("docs/", ".agents/", ".claude/", ".github/")
HARMLESS_FILES = ("LICENSE", "mygo.json", "release-please-config.json", ".release-please-manifest.json")
# Tests that read files outside their own package: path prefix -> package.
READ_BY = {"design/": MODULE + "/internal/ui/icons"}

packages = {info["ImportPath"]: info for info in json.load(sys.stdin)}
root = os.path.realpath(os.getcwd())
package_dirs = {os.path.relpath(os.path.realpath(info["Dir"]), root): path for path, info in packages.items()}


def git(*args):
    return subprocess.run(["git", *args], capture_output=True, check=True).stdout


def say(key, value=""):
    print(key + "\t" + value)


def full(reason):
    say("mode", "full")
    say("reason", reason)
    sys.exit(0)


def owner(path):
    """The package that a changed path belongs to, or None."""
    for prefix, package in READ_BY.items():
        if path.startswith(prefix):
            return package
    directory = os.path.dirname(path)
    if directory == "":
        return MODULE if path.endswith(".go") else None
    while directory:
        if directory in package_dirs:
            return package_dirs[directory]
        directory = os.path.dirname(directory)
    return None


def closure(info):
    """Every module package whose code goes into this package test binary."""
    reach = {info["ImportPath"]} | set(info.get("Deps") or [])
    for imp in (info.get("TestImports") or []) + (info.get("XTestImports") or []):
        if imp in packages:
            reach |= {imp} | set(packages[imp].get("Deps") or [])
    return reach & set(packages)


if sys.argv[1] == "1":
    full("--all")
try:
    base = git("merge-base", "HEAD", "origin/main").decode().strip()
    listed = git("diff", "--name-only", "-z", "--no-renames", base) + git("ls-files", "-z", "--others", "--exclude-standard")
except (subprocess.CalledProcessError, OSError):
    full("origin/main or its merge base was not found")
changed = sorted({os.fsdecode(name) for name in listed.split(b"\0") if name})

touched = set()
only = set()
models = False
for path in changed:
    if path in FULL_RUN_FILES:
        full(path + " changed")
    if path in MODEL_FILES or path.startswith(MODEL_DIRS):
        models = True
    elif path.endswith(".md") or path.startswith(HARMLESS_DIRS) or path in HARMLESS_FILES:
        continue
    elif owner(path) is None:
        full("cannot map " + path + " to a package")
    elif path.endswith("_test.go") or path.startswith(tuple(READ_BY)):
        # No other package imports a test file or reads the design files.
        only.add(owner(path))
    else:
        touched.add(owner(path))

affected = sorted(only | {path for path, info in packages.items() if closure(info) & touched})
say("mode", "affected")
say("base", base[:10])
say("changed", str(len(changed)))
say("models", "run" if models else "skip")
say("total", str(len(packages)))
say("race", " ".join("." if path == MODULE else "./" + path[len(MODULE) + 1:] for path in affected))
' "$RUN_ALL" <<<"$import_graph")"

scope_mode=full
scope_reason=""
scope_models=run
scope_total=0
scope_race=./...
scope_note=""
while IFS=$'\t' read -r key value; do
  case "$key" in
    mode) scope_mode="$value" ;;
    reason) scope_reason="$value" ;;
    base) scope_note="merge base $value" ;;
    changed) scope_note="$scope_note, $value files changed" ;;
    models) scope_models="$value" ;;
    total) scope_total="$value" ;;
    race) scope_race="$value" ;;
  esac
done <<<"$scope"

if [[ "$scope_mode" == full ]]; then
  echo "scope: full run ($scope_reason)"
else
  read -r -a race_packages <<<"$scope_race"
  echo "scope: affected-only run ($scope_note)"
  echo "race packages (${#race_packages[@]} of $scope_total): ${scope_race:-none}"
  echo "everystate models: $scope_models"
fi
if [[ "$PLAN_ONLY" -eq 1 ]]; then
  exit 0
fi

stage "1. Shell syntax checks"
bash -n scripts/check-linux-local.sh
bash -n .agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh
bash -n scripts/check-cache-lifecycle.sh
bash -n scripts/check-everystate.sh

stage "2. Pure-Go build and vet"
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go vet ./...

stage "3. MyGo UI vet"
for pkg in . ./internal/app ./internal/ui/theme ./internal/ui/icons ./internal/ui/components ./internal/ui/settings ./internal/ui/account ./internal/ui/workspace ./internal/ui/mail ./internal/ui/calendar ./internal/ui/contacts ./internal/ui/updates; do
  echo "mygo vet $pkg"
  go tool mygo vet "$pkg"
done

stage "4. Import boundary checks"
python3 -c '
import json
import sys

MODULE = "einfach-mail"
APP = MODULE + "/internal/app"
ICONS = MODULE + "/internal/ui/icons"
LOWER_LAYERS = tuple(MODULE + "/internal/" + layer for layer in ("domain", "application", "persistence", "providers", "ui"))
SHARED_UI = tuple(MODULE + "/internal/ui/" + name for name in ("theme", "icons", "components"))
HIGHER_LAYERS = tuple(MODULE + "/internal/" + layer for layer in ("domain", "application"))


def in_layer(path, root):
    return path == root or path.startswith(root + "/")


def in_any(path, roots):
    return any(in_layer(path, root) for root in roots)


def forbidden_in(imports, roots):
    return [imp for imp in imports if in_any(imp, roots)]


packages = json.load(sys.stdin)

errors = []
for info in packages:
    pkg = info["ImportPath"]
    imports = info.get("Imports") or []
    every_import = imports + (info.get("TestImports") or []) + (info.get("XTestImports") or [])

    if pkg == MODULE:
        for imp in every_import:
            if in_layer(imp, MODULE) and imp != APP:
                errors.append(f"{pkg} imports {imp}; root may import only {APP}")
        continue
    if pkg == APP:
        continue

    if in_any(pkg, LOWER_LAYERS):
        for imp in every_import:
            if imp == MODULE or in_layer(imp, APP):
                errors.append(f"{pkg} imports composition root {imp}")

    if in_layer(pkg, MODULE + "/internal/domain"):
        for imp in imports:
            if "." in imp or (in_layer(imp, MODULE) and not in_layer(imp, MODULE + "/internal/domain")):
                errors.append(f"{pkg} imports disallowed package {imp}")
    elif in_layer(pkg, MODULE + "/internal/application"):
        for imp in forbidden_in(imports, [MODULE + "/internal/" + n for n in ("persistence", "providers", "ui")]):
            errors.append(f"{pkg} imports forbidden layer {imp}")
    elif in_layer(pkg, MODULE + "/internal/persistence"):
        for imp in forbidden_in(imports, [MODULE + "/internal/" + n for n in ("providers", "ui")]):
            errors.append(f"{pkg} imports forbidden layer {imp}")
    elif in_layer(pkg, MODULE + "/internal/providers"):
        for imp in forbidden_in(imports, [MODULE + "/internal/ui"]):
            errors.append(f"{pkg} imports forbidden layer {imp}")
    elif in_layer(pkg, MODULE + "/internal/ui"):
        for imp in forbidden_in(imports, [MODULE + "/internal/" + n for n in ("persistence", "providers")]):
            errors.append(f"{pkg} imports forbidden layer {imp}")
        if pkg in (MODULE + "/internal/ui/mail", MODULE + "/internal/ui/calendar", MODULE + "/internal/ui/contacts"):
            for imp in forbidden_in(imports, [MODULE + "/internal/ui/workspace"]):
                errors.append(f"{pkg} imports forbidden package {imp}")
        if pkg == MODULE + "/internal/ui/contacts":
            for imp in forbidden_in(imports, [MODULE + "/internal/ui/" + n for n in ("mail", "calendar")]):
                errors.append(f"{pkg} imports forbidden package {imp}")
        if in_any(pkg, SHARED_UI):
            for imp in forbidden_in(every_import, HIGHER_LAYERS):
                errors.append(f"{pkg} imports {imp}; shared UI helpers must not import domain or application")
        if pkg == ICONS:
            for imp in imports:
                if in_layer(imp, MODULE) or ("." in imp and imp != "github.com/egoist/mygo/ui"):
                    errors.append(f"{pkg} imports {imp}; icons production code may import only the standard library and mygo/ui")

if errors:
    for err in errors:
        sys.stderr.write("error: " + err + "\n")
    sys.exit(1)
print("Import boundaries OK")
' <<<"$import_graph"

stage "5. Formal cache-lifecycle sync check"
scripts/check-cache-lifecycle.sh --check-sync

stage "5b. Formal write-safety sync check"
scripts/check-everystate.sh --check-sync

if [[ "$scope_models" == run ]]; then
  stage "5c. everystate models"
  scripts/check-everystate.sh --model all
else
  stage_skip "5c. everystate models" "formal/ and scripts/check-everystate.sh are unchanged and the models do not read the Go code"
fi

stage "6. Pure-Go tests (-count=1)"
CGO_ENABLED=0 go test -count=1 ./...

if [[ "$scope_mode" == full ]]; then
  stage "7. Race detector tests (-race -count=1)"
  go test -race -count=1 ./...
elif [[ ${#race_packages[@]} -gt 0 ]]; then
  stage "7. Race detector tests (-race -count=1), ${#race_packages[@]} of $scope_total packages"
  go test -race -count=1 "${race_packages[@]}"
else
  stage_skip "7. Race detector tests" "no changed file touches a Go package"
fi

stage_end
if [[ "$scope_mode" == full ]]; then
  echo "=== Linux local gate PASSED (full run, $((SECONDS - GATE_START)) s) ==="
else
  echo "=== Linux local gate PASSED (affected-only run, $((SECONDS - GATE_START)) s) ==="
fi
