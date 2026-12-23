package components

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
func LinkStatusPill(id string, link LinkPreview) ui.Element {
	p := theme.Of()
	glyph := icons.Link
	if link.Scheme == "mailto:" {
		glyph = icons.Envelope
	}
	quiet := func(s string, shrink float32) {
		if s != "" {
			// TODO(mygo 1.0): .TextColor(p.TextSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(s).Style(style.SingleLine(true), style.Shrink(shrink), style.MinWidth(0), style.FontSize(theme.Caption()), style.TextColor(p.TextSubtle))
		}
	}
	// TODO(mygo 1.0): .Background(p.Glass.Menu) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Glass.Edge) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Shadow(p.ShadowKey) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Shadow(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Row().Key(id).
		Style(style.Position(style.Absolute), style.Left(linkPillInset), style.Bottom(linkPillInset), style.Height(theme.Scaled(linkPillHeight)), style.MaxWidth(theme.Scaled(linkPillMaxWidth)), style.Align(style.Center), style.Gap(theme.SpaceS), style.PaddingStart(theme.SpaceS+theme.SpaceXXS), style.PaddingEnd(14), style.Background(p.Glass.Menu), style.BorderWidth(1), style.BorderColor(p.Glass.Edge), style.Radius(theme.RadiusPill), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: -4, Color: p.ShadowKey})).
		Role(ui.RoleGroup).
		Label("Link destination " + link.String()).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextSubtle) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(glyph).Style(style.FontSize(theme.Scaled(linkPillGlyphSize)), style.TextColor(p.TextSubtle))
			ui.Row().Key("url").Style(style.MinWidth(0)).Children(func() {
				// The scheme keeps its width and the path yields first, so a
				// long link never pushes the real host out of view. The host
				// and the path share a row that takes whatever the scheme
				// leaves. The host never shrinks, so the path gives up all the
				// room it has before the host loses any. It is capped at the
				// row's width, though, so a host too wide even with no path
				// is cut at its start, never at its end, and its registrable
				// domain stays visible.
				quiet(link.Scheme, 0)
				ui.Row().Key("host-and-path").Style(style.MinWidth(0), style.Shrink(1)).Children(func() {
					// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(link.Host).Style(style.SingleLine(true), style.NoShrink(true), style.MaxWidth(style.Percent(100)), style.FontSize(theme.Caption()), style.TextColor(p.Text), style.FontWeight(style.Bold)).TruncateStart()
					quiet(link.Path, 1)
				})
			})
		})
}
