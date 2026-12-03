# CLAUDE.md

Before making any changes in this repository:

1. Read `AGENTS.md` and `docs/port-architecture.md` in full.
2. Consult the relevant skills in `.claude/skills/` / `.agents/skills/`:
   - `mygo-maintenance` for any `main.go` or `internal/ui/...` work (and read pinned MyGo docs under `go list -m -f '{{.Dir}}' github.com/egoist/mygo`).
   - `golang-code-style`, `golang-error-handling`, `golang-concurrency`, `golang-security`, `golang-testing`, `golang-project-layout`.
   - `clean-code-guard` before finalizing your changes.
3. Inspect the read-only Rust/GPUI reference implementation under `/home/frenico/Documents/development/hey-mail` to verify domain invariants, SQLite schema/migrations, Graph/EWS wire protocols, capability gates, and UX layout. Never modify `/home/frenico/Documents/development/hey-mail`.
4. Verify every change with:
   - `CGO_ENABLED=0 go build ./...`
   - `CGO_ENABLED=0 go vet ./...`
   - `CGO_ENABLED=0 go test ./...`
   - `go test -race ./...`
   - `go tool mygo vet .` (when touching `main.go` or `internal/ui/...`)
