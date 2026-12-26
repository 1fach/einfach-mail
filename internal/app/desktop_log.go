package app

import (
	"io"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
)

// MyGo's updater logs through the standard logger and includes the paths,
// URLs and OS errors it hit. Those can name the user's home, the update feed or
// a proxy, so every line is redacted on its way out. The diagnostic wording and
// OS error reasons such as "permission denied" survive.

const (
	redactedPath   = "<path>"
	redactedURL    = "<url>"
	redactedAddr   = "<addr>"
	redactedSecret = "<redacted>"
)

// A token ends before whitespace, quotes and angle brackets. Trailing
// punctuation stays out of the match so "path: reason" keeps its colon.
const (
	tokenChars = `[^\s"'<>]`
	tokenEnd   = `[^\s"'<>:,.;)\]]`
)

var (
	urlPattern     = regexp.MustCompile(`(?i)\b(?:https?|socks5h?)://` + tokenChars + `*` + tokenEnd)
	emailPattern   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	secretPattern  = regexp.MustCompile(`(?i)\b(?:bearer|basic)\s+[A-Za-z0-9._~+/=-]{8,}`)
	pathPattern    = regexp.MustCompile(`(^|[\s"'(\[=:])/` + tokenChars + `*` + tokenEnd)
	netAddrPattern = regexp.MustCompile(`\b((?:dial|read|write) (?:tcp|udp)[46]? )\S+:( |$)`)
	lookupPattern  = regexp.MustCompile(`\b(lookup )\S+(?: on \S+)?:( |$)`)
)

// diagnosticRedactor removes secrets and local identifiers from log text.
type diagnosticRedactor struct {
	knownPaths *regexp.Regexp
}

// newDiagnosticRedactor treats the given directories as private prefixes,
// even when they contain spaces that the generic path rule cannot follow.
func newDiagnosticRedactor(dirs ...string) *diagnosticRedactor {
	var prefixes []string
	for _, dir := range dirs {
		if dir = strings.TrimRight(dir, "/"); strings.HasPrefix(dir, "/") {
			prefixes = append(prefixes, dir)
		}
	}
	// A longer prefix must win over its parent.
	slices.SortFunc(prefixes, func(a, b string) int { return len(b) - len(a) })
	prefixes = slices.Compact(prefixes)
	if len(prefixes) == 0 {
		return &diagnosticRedactor{}
	}
	quoted := make([]string, len(prefixes))
	for i, prefix := range prefixes {
		quoted[i] = regexp.QuoteMeta(prefix)
	}
	pattern := `(?:` + strings.Join(quoted, "|") + `)(?:` + tokenChars + `*` + tokenEnd + `)?`
	return &diagnosticRedactor{knownPaths: regexp.MustCompile(pattern)}
}

func (r *diagnosticRedactor) redact(text string) string {
	text = urlPattern.ReplaceAllString(text, redactedURL)
	text = secretPattern.ReplaceAllString(text, redactedSecret)
	if r.knownPaths != nil {
		text = r.knownPaths.ReplaceAllString(text, redactedPath)
	}
	text = netAddrPattern.ReplaceAllString(text, "${1}"+redactedAddr+":${2}")
	text = lookupPattern.ReplaceAllString(text, "${1}"+redactedAddr+":${2}")
	text = pathPattern.ReplaceAllString(text, "${1}"+redactedPath)
	return emailPattern.ReplaceAllString(text, redactedSecret)
}

// redactingWriter writes redacted copies of what it is given. It always
// reports the original length so the logger sees no short write.
type redactingWriter struct {
	dst      io.Writer
	redactor *diagnosticRedactor
}

func (w *redactingWriter) Write(p []byte) (int, error) {
	if _, err := io.WriteString(w.dst, w.redactor.redact(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}

// installDiagnosticLog redacts everything the standard logger writes from now
// on, including MyGo's own diagnostics and main's log.Fatal. It stays installed
// for the life of the process.
func installDiagnosticLog(lookupEnv func(string) (string, bool)) {
	dirs := make([]string, 0, 6)
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"} {
		if dir, ok := lookupEnv(name); ok {
			dirs = append(dirs, dir)
		}
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, home)
	}
	log.SetOutput(&redactingWriter{dst: log.Writer(), redactor: newDiagnosticRedactor(dirs...)})
}
