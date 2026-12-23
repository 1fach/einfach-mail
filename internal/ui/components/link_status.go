package components

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	// linkPreviewMaxPath is the most characters of a path, query and fragment
	// the preview shows before it cuts the middle out.
	linkPreviewMaxPath = 48
	// linkPreviewMaxHost is the most characters of a host or address the
	// preview shows. A longer one is cut at its start, so the registrable
	// domain at its end stays whole.
	linkPreviewMaxHost = 48
	linkPillHeight     = 30
	linkPillMaxWidth   = 600
	linkPillGlyphSize  = 14
	linkPillInset      = 16
)

// LinkPreview is a link's destination split for display, as a browser's status
// line shows it. The host is the part a reader must be able to trust, so it is
// shown strong and its end is never cut; the rest is quiet and may be
// shortened.
type LinkPreview struct {
	// Scheme is "https://" or "mailto:".
	Scheme string
	// Host is the lower-case host and port of an https link, or the address
	// of a mailto link. Past linkPreviewMaxHost characters it is cut at its
	// start, behind an ellipsis, so its end stays whole.
	Host string
	// Path is the path, query and fragment, cut in the middle past
	// linkPreviewMaxPath characters so its last segment stays readable.
	Path string
}

// String returns the preview as one line, as it reads.
func (l LinkPreview) String() string {
	return l.Scheme + l.Host + l.Path
}

// FormatLinkPreview splits a link for display. It reports false for anything
// but an https or a mailto destination, and for a link whose host or address
// holds a character that could disguise it: a control character, a space, an
// invisible or bidirectional formatting character, or a non-ASCII host, which
// would need to show as punycode to be told apart from a look-alike. It also
// refuses an https link with user info, an empty host or a bad port, as the
// app's own link policy does, so the preview never shows a destination the
// app will not open.
func FormatLinkPreview(raw string) (LinkPreview, bool) {
	if raw == "" || !isPlainLink(raw) {
		return LinkPreview{}, false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return LinkPreview{}, false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return formatHTTPS(u)
	case "mailto":
		return formatMailto(raw)
	default:
		return LinkPreview{}, false
	}
}

func formatHTTPS(u *url.URL) (LinkPreview, bool) {
	if u.User != nil || !validHTTPSHost(u) {
		return LinkPreview{}, false
	}
	rest := u.EscapedPath()
	if u.ForceQuery || u.RawQuery != "" {
		rest += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		rest += "#" + u.EscapedFragment()
	}
	return LinkPreview{
		Scheme: "https://",
		Host:   truncateStart(strings.ToLower(u.Host), linkPreviewMaxHost),
		Path:   truncateMiddle(rest, linkPreviewMaxPath),
	}, true
}

// validHTTPSHost reports whether u names a host the preview can show: a
// non-empty ASCII host, with no port or a port from 1 to 65535.
func validHTTPSHost(u *url.URL) bool {
	if u.Hostname() == "" || !isASCII(u.Host) || strings.HasSuffix(u.Host, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		return err == nil && n >= 1 && n <= 65535
	}
	return true
}

func formatMailto(raw string) (LinkPreview, bool) {
	rest := raw[len("mailto:"):]
	address, query, hasQuery := strings.Cut(rest, "?")
	address, err := url.PathUnescape(address)
	if err != nil || address == "" || !isASCII(address) || !isPlainLink(address) {
		return LinkPreview{}, false
	}
	link := LinkPreview{Scheme: "mailto:", Host: truncateStart(address, linkPreviewMaxHost)}
	if hasQuery {
		link.Path = truncateMiddle("?"+query, linkPreviewMaxPath)
	}
	return link, true
}

// isPlainLink reports whether s holds no space, control or invisible
// formatting character.
func isPlainLink(s string) bool {
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return false
		}
	}
	return true
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// truncateMiddle cuts the middle of s to an ellipsis when it is longer than
// limit characters, keeping about a third of the rest at its start and the
// remainder at its end, where the file name or the last query value sits.
func truncateMiddle(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	keep := limit - 1
	head := keep / 3
	return string(runes[:head]) + "…" + string(runes[len(runes)-(keep-head):])
}

// truncateStart cuts the start of s to an ellipsis when it is longer than limit
// characters, keeping the end, where a host's registrable domain sits.
func truncateStart(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return "…" + string(runes[len(runes)-(limit-1):])
}

// LinkStatusPill builds the frosted pill that shows where a link goes, at the
// bottom left of the pane it is built in: a glyph, the quiet scheme, the host
// in strong text and the quiet path. Build it as the last child of a pane while
// a link is hovered or focused, so it floats over the content.
func LinkStatusPill(id string, link func() LinkPreview) ui.Element {
	p := theme.Of()
	return ui.Row().Key(id).
		Role(ui.RoleGroup).
		Label(func() string { return "Link destination " + link().String() }).
		Style(
			s.Position(s.Absolute), s.Left(linkPillInset), s.Bottom(linkPillInset),
			s.Height(theme.Length(linkPillHeight)), s.MaxWidth(theme.Length(linkPillMaxWidth)),
			s.Align(s.Center), s.Gap(theme.SpaceS),
			s.PaddingStart(theme.SpaceS+theme.SpaceXXS), s.PaddingEnd(14),
			s.Background(p.Glass.Menu), s.BorderWidth(1), s.BorderColor(p.Glass.Edge),
			s.Radius(theme.RadiusPill), s.Shadow(s.BoxShadow{Y: 6, Blur: 18, Spread: -4, Color: p.ShadowKey}),
		).
		Children(func() {
			ui.Icon(func() *ui.SVG { return link().glyph() }).
				Style(s.FontSize(theme.Length(linkPillGlyphSize)), s.TextColor(p.TextSubtle))
			ui.Row().Style(s.MinWidth(0)).Children(func() { linkDestination(link) })
		})
}

func (l LinkPreview) glyph() *ui.SVG {
	if l.Scheme == "mailto:" {
		return icons.Envelope
	}
	return icons.Link
}

// linkDestination builds the text of a link. The scheme keeps its width and the
// path yields first, so a long link never pushes the real host out of view. The
// host and the path share a row that takes whatever the scheme leaves. The host
// never shrinks, so the path gives up all the room it has before the host loses
// any. It is capped at the row's width, though, so a host too wide even with no
// path is cut at its start, never at its end, and its registrable domain stays
// visible.
func linkDestination(link func() LinkPreview) {
	p := theme.Of()
	line := s.Of(s.SingleLine(true), s.FontSize(theme.Caption))
	quiet := s.Of(line, s.MinWidth(0), s.TextColor(p.TextSubtle))
	optionalText(func() string { return link().Scheme }, quiet, s.NoShrink(true))
	ui.Row().Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
		ui.Text(func() string { return link().Host }).
			TruncateStart().
			Style(line, s.NoShrink(true), s.MaxWidth(s.Fill), s.TextColor(p.Text), s.FontWeight(s.Bold))
		optionalText(func() string { return link().Path }, quiet, s.Shrink(1))
	})
}
