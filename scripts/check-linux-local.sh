#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$REPO_ROOT"

echo "=== 1. Shell syntax checks ==="
bash -n scripts/check-linux-local.sh
bash -n .agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh
bash -n scripts/check-cache-lifecycle.sh
bash -n scripts/check-everystate.sh

echo "=== 2. Pure-Go build and vet ==="
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go vet ./...

echo "=== 3. MyGo UI vet ==="
for pkg in . ./internal/app ./internal/ui/theme ./internal/ui/icons ./internal/ui/components ./internal/ui/settings ./internal/ui/account ./internal/ui/workspace ./internal/ui/mail ./internal/ui/calendar ./internal/ui/contacts; do
  echo "mygo vet $pkg"
  go tool mygo vet "$pkg"
done

echo "=== 4. Import boundary checks ==="
import_graph="$(go list -json ./...)"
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


packages = []
decoder = json.JSONDecoder()
data = sys.stdin.read()
pos = 0
while pos < len(data):
    while pos < len(data) and data[pos].isspace():
        pos += 1
    if pos >= len(data):
        break
    obj, pos = decoder.raw_decode(data, pos)
    packages.append(obj)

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

echo "=== 5. Formal cache-lifecycle sync check ==="
scripts/check-cache-lifecycle.sh --check-sync

echo "=== 5b. Formal write-safety sync check and everystate models ==="
scripts/check-everystate.sh --check-sync
scripts/check-everystate.sh --model all

echo "=== 6. Pure-Go tests (-count=1) ==="
CGO_ENABLED=0 go test -count=1 ./...

echo "=== 7. Race detector tests (-race -count=1) ==="
go test -race -count=1 ./...

echo "=== Linux local gate PASSED ==="
