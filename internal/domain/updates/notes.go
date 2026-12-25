package updates

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const MaxReleaseNotesBytes = 64 * 1024

const (
	maxMarkupPasses         = 16
	maxRawReleaseNotesBytes = 1 << 20 // MyGo's MaxManifestSize.
)

var angleRemover = strings.NewReplacer("<", "", ">", "")

const htmlTags = " a abbr acronym address applet area article aside audio b base basefont bdi bdo big blockquote body br button canvas caption center cite code col colgroup data datalist dd del details dfn dialog dir div dl dt em embed fencedframe fieldset figcaption figure font footer form frame frameset h1 h2 h3 h4 h5 h6 head header hgroup hr html i iframe img input ins kbd label legend li link main map mark marquee math menu meta meter nav nobr noembed noframes noscript object ol optgroup option output p param picture plaintext portal pre progress q rb rp rt rtc ruby s samp script search section select selectedcontent slot small source span strike strong style sub summary svg sup table tbody td template textarea tfoot th thead time title tr track tt u ul var video wbr xmp "

const htmlBlockTags = " address article aside base basefont blockquote body caption center col colgroup dd details dialog dir div dl dt fieldset figcaption figure footer form frame frameset h1 h2 h3 h4 h5 h6 head header hr html iframe legend li link main menu menuitem nav noframes ol optgroup option p param pre script search section style summary table tbody td textarea tfoot th thead title tr track ul "

type ReleaseNotes struct {
	text      string
	truncated bool
}

func SanitizeReleaseNotes(raw string) ReleaseNotes {
	truncated := len(raw) > maxRawReleaseNotesBytes
	if truncated {
		raw = truncateNoteBytes(raw, maxRawReleaseNotesBytes)
	}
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
		return ReleaseNotes{text: raw, truncated: truncated}
	}
	return ReleaseNotes{text: strings.Clone(truncateNoteBytes(raw, MaxReleaseNotesBytes)), truncated: true}
}

func truncateNoteBytes(text string, end int) string {
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end]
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
	if !strings.ContainsAny(source, "![<`") {
		return source
	}
	delimiters := matchNoteDelimiters(source)
	html := noteHTML{source: source}
	var clean strings.Builder
	blockStart := 0
	for i := 0; i < len(source); {
		if i == 0 || source[i-1] == '\n' {
			if source[i] == '\n' {
				blockStart = clean.Len()
			}
			if end := noteFencedBlockEnd(source[i:]); end != 0 {
				clean.WriteString(source[i : i+end])
				blockStart = clean.Len()
				i += end
				continue
			}
			if end := referenceDefinitionEnd(source[i:]); end != 0 {
				i += end
				continue
			}
			if noteHTMLBlockHasTail(source[i:]) {
				// Stripping the tag can expose text to a later delimiter pass.
				previous := clean.String()[blockStart:]
				if strings.Contains(previous, "![") || strings.ContainsRune(previous, '`') {
					clean.WriteByte('\n')
				}
				blockStart = clean.Len()
			}
		}
		end := i + 1
		switch source[i] {
		case '\\':
			if end < len(source) && source[end] != '\n' {
				end++
			}
		case '`':
			if codeEnd := delimiters.codeEnd(i); codeEnd != 0 {
				clean.WriteString(source[i:codeEnd])
				i = codeEnd
				continue
			}
		case '!':
			if imageEnd := delimiters.imageEnd(source, i); imageEnd != 0 {
				i = imageEnd
				continue
			}
		case '<':
			if htmlEnd := html.markupEnd(i); htmlEnd != 0 {
				i = htmlEnd
				continue
			}
		}
		literal := source[i:end]
		if removeUnstableAngles {
			literal = angleRemover.Replace(literal)
		}
		clean.WriteString(literal)
		i = end
	}
	return clean.String()
}

type noteDelimiters struct {
	code, images []int32
}

func (d noteDelimiters) codeEnd(i int) int {
	if d.code == nil {
		return 0
	}
	return int(d.code[i])
}

func (d noteDelimiters) imageEnd(source string, i int) int {
	if d.images == nil || i+1 == len(source) || source[i+1] != '[' {
		return 0
	}
	end := int(d.images[i+1])
	if end != 0 && end < len(source) && (source[end] == '[' || source[end] == '(') {
		end = int(d.images[end])
	}
	return end
}

// Index the next full run of each width. A preceding escape can consume the
// first opening backtick, but a closing run always uses its full width.
func nextCodeEnds(source string) []int32 {
	if !strings.ContainsRune(source, '`') {
		return nil
	}
	ends := make([]int32, len(source))
	next := make([]int32, len(source)+1)
	for end := len(source); end > 0; {
		start := end - 1
		if source[start] == '`' {
			for start > 0 && source[start-1] == '`' {
				start--
			}
			width := end - start
			ends[start] = next[width]
			if width > 1 {
				ends[start+1] = next[width-1]
			}
			next[width] = int32(end)
		}
		end = start
	}
	return ends
}

func matchNoteDelimiters(source string) noteDelimiters {
	d := noteDelimiters{code: nextCodeEnds(source)}
	if strings.Contains(source, "![") {
		d.images = make([]int32, len(source))
	}
	if d.code == nil && d.images == nil {
		return d
	}
	var stack noteDelimiterStack
	for start := 0; start < len(source); {
		end := nextNoteBlock(source, start)
		if _, width, _ := noteFenceOpening(source[start:end]); width != 0 {
			if d.code != nil {
				clear(d.code[start:end])
			}
			start = end
			continue
		}
		stack.reset()
		for i := start; i < end; i++ {
			switch source[i] {
			case '\\':
				if i+1 < end && source[i+1] != '\n' {
					i++
				}
			case '`':
				if codeEnd := d.codeEnd(i); stack.quote == 0 && codeEnd != 0 && codeEnd <= end {
					i = codeEnd - 1
				} else {
					d.code[i] = 0
					for i+1 < end && source[i+1] == '`' {
						i++
						d.code[i] = 0
					}
				}
			default:
				if d.images != nil {
					stack.match(source, i, d.images)
				}
			}
		}
		start = end
	}
	return d
}

type noteDelimiterStack struct {
	brackets, parens []int
	destination      int
	quote            byte
}

func (s *noteDelimiterStack) reset() {
	s.brackets = s.brackets[:0]
	s.parens = s.parens[:0]
	s.destination = -1
	s.quote = 0
}

func (s *noteDelimiterStack) match(source string, i int, ends []int32) {
	c := source[i]
	if s.quote != 0 {
		if c == s.quote {
			s.quote = 0
		}
		return
	}
	switch c {
	case '[':
		s.brackets = append(s.brackets, i)
	case ']':
		if n := len(s.brackets); n != 0 {
			open := s.brackets[n-1]
			s.brackets = s.brackets[:n-1]
			ends[open] = int32(i + 1)
			if open > 0 && source[open-1] == '!' {
				s.destination = i + 1
			}
		}
	case '(':
		if i == s.destination || len(s.parens) != 0 {
			s.parens = append(s.parens, i)
		}
	case ')':
		if n := len(s.parens); n != 0 {
			ends[s.parens[n-1]] = int32(i + 1)
			s.parens = s.parens[:n-1]
		}
	case '"', '\'':
		if len(s.parens) != 0 && (source[i-1] == ' ' || source[i-1] == '\n') {
			s.quote = c
		}
	}
}

func nextNoteBlock(source string, start int) int {
	if end := noteFencedBlockEnd(source[start:]); end != 0 {
		return start + end
	}
	line, following, _ := strings.Cut(source[start:], "\n")
	if following == "" {
		return len(source)
	}
	end := start + len(line) + 1
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' && noteATXHeading.MatchString(line) {
		return end
	}
	for end < len(source) {
		line, _, newline := strings.Cut(source[end:], "\n")
		if noteBlockBoundary(line) {
			break
		}
		end += len(line)
		if newline {
			end++
		}
	}
	return end
}

var (
	noteATXHeading     = regexp.MustCompile(`^#{1,6}(?: |$)`)
	noteOrderedList    = regexp.MustCompile(`^[0-9]+[.)](?: |$)`)
	noteThematicBreak  = regexp.MustCompile(`^(?:-(?: *-){2,}|\*(?: *\*){2,}|_(?: *_){2,})$`)
	noteReferenceLabel = regexp.MustCompile(`^ {0,3}\[(?:\\.|[^\[\]\\])+\]:`)
)

func noteFenceRun(line string) (marker byte, width int, tail string) {
	indent := 0
	for indent < len(line) && indent < 4 && line[indent] == ' ' {
		indent++
	}
	if indent == 4 || indent == len(line) || line[indent] != '`' && line[indent] != '~' {
		return 0, 0, ""
	}
	marker = line[indent]
	end := indent + 1
	for end < len(line) && line[end] == marker {
		end++
	}
	return marker, end - indent, line[end:]
}

func noteFenceOpening(source string) (marker byte, width int, body int) {
	marker, width, tail := noteFenceRun(source)
	if width < 3 {
		return 0, 0, 0
	}
	info, _, newline := strings.Cut(tail, "\n")
	if marker == '`' && strings.ContainsRune(info, '`') {
		return 0, 0, 0
	}
	return marker, width, len(source) - len(tail) + noteLineEnd(info, newline)
}

func noteFencedBlockEnd(source string) int {
	marker, width, end := noteFenceOpening(source)
	if width == 0 {
		return 0
	}
	for end < len(source) {
		line, _, newline := strings.Cut(source[end:], "\n")
		closing, length, tail := noteFenceRun(line)
		end += noteLineEnd(line, newline)
		if closing == marker && length >= width && strings.Trim(tail, " ") == "" {
			break
		}
	}
	return end
}

func noteBlockBoundary(line string) bool {
	if _, width, _ := noteFenceOpening(line); width != 0 {
		return true
	}
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '>' {
		return true
	}
	if strings.ContainsRune("-+*", rune(line[0])) && (len(line) == 1 || line[1] == ' ') {
		return true
	}
	switch line[0] {
	case '<':
		return isHTMLBlockStart(line)
	case '#':
		return noteATXHeading.MatchString(line)
	case '-', '*', '_':
		return noteThematicBreak.MatchString(line)
	default:
		return line[0] >= '0' && line[0] <= '9' && noteOrderedList.MatchString(line)
	}
}

// Only CommonMark HTML block types 1–6 can interrupt a paragraph.
func isHTMLBlockStart(line string) bool {
	if strings.HasPrefix(line, "<!--") || strings.HasPrefix(line, "<?") || strings.HasPrefix(line, "<![CDATA[") {
		return true
	}
	if strings.HasPrefix(line, "<!") {
		return len(line) > 2 && asciiLetter(line[2])
	}
	tag, ok := strings.CutPrefix(line, "<")
	if !ok {
		return false
	}
	tag = strings.TrimPrefix(tag, "/")
	end := 0
	for end < len(tag) && htmlNameByte(tag[end]) {
		end++
	}
	if end == 0 || end < len(tag) && !strings.ContainsRune(" \t/>", rune(tag[end])) {
		return false
	}
	return strings.Contains(htmlBlockTags, " "+strings.ToLower(tag[:end])+" ")
}

func noteHTMLBlockHasTail(source string) bool {
	source = strings.TrimLeftFunc(source, func(r rune) bool { return r != '\n' && unicode.IsSpace(r) })
	if source == "" || source[0] != '<' {
		return false
	}
	line, _, _ := strings.Cut(source, "\n")
	if !isHTMLBlockStart(line) {
		return false
	}
	end := (&noteHTML{source: line}).markupEnd(0)
	return end != 0 && strings.TrimSpace(line[end:]) != ""
}

func referenceDefinitionEnd(source string) int {
	if source[0] != '[' && source[0] != ' ' {
		return 0
	}
	line, next, newline := strings.Cut(source, "\n")
	label := noteReferenceLabel.FindStringIndex(line)
	if label == nil {
		return 0
	}
	end := noteLineEnd(line, newline)
	destination := strings.TrimSpace(line[label[1]:])
	if destination == "" {
		line, next, newline = strings.Cut(next, "\n")
		destination = strings.TrimSpace(line)
		if !strings.HasPrefix(destination, "<") && noteBlockBoundary(line) {
			return 0
		}
		end += noteLineEnd(line, newline)
	}
	tail, valid := afterReferenceDestination(destination)
	if !valid {
		return 0
	}
	if tail != "" {
		if !validReferenceTitle(tail) {
			return 0
		}
		return end
	}
	line, _, newline = strings.Cut(next, "\n")
	if !noteBlockBoundary(line) && validReferenceTitle(strings.TrimSpace(line)) {
		end += noteLineEnd(line, newline)
	}
	return end
}

func noteLineEnd(line string, newline bool) int {
	if newline {
		return len(line) + 1
	}
	return len(line)
}

func afterReferenceDestination(destination string) (tail string, valid bool) {
	if destination == "" {
		return "", false
	}
	end := strings.IndexFunc(destination, unicode.IsSpace)
	if end < 0 {
		end = len(destination)
	}
	if destination[0] == '<' {
		close := strings.IndexAny(destination[1:], "<>")
		if close <= 0 || destination[close+1] != '>' {
			return "", false
		}
		end = close + 2
	} else if noteBlockBoundary(destination) || !validBareReferenceDestination(destination[:end]) {
		return "", false
	}
	if end == len(destination) {
		return "", true
	}
	tail = strings.TrimLeftFunc(destination[end:], unicode.IsSpace)
	return tail, len(tail) != len(destination)-end
}

func validBareReferenceDestination(token string) bool {
	depth := 0
	for i := 0; i < len(token); i++ {
		switch token[i] {
		case '<', '>':
			return false
		case '(':
			depth++
		case ')':
			depth--
			if depth < 0 {
				return false
			}
		case '\\':
			// A backslash can escape punctuation in a Markdown destination.
			if i+1 < len(token) && strings.ContainsRune(`\()<>`, rune(token[i+1])) {
				i++
			}
		}
	}
	return depth == 0
}

func validReferenceTitle(title string) bool {
	if len(title) < 2 {
		return false
	}
	close := title[0]
	switch close {
	case '(':
		close = ')'
	case '\'', '"':
	default:
		return false
	}
	for i := 1; i < len(title); i++ {
		switch title[i] {
		case close:
			return i == len(title)-1
		case '\\':
			i++
		case '(':
			if close == ')' {
				return false
			}
		}
	}
	return false
}

type noteHTML struct {
	source string
	ends   []int32
	missed [3]bool
}

func (h *noteHTML) markupEnd(start int) int {
	text := h.source[start:]
	for kind, marker := range [...]struct{ open, close string }{
		{"<!--", "-->"}, {"<?", "?>"}, {"<![CDATA[", "]]>"},
	} {
		if len(text) >= len(marker.open) && strings.EqualFold(text[:len(marker.open)], marker.open) {
			if !h.missed[kind] {
				if end := strings.Index(text[len(marker.open):], marker.close); end >= 0 {
					return start + len(marker.open) + end + len(marker.close)
				}
				// Every later opener of this kind would scan the same
				// suffix and fail to find a terminator.
				h.missed[kind] = true
			}
			return 0
		}
	}
	return h.tagEnd(start)
}

func (h *noteHTML) tagEnd(start int) int {
	text := h.source[start:]
	if len(text) > 9 && strings.EqualFold(text[:9], "<!doctype") && text[9] == ' ' {
		return h.attributeEnd(start + 9)
	}
	name := 1
	if len(text) > name && text[name] == '/' {
		name++
	}
	if len(text) <= name || !asciiLetter(text[name]) {
		return 0
	}
	end := name + 1
	for end < len(text) && htmlNameByte(text[end]) {
		end++
	}
	if end == len(text) {
		return 0
	}
	known := name == 2 || strings.Contains(htmlTags, " "+strings.ToLower(text[name:end])+" ")
	switch text[end] {
	case '>':
		if known {
			return start + end + 1
		}
	case ' ', '\n':
		if known || !strings.HasPrefix(strings.TrimLeft(text[end:], " \n"), ">") {
			return h.attributeEnd(start + end)
		}
	case '/':
		afterSlash := strings.TrimLeft(text[end+1:], " \n")
		if strings.HasPrefix(afterSlash, ">") {
			return len(h.source) - len(afterSlash) + 1
		}
	}
	return 0
}

func asciiLetter(b byte) bool {
	return b|0x20 >= 'a' && b|0x20 <= 'z'
}

func htmlNameByte(b byte) bool {
	return asciiLetter(b) || b >= '0' && b <= '9' || b == ':' || b == '-'
}

// Index attribute tails from right to left so a malformed tag can never
// rescan a long run of quoted attributes from each nested opener.
func (h *noteHTML) attributeEnd(start int) int {
	if h.ends == nil {
		h.ends = make([]int32, len(h.source)+1)
		var single, double int
		for i := len(h.source) - 1; i >= 0; i-- {
			switch h.source[i] {
			case '>':
				h.ends[i] = int32(i + 1)
			case '<':
			case '\'':
				h.ends[i], single = h.ends[single], i+1
			case '"':
				h.ends[i], double = h.ends[double], i+1
			default:
				h.ends[i] = h.ends[i+1]
			}
		}
	}
	return int(h.ends[start])
}
