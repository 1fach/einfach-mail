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
	// linkPreviewMaxPath is in characters, over the path, query and fragment.
	linkPreviewMaxPath = 48
	// linkPreviewMaxHost is in characters. A longer host is cut at its start,
	// so the registrable domain stays whole.
	linkPreviewMaxHost = 48
	linkPillHeight     = 30
	linkPillMaxWidth   = 600
	linkPillGlyphSize  = 14
	linkPillInset      = 16
)

// LinkPreview is a link's destination split for display. The host is what a
// reader must be able to trust, so it is shown strong and its end is never cut.
type LinkPreview struct {
	Scheme string
	// Host is the lower-case host and port, or the mailto address, cut at its
	// start past linkPreviewMaxHost.
	Host string
	// Path includes the query and fragment. It is cut in the middle, so its
	// last segment stays readable.
	Path string
}

func (l LinkPreview) String() string {
	return l.Scheme + l.Host + l.Path
}

// FormatLinkPreview reports false for anything but an https or mailto
// destination, and for a host or address that could disguise itself with a
// control character, a space, an invisible or bidirectional formatting
// character, or a non-ASCII host, which would need to show as punycode to be
// told apart from a look-alike. It also refuses an https link with user info,
// an empty host or a bad port, as the app's link policy does, so a preview
// never shows a destination the app will not open.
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

// truncateMiddle keeps more of the end, where the file name or last query value
// sits.
func truncateMiddle(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	keep := limit - 1
	head := keep / 3
	return string(runes[:head]) + "…" + string(runes[len(runes)-(keep-head):])
}

// truncateStart keeps the end, where a host's registrable domain sits.
func truncateStart(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return "…" + string(runes[len(runes)-(limit-1):])
}

// LinkStatusPill floats at the bottom left of its pane. Build it as the pane's
// last child while a link is hovered or focused.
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

// linkDestination never lets a long link push the real host out of view. The
// path yields first. Only then is a host too wide for the row cut at its start,
// so its registrable domain stays visible.
func linkDestination(link func() LinkPreview) {
	p := theme.Of()
	line := s.Of(s.SingleLine(true), s.FontSize(theme.Caption))
	quiet := s.Of(line, s.MinWidth(0), s.TextColor(p.TextSubtle))
	optionalText(func() string { return link().Scheme }, quiet, s.NoShrink(true))
	ui.Row().Style(s.MinWidth(0), s.Shrink(1)).Children(func() {
		ui.Text(func() string { return link().Host }).
			TruncateStart().
			Style(line, s.NoShrink(true), s.MaxWidth(s.Fill), s.TextColor(p.Text), s.FontWeight(s.Medium))
		optionalText(func() string { return link().Path }, quiet, s.Shrink(1))
	})
}
