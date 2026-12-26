package app

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestDiagnosticRedactorMyGoUpdaterLines(t *testing.T) {
	redactor := newDiagnosticRedactor(
		"/home/alice", "/home/alice/.config", "/home/alice/Local Data", "/run/user/1000", "/",
	)
	tests := []struct {
		name string
		line string
		want string
	}{
		{
			name: "rollback notice stays readable",
			line: "mygo: version 0.2.1 did not start well after its update: putting the previous version back",
			want: "mygo: version 0.2.1 did not start well after its update: putting the previous version back",
		},
		{
			name: "path error keeps the OS reason",
			line: "mygo: not keeping the previous version: mkdir /home/alice/.local/share/einfach-mail/.mygo-previous: permission denied",
			want: "mygo: not keeping the previous version: mkdir <path>: permission denied",
		},
		{
			name: "link error hides both paths",
			line: "mygo: cannot put the previous version back: rename /home/bob/app/.mygo-previous/einfach-mail /home/bob/app/einfach-mail: permission denied",
			want: "mygo: cannot put the previous version back: rename <path> <path>: permission denied",
		},
		{
			name: "leaving dst",
			line: "mygo: leaving /opt/einfach-mail/lib/old.so, which the update no longer has: remove /opt/einfach-mail/lib/old.so: permission denied",
			want: "mygo: leaving <path>, which the update no longer has: remove <path>: permission denied",
		},
		{
			name: "delta fallback with credentials in the URL",
			line: `mygo: downloading the whole update, as its delta update failed: Get "https://carol:hunter2@updates.example.test/app/delta-0.1.0.bin?token=abc": dial tcp 192.0.2.7:443: connect: connection refused`,
			want: `mygo: downloading the whole update, as its delta update failed: Get "<url>": dial tcp <addr>: connect: connection refused`,
		},
		{
			name: "proxy URL and address",
			line: `mygo: cannot check: Get "http://proxy.example.test:3128/": proxyconnect tcp: dial tcp 10.1.2.3:3128: i/o timeout`,
			want: `mygo: cannot check: Get "<url>": proxyconnect tcp: dial tcp <addr>: i/o timeout`,
		},
		{
			name: "lookup failure",
			line: "mygo: download failed: dial tcp: lookup updates.example.test on 127.0.0.53:53: no such host",
			want: "mygo: download failed: dial tcp: lookup <addr>: no such host",
		},
		{
			name: "runtime and mac style home paths",
			line: "mygo: cannot mark the first start of the update: open /run/user/1000/einfach-mail.lock: no such file or directory (also /Users/dave/Library/x)",
			want: "mygo: cannot mark the first start of the update: open <path>: no such file or directory (also <path>)",
		},
		{
			name: "known directory containing a space",
			line: "mygo: forgetting the previous version: read /home/alice/Local Data/app/.mygo-previous/mark: invalid mark",
			want: "mygo: forgetting the previous version: read <path>: invalid mark",
		},
		{
			name: "email and auth tokens",
			line: "mygo: cannot check: Authorization: Bearer eyJhbGciOi.abc-def_123 for erin@example.test and Basic dXNlcjpwYXNzd29yZA==",
			want: "mygo: cannot check: Authorization: <redacted> for <redacted> and <redacted>",
		},
		{
			name: "text that only looks like a path stays",
			line: "mygo: registering the version in Settings > Apps: and/or 1/2 failed",
			want: "mygo: registering the version in Settings > Apps: and/or 1/2 failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := redactor.redact(tt.line); got != tt.want {
				t.Fatalf("redact(%q)\n got: %q\nwant: %q", tt.line, got, tt.want)
			}
		})
	}
}

func TestDiagnosticRedactorKnownDirectoryPrefix(t *testing.T) {
	redactor := newDiagnosticRedactor("/data/x", "/data/x/profile")
	for line, want := range map[string]string{
		"open /data/x/profile/a: denied": "open <path>: denied",
		"open /data/x2/a: denied":        "open <path>: denied",
		"HOME=/data/x":                   "HOME=<path>",
	} {
		if got := redactor.redact(line); got != want {
			t.Errorf("redact(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestInstallDiagnosticLogRedactsEveryLoggerLine(t *testing.T) {
	var out bytes.Buffer
	previousWriter, previousFlags := log.Writer(), log.Flags()
	t.Cleanup(func() {
		log.SetOutput(previousWriter)
		log.SetFlags(previousFlags)
	})
	log.SetOutput(&out)
	log.SetFlags(0)

	env := map[string]string{
		"HOME":            "/synthetic/home dir",
		"XDG_CONFIG_HOME": "/synthetic/xdg-config",
		"XDG_RUNTIME_DIR": "/synthetic/runtime",
	}
	installDiagnosticLog(func(name string) (string, bool) { value, ok := env[name]; return value, ok })

	log.Printf("mygo: leaving %s, which the update no longer has: %v", "/synthetic/home dir/app/old", errors.New("permission denied"))
	log.Printf("config %s/einfach-mail and %s/bus", env["XDG_CONFIG_HOME"], env["XDG_RUNTIME_DIR"])
	log.Print("mygo: not keeping the previous version for frank@example.test via https://updates.example.test/feed")

	want := "mygo: leaving <path>, which the update no longer has: permission denied\n" +
		"config <path> and <path>\n" +
		"mygo: not keeping the previous version for <redacted> via <url>\n"
	if got := out.String(); got != want {
		t.Fatalf("logger output\n got: %q\nwant: %q", got, want)
	}
	if strings.Contains(out.String(), "synthetic") {
		t.Fatalf("logger output kept a canary: %q", out.String())
	}
}

type failingWriter struct{ err error }

func (w failingWriter) Write([]byte) (int, error) { return 0, w.err }

func TestRedactingWriterReportsOriginalLength(t *testing.T) {
	var out bytes.Buffer
	redactor := newDiagnosticRedactor()
	w := &redactingWriter{dst: &out, redactor: redactor}
	in := []byte("open /home/alice/x: denied\n")
	n, err := w.Write(in)
	if err != nil || n != len(in) {
		t.Fatalf("Write = %d, %v, want %d, nil", n, err, len(in))
	}
	if got, want := out.String(), "open <path>: denied\n"; got != want {
		t.Fatalf("output = %q, want %q", got, want)
	}

	boom := errors.New("sink closed")
	if _, err := (&redactingWriter{dst: failingWriter{boom}, redactor: redactor}).Write(in); !errors.Is(err, boom) {
		t.Fatalf("Write error = %v, want the sink error", err)
	}
}
