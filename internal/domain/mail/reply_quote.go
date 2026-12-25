package mail

import (
	"fmt"
	"html"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"einfach-mail/internal/domain/shared"
)

const (
	// replyQuoteCutMarker ends a quote that was cut. It is the same in every
	// language, so a recipient can read it without a translation.
	replyQuoteCutMarker = "[…]"
	// maxQuotedHeaderRecipients bounds the To and Cc lines of the quote header.
	maxQuotedHeaderRecipients = 50
	// MaxReplyQuoteBytes bounds the quote in each part of a reply. It leaves the
	// rest of MaxOutgoingHTMLBytes to the typed text, and keeps the request of a
	// tag-dense quote well under what a provider accepts once it is JSON encoded.
	MaxReplyQuoteBytes = 1024 * 1024

	// The quote says nothing about its direction: the original may be written
	// right to left while the reply is not, and the other way round. dir="auto"
	// lets each client pick the direction from the text, as the original had.
	replyQuoteHTMLStart = `<blockquote dir="auto">`
	replyQuoteHTMLEnd   = "</blockquote>"
)

// ReplyQuote is the original message as a reply quotes it below the typed text:
// a header with From, Date, To, Cc and Subject, then the body.
//
// It never holds a Bcc recipient. NewReplyQuote does not read the Bcc list, so
// not even the person's own sent message can carry one into a quote.
//
// The original is untrusted. The constructor flattens every header value,
// keeps only valid addresses and clean names, and makes the text and the HTML
// valid UTF-8 without control characters. It cannot check the markup. The
// application passes only a display-policy result that it balanced, so a stray
// tag cannot end the quote, and the composed body must still go through the
// outgoing sanitizer before a provider sees it. A quote is built in memory for
// one send and never stored.
type ReplyQuote struct {
	headers ForwardHeaders
	text    string
	html    string
	cut     bool
}

// NewReplyQuote builds the quote of one cached message. text is the original as
// plain text and cleanedHTML its formatted form, or "" when the original has no
// formatting. Both stand for the same content.
func NewReplyQuote(metadata MessageMetadata, recipients MessageRecipients, text, cleanedHTML string) ReplyQuote {
	var headers ForwardHeaders
	if sender, ok := metadata.Origin().ClassificationSender(); ok {
		name, _ := sender.DisplayName().Get()
		if addressee, listed := newAddressee(RecipientEntry{Name: name, Address: sender.Address()}); listed {
			headers = headers.WithFrom(addressee.header())
		}
	}
	if received := metadata.ReceivedAt(); !received.IsZero() {
		headers = headers.WithDate(received.Local().Format(time.RFC1123Z))
	}
	headers = headers.
		WithTo(quotedAddressees(recipients.to)).
		WithCc(quotedAddressees(recipients.cc))
	if subject, ok := metadata.Subject().Get(); ok {
		headers = headers.WithSubject(subject)
	}
	return ReplyQuote{
		headers: headers,
		text:    normalizeQuotedText(text),
		html:    dropControls(strings.ToValidUTF8(cleanedHTML, "\uFFFD")),
	}
}

// WithCutOriginal marks a quote whose original the application already cut
// before it reached this package. Compose then ends the quote with the marker.
func (q ReplyQuote) WithCutOriginal() ReplyQuote {
	q.cut = true
	return q
}

func (ReplyQuote) String() string { return "ReplyQuote(" + shared.Redacted + ")" }

func (q ReplyQuote) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, q.String()) }

// Compose returns the typed body with the quote below it. Both parts of the
// result stay within MaxOutgoingHTMLBytes. A quote that does not fit is cut on
// a character boundary and ends with a marker. The typed text is never cut:
// ErrOutgoingBodyTooLarge reports a typed part that leaves no room for the
// header.
//
// A plain typed body gets a plain quote with "> " on every line, however the
// original was written. An HTML typed body gets the original's cleaned HTML in
// a blockquote with dir="auto", or its text when the HTML does not fit or there
// is none. The plain companion is always the plain quote. The result still
// needs the outgoing sanitizer.
func (q ReplyQuote) Compose(typed OutgoingBody) (OutgoingBody, error) {
	plain, _, err := q.composePlain(typed.plain)
	if err != nil {
		return OutgoingBody{}, err
	}
	if !typed.IsHTML() {
		return NewPlainOutgoingBody(plain), nil
	}
	markup, _, err := q.composeHTML(typed.html)
	if err != nil {
		return OutgoingBody{}, err
	}
	return NewHTMLOutgoingBody(markup, plain)
}

// Shortened says whether a reply that quotes q ends the quote with the cut
// marker, however little the person types. It is true for an original the
// application already cut, and for one that does not fit the quote's budget in
// the plain part or in the HTML part. A reply with a long typed part may be cut
// when this is false, because the typed text takes some of the budget.
//
// Both parts count. The HTML part is the tighter one for a text with few line
// starts, because its blockquote and its escapes take room. The plain part is
// the tighter one for formatted markup that holds many short lines, because each
// line gets a "> " there.
func (q ReplyQuote) Shortened() bool {
	_, plainCut, err := q.composePlain("")
	if err != nil {
		return false
	}
	_, htmlCut, err := q.composeHTML("")
	return plainCut || (err == nil && htmlCut)
}

// composePlain and composeHTML also say whether the quote ends with the cut
// marker.
func (q ReplyQuote) composePlain(typed string) (string, bool, error) {
	var head strings.Builder
	if typed = strings.TrimRight(typed, "\r\n"); typed != "" {
		head.WriteString(typed)
		head.WriteString("\n\n")
	}
	lines := q.headers.lines()
	for _, line := range lines {
		head.WriteString(line)
		head.WriteByte('\n')
	}
	if len(lines) > 0 && q.hasBody() {
		head.WriteByte('\n')
	}
	if head.Len() > MaxOutgoingHTMLBytes {
		return "", false, ErrOutgoingBodyTooLarge
	}
	quoted, cut, err := q.fit(plainQuoteStyle, min(MaxOutgoingHTMLBytes-head.Len(), MaxReplyQuoteBytes))
	if err != nil {
		return "", false, err
	}
	return strings.TrimRight(head.String()+quoted, "\n"), cut, nil
}

func (q ReplyQuote) composeHTML(typed string) (string, bool, error) {
	var head strings.Builder
	head.WriteString(typed)
	if lines := q.headers.lines(); len(lines) > 0 {
		head.WriteString("<hr><p>")
		for i, line := range lines {
			if i > 0 {
				head.WriteString("<br>")
			}
			head.WriteString(html.EscapeString(line))
		}
		head.WriteString("</p>")
	}
	if head.Len() > MaxOutgoingHTMLBytes {
		return "", false, ErrOutgoingBodyTooLarge
	}
	if !q.hasBody() {
		return head.String(), false, nil
	}
	if q.html != "" {
		inner := q.html
		if q.cut {
			inner += "<p>" + replyQuoteCutMarker + "</p>"
		}
		formatted := replyQuoteHTMLStart + inner + replyQuoteHTMLEnd
		if len(formatted) <= MaxReplyQuoteBytes && head.Len()+len(formatted) <= MaxOutgoingHTMLBytes {
			return head.String() + formatted, q.cut, nil
		}
	}
	wrapper := len(replyQuoteHTMLStart) + len(replyQuoteHTMLEnd)
	quoted, cut, err := q.fit(htmlQuoteStyle, min(MaxOutgoingHTMLBytes-head.Len(), MaxReplyQuoteBytes)-wrapper)
	if err != nil {
		return "", false, err
	}
	return head.String() + replyQuoteHTMLStart + quoted + replyQuoteHTMLEnd, cut, nil
}

func (q ReplyQuote) hasBody() bool { return q.text != "" || q.html != "" || q.cut }

// fit renders the text, or its longest start that fits the budget with the cut
// marker as the last line, and says whether the marker ends it. A text that
// fits costs one render. A cut costs one scan of at most budget bytes, which
// measures each character as the style renders it.
func (q ReplyQuote) fit(style quoteStyle, budget int) (string, bool, error) {
	if q.text == "" && !q.cut {
		return "", false, nil
	}
	whole := q.text
	if q.cut {
		whole = withCutMarker(whole)
	}
	if len(whole) <= budget {
		if rendered := style.render(whole); len(rendered) <= budget {
			return rendered, q.cut, nil
		}
	}
	room := budget - len(style.render(withCutMarker("x"))) + len(style.render("x"))
	if room < 0 {
		return "", false, ErrOutgoingBodyTooLarge
	}
	return style.render(withCutMarker(q.text[:style.cutIndex(q.text, room)])), true, nil
}

// quoteStyle is one way to write a quote: how it renders text, and how many
// bytes each character and each line start add to the rendered form.
type quoteStyle struct {
	render    func(string) string
	cost      func(character rune) int
	lineStart int
}

// cutIndex returns the longest rune-aligned prefix of text whose rendered size
// stays within limit. The text is valid UTF-8.
func (s quoteStyle) cutIndex(text string, limit int) int {
	used, atLineStart := 0, true
	for i, character := range text {
		add := s.cost(character)
		if atLineStart {
			add += s.lineStart
		}
		if used+add > limit {
			return i
		}
		used += add
		atLineStart = character == '\n'
	}
	return len(text)
}

var (
	plainQuoteStyle = quoteStyle{render: quotePlainText, cost: utf8.RuneLen, lineStart: len("> ")}
	htmlQuoteStyle  = quoteStyle{render: quoteHTMLText, cost: htmlTextCost}
)

// htmlTextCost is the size of a character after html.EscapeString, or of the
// "<br>" that stands for a line break.
func htmlTextCost(character rune) int {
	switch character {
	case '\n':
		return len("<br>")
	case '&', '\'', '"':
		return len("&amp;")
	case '<', '>':
		return len("&lt;")
	default:
		return utf8.RuneLen(character)
	}
}

func withCutMarker(text string) string {
	text = strings.TrimRight(text, " \t\n")
	if text == "" {
		return replyQuoteCutMarker
	}
	return text + "\n" + replyQuoteCutMarker
}

func quotePlainText(text string) string {
	var quoted strings.Builder
	quoted.Grow(len(text) + 2)
	for i, line := range strings.Split(text, "\n") {
		if i > 0 {
			quoted.WriteByte('\n')
		}
		quoted.WriteByte('>')
		if line != "" {
			quoted.WriteByte(' ')
			quoted.WriteString(line)
		}
	}
	return quoted.String()
}

func quoteHTMLText(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = html.EscapeString(line)
	}
	return strings.Join(lines, "<br>")
}

// normalizeQuotedText makes untrusted body text safe to quote. Every line break
// becomes "\n" (CR, vertical tab, form feed, NEL and the Unicode separators too)
// and every other control character except a tab is dropped, so no byte of the
// original can start a new line of its own or hide inside one.
func normalizeQuotedText(text string) string {
	text = strings.ReplaceAll(strings.ToValidUTF8(text, "\uFFFD"), "\r\n", "\n")
	text = strings.Map(func(character rune) rune {
		switch {
		case character == '\r', character == '\v', character == '\f', character == 0x85, character == 0x2028, character == 0x2029:
			return '\n'
		case character == '\n', character == '\t':
			return character
		case unicode.IsControl(character):
			return -1
		}
		return character
	}, text)
	if strings.TrimSpace(text) == "" {
		return ""
	}
	return strings.TrimRight(strings.TrimLeft(text, "\n"), " \t\n")
}

// dropControls removes the control characters of untrusted markup, whatever way
// the original wrote them, except the white space an HTML text may hold.
func dropControls(markup string) string {
	return strings.Map(func(character rune) rune {
		if unicode.IsControl(character) && character != '\t' && character != '\n' && character != '\r' {
			return -1
		}
		return character
	}, markup)
}

// header returns the listed form of an addressee as a header shows it: the
// label, and the address after it when the label is a name. A name that holds
// an at sign and has no address to check it against can only mislead, so it is
// left out.
func (a Addressee) header() string {
	address := a.address.address
	if address == "" {
		if HasAtSign(a.name) {
			return ""
		}
		return a.name
	}
	if label := a.Label(); !strings.EqualFold(label, address) {
		return label + " <" + address + ">"
	}
	return address
}

func quotedAddressees(list []Addressee) string {
	var shown []string
	for _, addressee := range list {
		if len(shown) == maxQuotedHeaderRecipients {
			shown = append(shown, replyQuoteCutMarker)
			break
		}
		if header := addressee.header(); header != "" {
			shown = append(shown, header)
		}
	}
	return strings.Join(shown, ", ")
}
