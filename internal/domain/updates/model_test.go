package updates

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	domainshared "einfach-mail/internal/domain/shared"
)

func versionForTest(t *testing.T, raw string) Version {
	t.Helper()
	v, err := ParseVersion(raw)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestParseVersion(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		"", "v", "V1.2", " 1", "1\n", "1\x00", "1\xff", "1/2", "1\\2", "1.２",
		".1", "1.", "1..2", "1.a", "1-", "1+", "1-rc..2", "1+a+b", "1+a_", strings.Repeat("9", 129),
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := ParseVersion(raw); err == nil {
				t.Fatalf("accepted %q", raw)
			}
		})
	}
	for _, raw := range []string{"1", "v0.1.0", "00.1.2.3-rc.001+abc-1", strings.Repeat("9", 128)} {
		v := versionForTest(t, raw)
		if v.String() != strings.TrimPrefix(raw, "v") {
			t.Fatalf("version = %q for %q", v, raw)
		}
	}
}

func TestCompareVersion(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{"v1.0", "1.0+build", 0},
		{"1+tag-name", "1", 0},
		{"1", "1.0", -1},
		{"1.000.10", "1.0.2", 1},
		{"1.184467440737095516160", "1.18446744073709551616", 1},
		{"1.999999999999999999999", "1.999999999999999999998", 1},
		{"1.0-rc.1", "1.0", -1},
		{"1.0-rc.1", "1.0-rc.01", 0},
		{"1.0-rc.1", "1.0-rc.2", -1},
		{"1.0-rc", "1.0-rc.0", -1},
		{"1-99999999999999999999", "1-B", -1},
		{"1-a", "1-Z", 1},
	} {
		t.Run(tt.a+" vs "+tt.b, func(t *testing.T) {
			a, b := versionForTest(t, tt.a), versionForTest(t, tt.b)
			if a.Compare(b) != tt.want || b.Compare(a) != -tt.want ||
				a.Equal(b) != (tt.want == 0) || a.NewerThan(b) != (tt.want > 0) {
				t.Fatalf("Compare(%q, %q) = %d, want %d", a, b, a.Compare(b), tt.want)
			}
		})
	}
	if !versionForTest(t, "1-rc.1+build").IsPrerelease() || versionForTest(t, "1+tag-name").IsPrerelease() {
		t.Fatal("incorrect prerelease detection")
	}
}

func TestInstallEligibility(t *testing.T) {
	t.Parallel()
	for _, eligibility := range []InstallEligibility{
		EligibilityUnknown, EligibilitySelfUpdating, EligibilityDevelopmentBuild,
		EligibilityPackageManaged, EligibilityUnconfigured, InstallEligibility(99),
	} {
		if eligibility.CanSelfUpdate() != (eligibility == EligibilitySelfUpdating) {
			t.Errorf("incorrect self-update eligibility for %v", eligibility)
		}
	}
}

func TestSanitizeReleaseNotes(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, raw, want string }{
		{"line endings and controls", "One\r\nTwo\rThree\tx\x00\x7f\u0085\xff", "One\nTwo\nThree x"},
		{"bidi formatting", "a\u061c\u200e\u200f\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069b", "ab"},
		{"UTF-8", "œ ☀ �", "œ ☀ �"},
		{"inline images", "a![a [nested] label](img_(one).png)b", "ab"},
		{"multiline image", "a![alt](img.png\n \"title with )\")b", "ab"},
		{"reference images", "a![alt][ref]b\n![shortcut]\n  [ref]: img.png", "ab"},
		{"reference definition continuation", "[ref]:\n  img.png\n  \"title\"\nbody", "body"},
		{"reference definition before list", "[ref]:\n- Important fix", "[ref]:\n- Important fix"},
		{"reference definition before heading", "[ref]:\n## Important fix", "[ref]:\n## Important fix"},
		{"reference definition with trailing prose", "[ref]: img.png extra words", "[ref]: img.png extra words"},
		{"reference definition fragment", "[ref]: #fix\nbody", "body"},
		{"reference definition invalid destination", "[ref]: img(unfinished.png\nbody", "[ref]: img(unfinished.png\nbody"},
		{"reference definition angle destination", "[ref]: <image.png> 'Title'\nbody", "body"},
		{"reference definition HTML-shaped destination", "[ref]:\n  <img>\nbody", "body"},
		{"reference definition title and prose", "[ref]: img.png\n  \"Title\" and more\nbody", "  \"Title\" and more\nbody"},
		{"image inside heading", "# A ![alt\nImportant fix ]", "# A ![alt\nImportant fix ]"},
		{"image before ordered list", "A ![alt\n11) Important fix ]", "A ![alt\n11) Important fix ]"},
		{"image before thematic break", "A ![alt\n- - -\nImportant fix ]", "A ![alt\n- - -\nImportant fix ]"},
		{"image before fence", "A ![alt\n```text\nImportant fix ]\n```", "A ![alt\n```text\nImportant fix ]\n```"},
		{"image before HTML block", "A ![broken\n<div>Important fix ]</div>", "A ![broken\n\nImportant fix ]"},
		{"backtick fence", "```text\n<img src=x>\n![alt](url)\n[ref]: url\n```\nfix<img src=y>", "```text\n<img src=x>\n![alt](url)\n[ref]: url\n```\nfix"},
		{"tilde fence", "   ~~~~text`\n~~~\n<img src=x>\n````\n![alt](url)\n~~~~ trailing info\n[ref]: url\n  ~~~~~  \n![outside](url)fix", "   ~~~~text`\n~~~\n<img src=x>\n````\n![alt](url)\n~~~~ trailing info\n[ref]: url\n  ~~~~~  \nfix"},
		{"invalid backtick fence", "```text`\nfix<img src=x>", "```text`\nfix"},
		{"four-space fence indent", "    ~~~\nfix<img src=x>", "    ~~~\nfix"},
		{"HTML tags", "a<p title='a > b'>text</p><img src=x><!-- comment -->b", "atextb"},
		{"unclosed image label", "A ![broken\n- Important fix ]", "A ![broken\n- Important fix ]"},
		{"unclosed image destination", "A ![label](broken\n- Important fix )", "A ![label](broken\n- Important fix )"},
		{"escaped image", `\![alt](url)`, `\![alt](url)`},
		{"inline code", "Examples: `![alt](url) <img>` and `` `x` ``", "Examples: `![alt](url) <img>` and `` `x` ``"},
		{"multiline inline code with HTML", "Example: `first\n<img src=x>\nlast`", "Example: `first\n<img src=x>\nlast`"},
		{"generics", "Option<T>", "Option<T>"},
		{"autolinks", "<https://example.invalid> <http://example.invalid>", "<https://example.invalid> <http://example.invalid>"},
		{"nested HTML", "<im<b>g src=x>fix", "fix"},
		{"declarations", `<!DOCTYPE html><?xml version="1.0"?><![CDATA[<img>]]><!-- hidden -->fix`, "fix"},
		{"outer blank lines", "\n <img> \n  fix  \n\n  more \n<br>  \n", "  fix  \n\n  more"},
		{"empty", " \t<img>\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			notes := SanitizeReleaseNotes(tt.raw)
			if notes.Text() != tt.want || notes.Empty() != (strings.TrimSpace(tt.want) == "") || notes.Truncated() {
				t.Fatalf("notes = %q, want %q", notes.Text(), tt.want)
			}
		})
	}
	exact := strings.Repeat("a", MaxReleaseNotesBytes)
	if notes := SanitizeReleaseNotes(exact); notes.Truncated() || notes.Text() != exact {
		t.Fatal("notes at the limit should fit")
	}
	prefix := exact[:MaxReleaseNotesBytes-1]
	if notes := SanitizeReleaseNotes(prefix + "🌿z"); !notes.Truncated() || !utf8.ValidString(notes.Text()) || notes.Text() != prefix {
		t.Fatal("notes should truncate before the partial rune")
	}
}

func TestSanitizeReleaseNotesRawLimit(t *testing.T) {
	t.Parallel()
	prefix := "fix" + strings.Repeat("\x00", maxRawReleaseNotesBytes-len("fix")-1)
	notes := SanitizeReleaseNotes(prefix + "🌿")
	if !notes.Truncated() || notes.Text() != "fix" {
		t.Fatalf("raw cutoff split a rune or retained controls: %+v", notes)
	}
}

func TestSanitizeReleaseNotesAdversarial(t *testing.T) {
	t.Parallel()
	const size = 64*1024 - len("\n- Important fix")
	var backticks strings.Builder
	for width := 1; backticks.Len()+width+1 <= size; width++ {
		backticks.WriteString(strings.Repeat("`", width))
		backticks.WriteByte(' ')
	}
	for name, raw := range map[string]string{
		"open labels":         strings.Repeat("![", size/2),
		"open destinations":   strings.Repeat("![a](", size/5),
		"deep nesting":        strings.Repeat("![a", size/4) + strings.Repeat("]", size/4),
		"unmatched backticks": backticks.String(),
		"unmatched HTML":      strings.Repeat("<a title='", size/10),
	} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			notes := SanitizeReleaseNotes(raw + "\n- Important fix")
			if !strings.HasSuffix(notes.Text(), "- Important fix") {
				t.Fatalf("sanitizer dropped the following list item")
			}
			if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
				t.Errorf("sanitized %d bytes in %s, want under 500 ms", len(raw), elapsed)
			}
		})
	}
}

func TestSanitizeReleaseNotesUnclosedFence(t *testing.T) {
	t.Parallel()
	const opening = "````text\n"
	const line = "```\n<img src=x> ![alt](url) ![broken\n[ref]: url\n"
	raw := opening + strings.Repeat(line, (MaxReleaseNotesBytes-len(opening))/len(line))
	raw += strings.Repeat("[", MaxReleaseNotesBytes-len(raw))
	start := time.Now()
	notes := SanitizeReleaseNotes(raw)
	if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
		t.Errorf("sanitized %d bytes in %s, want under 500 ms", len(raw), elapsed)
	}
	if notes.Text() != raw || notes.Truncated() {
		t.Fatal("sanitizer changed the unclosed 64 KiB fenced block")
	}
}

func TestAvailableUpdate(t *testing.T) {
	t.Parallel()
	current := versionForTest(t, "1.0.0")
	notes := SanitizeReleaseNotes("Fixes")
	date := domainshared.Some(time.Unix(42, 0).UTC())
	for _, raw := range []string{"0.9.9", "1.0.0+build", "1.0.0-rc.1", "1.0.1"} {
		t.Run(raw, func(t *testing.T) {
			next := versionForTest(t, raw)
			release, err := NewAvailableUpdate(current, next, notes, date)
			if raw != "1.0.1" {
				if err == nil {
					t.Fatal("accepted a non-newer update")
				}
				return
			}
			if err != nil || release.Version() != next || release.Notes() != notes || release.BuiltAt() != date {
				t.Fatalf("release = %+v, error = %v", release, err)
			}
		})
	}
	if _, err := NewAvailableUpdate(Version{}, current, notes, date); err == nil {
		t.Fatal("accepted an uninitialized current version")
	}
}

func TestDownloadProgress(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		in, total, downloaded, wantTotal int64
		fraction                         float64
	}{
		{-10, 4, 0, 4, 0},
		{5, -1, 5, 0, 0},
		{3, 0, 3, 0, 0},
		{-1, -1, 0, 0, 0},
		{1, 4, 1, 4, .25},
		{5, 4, 4, 4, 1},
	} {
		progress := NewDownloadProgress(tt.in, tt.total)
		if progress.Downloaded() != tt.downloaded || progress.Total() != tt.wantTotal ||
			progress.KnownTotal() != (tt.wantTotal > 0) || progress.Fraction() != tt.fraction {
			t.Errorf("incorrect progress for %d/%d: %+v", tt.in, tt.total, progress)
		}
	}
}
