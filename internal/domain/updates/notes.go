package updates

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxReleaseNotesBytes = 64 * 1024

const maxMarkupPasses = 16

var (
	noteMarkup = regexp.MustCompile(
		`(?is:<!--.*?(?:-->|$)|<\?.*?(?:\?>|$)|<!\[CDATA\[.*?(?:\]\]>|$)|` +
			`<!DOCTYPE\b(?:[^>"']|"[^"]*"|'[^']*')*>|` +
			`</?[a-z][a-z0-9:-]*(?:/[ \t\n]*|[ \t\n]+(?:[^<>"']|"[^"]*"|'[^']*')*)?>)|` +
			`\\[^\n]|\x60+|!\[|` +
			`(?m:^ {0,3}\[(?:\\.|[^\[\]\\\n])+\]: *(?:\n[^\S\n]*[^\s][^\n]*|[^\n]*)(?:\n {1,3}(?:"[^"\n]*"|'[^'\n]*'|\([^()\n]*\))[^\S\n]*)?(?:\n|$))`,
	)
	angleRemover = strings.NewReplacer("<", "", ">", "")
)

const htmlTags = " a abbr acronym address applet area article aside audio b base basefont bdi bdo big blockquote body br button canvas caption center cite code col colgroup data datalist dd del details dfn dialog dir div dl dt em embed fencedframe fieldset figcaption figure font footer form frame frameset h1 h2 h3 h4 h5 h6 head header hgroup hr html i iframe img input ins kbd label legend li link main map mark marquee math menu meta meter nav nobr noembed noframes noscript object ol optgroup option output p param picture plaintext portal pre progress q rb rp rt rtc ruby s samp script search section select selectedcontent slot small source span strike strong style sub summary svg sup table tbody td template textarea tfoot th thead time title tr track tt u ul var video wbr xmp "

type ReleaseNotes struct {
	text      string
	truncated bool
}

func SanitizeReleaseNotes(raw string) ReleaseNotes {
	raw = strings.ReplaceAll(raw, "\r\n", "\n")
	raw = strings.ToValidUTF8(raw, "")
	raw = strings.Map(func(r rune) rune {
		switch r {
		case '\r', '\n':
			return '\n'
		case '\t':
			return ' '
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, raw)
	raw = trimNotes(cleanNoteMarkup(raw))
	if len(raw) <= MaxReleaseNotesBytes {
		return ReleaseNotes{text: raw}
	}
	end := MaxReleaseNotesBytes
	for !utf8.RuneStart(raw[end]) {
		end--
	}
	return ReleaseNotes{text: strings.Clone(raw[:end]), truncated: true}
}

func (n ReleaseNotes) Text() string    { return n.text }
func (n ReleaseNotes) Empty() bool     { return strings.TrimSpace(n.text) == "" }
func (n ReleaseNotes) Truncated() bool { return n.truncated }

func trimNotes(text string) string {
	for line, rest, ok := strings.Cut(text, "\n"); ok && strings.TrimSpace(line) == ""; line, rest, ok = strings.Cut(text, "\n") {
		text = rest
	}
	return strings.TrimRightFunc(text, unicode.IsSpace)
}

func cleanNoteMarkup(text string) string {
	for range maxMarkupPasses {
		clean := stripNoteMarkup(text, false)
		if clean == text {
			return text
		}
		text = clean
	}
	// Dropping deeply nested tags can expose new tags on each pass.
	return stripNoteMarkup(text, true)
}

func stripNoteMarkup(source string, removeUnstableAngles bool) string {
	var clean strings.Builder
	writeText := func(text string) {
		if removeUnstableAngles {
			text = angleRemover.Replace(text)
		}
		clean.WriteString(text)
	}
	text := source
	for len(text) > 0 {
		match := noteMarkup.FindStringIndex(text)
		if match == nil {
			writeText(text)
			break
		}
		writeText(text[:match[0]])
		start := len(source) - len(text) + match[0]
		marker := text[match[0]:match[1]]
		text = text[match[1]:]
		switch {
		case marker == "![":
			if rest, matched := afterImageDelimiter(text, '[', ']'); matched {
				text = rest
				switch {
				case strings.HasPrefix(text, "("):
					text, _ = afterImageDelimiter(text[1:], '(', ')')
				case strings.HasPrefix(text, "["):
					text, _ = afterImageDelimiter(text[1:], '[', ']')
				}
			}
		case marker[0] == '`':
			end := inlineCodeEnd(text, len(marker))
			clean.WriteString(marker)
			clean.WriteString(text[:end])
			text = text[end:]
		case marker[0] == '\\':
			writeText(marker)
		case marker[0] == '<':
			if !isHTMLMarkup(marker) {
				writeText(marker)
			}
		default:
			// A reference definition starts on its own line. The regex also
			// sees the beginning of each suffix we scan as a line start.
			if start > 0 && source[start-1] != '\n' {
				writeText(marker[:1])
				text = source[start+1:]
			}
		}
	}
	return clean.String()
}

func isHTMLMarkup(marker string) bool {
	if marker[1] == '!' || marker[1] == '?' || marker[1] == '/' {
		return true
	}
	end := 1 + strings.IndexAny(marker[1:], " \t\n/>")
	return strings.TrimSpace(marker[end:len(marker)-1]) != "" ||
		strings.Contains(htmlTags, " "+strings.ToLower(marker[1:end])+" ")
}

func inlineCodeEnd(text string, width int) int {
	for offset := 0; offset < len(text); {
		start := strings.IndexByte(text[offset:], '`')
		if start < 0 {
			break
		}
		start += offset
		offset = start + 1
		for offset < len(text) && text[offset] == '`' {
			offset++
		}
		if offset-start == width {
			return offset
		}
	}
	return 0
}

func afterImageDelimiter(text string, open, close byte) (rest string, matched bool) {
	depth := 1
	var quote byte
	for i := 0; i < len(text); i++ {
		c := text[i]
		switch {
		case c == '\n':
			if strings.HasPrefix(strings.TrimLeft(text[i+1:], " "), "\n") {
				return text, false
			}
		case c == '\\':
			if i+1 < len(text) && text[i+1] != '\n' {
				i++
			}
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case open == '(' && (c == '"' || c == '\'') && i > 0 && (text[i-1] == ' ' || text[i-1] == '\n'):
			quote = c
		case c == open:
			depth++
		case c == close:
			depth--
			if depth == 0 {
				return text[i+1:], true
			}
		}
	}
	return text, false
}
