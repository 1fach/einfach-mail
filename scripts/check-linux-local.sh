#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
cd "$REPO_ROOT"

echo "=== 1. Shell syntax checks ==="
bash -n scripts/check-linux-local.sh
bash -n .agents/skills/verify-einfach-mail/scripts/control-einfach-mail.sh
bash -n .agents/skills/formal-verify-cache-lifecycle/scripts/check-cache-lifecycle.sh

echo "=== 2. Pure-Go build and vet ==="
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go vet ./...

echo "=== 3. MyGo UI vet ==="
for pkg in . ./internal/ui/theme ./internal/ui/components ./internal/ui/settings ./internal/ui/account ./internal/ui/workspace ./internal/ui/mail ./internal/ui/calendar; do
  echo "mygo vet $pkg"
  go tool mygo vet "$pkg"
done

echo "=== 4. Import boundary checks ==="
go list -f '{{.ImportPath}} {{.Imports}}' ./... | python3 -c '
import sys

errors = []
for raw_line in sys.stdin:
    line = raw_line.strip()
    if not line:
        continue
    pkg, rest = line.split(" ", 1)
    imports = rest.strip("[]").split()
    if pkg.startswith("einfach-mail/internal/domain"):
        for imp in imports:
            if "." in imp or (imp.startswith("einfach-mail/") and not imp.startswith("einfach-mail/internal/domain")):
                errors.append(f"{pkg} imports disallowed package {imp}")
    elif pkg.startswith("einfach-mail/internal/application"):
        for imp in imports:
            if imp.startswith(("einfach-mail/internal/persistence", "einfach-mail/internal/providers", "einfach-mail/internal/ui")):
                errors.append(f"{pkg} imports forbidden layer {imp}")
    elif pkg.startswith("einfach-mail/internal/persistence"):
        for imp in imports:
            if imp.startswith(("einfach-mail/internal/providers", "einfach-mail/internal/ui")):
                errors.append(f"{pkg} imports forbidden layer {imp}")
    elif pkg.startswith("einfach-mail/internal/providers"):
        for imp in imports:
            if imp.startswith("einfach-mail/internal/ui"):
                errors.append(f"{pkg} imports forbidden layer {imp}")
    elif pkg.startswith("einfach-mail/internal/ui"):
        for imp in imports:
            if imp.startswith(("einfach-mail/internal/persistence", "einfach-mail/internal/providers")):
                errors.append(f"{pkg} imports forbidden layer {imp}")
        if pkg in ("einfach-mail/internal/ui/mail", "einfach-mail/internal/ui/calendar"):
            for imp in imports:
                if imp == "einfach-mail/internal/ui/workspace" or imp.startswith("einfach-mail/internal/ui/workspace/"):
                    errors.append(f"{pkg} imports forbidden package {imp}")

if errors:
    for err in errors:
        sys.stderr.write("error: " + err + "\n")
    sys.exit(1)
print("Import boundaries OK")
'

echo "=== 5. Formal cache-lifecycle sync check ==="
.agents/skills/formal-verify-cache-lifecycle/scripts/check-cache-lifecycle.sh --check-sync

echo "=== 6. Pure-Go tests (-count=1) ==="
CGO_ENABLED=0 go test -count=1 ./...

echo "=== 7. Race detector tests (-race -count=1) ==="
go test -race -count=1 ./...

echo "=== Linux local gate PASSED ==="
