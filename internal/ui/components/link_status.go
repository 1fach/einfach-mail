package components

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	// linkPreviewMaxPath is the most characters of a path, query and fragment
	// the preview shows before it cuts the middle out.
	linkPreviewMaxPath = 48
	linkPillHeight     = 30
	linkPillMaxWidth   = 600
	linkPillGlyphSize  = 14
	linkPillInset      = 16
)

// LinkPreview is a link's destination split for display, as a browser's status
// line shows it. The host is the part a reader must be able to trust, so it is
// shown whole and strong; the rest is quiet and may be shortened.
type LinkPreview struct {
	// Scheme is "https://" or "mailto:".
	Scheme string
	// UserInfo is the "name@" a URL carries before its host, which a
	// look-alike link uses to hide the real host. It is empty for most URLs.
	UserInfo string
	// Host is the real host and port of an https link, or the address of a
	// mailto link. It is never shortened.
	Host string
	// Path is the path, query and fragment, cut in the middle past
	// linkPreviewMaxPath characters so its last segment stays readable.
	Path string
}

// String returns the preview as one line, as it reads.
func (l LinkPreview) String() string {
	return l.Scheme + l.UserInfo + l.Host + l.Path
}

// FormatLinkPreview splits a link for display. It reports false for anything
// but an https or a mailto destination, and for a link whose host or address
// holds a character that could disguise it: a control character, a space, an
// invisible or bidirectional formatting character, or a non-ASCII host, which
// would need to show as punycode to be told apart from a look-alike.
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
	if u.Host == "" || !isASCII(u.Host) {
		return LinkPreview{}, false
	}
	rest := u.EscapedPath()
	if u.ForceQuery || u.RawQuery != "" {
		rest += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		rest += "#" + u.EscapedFragment()
	}
	link := LinkPreview{Scheme: "https://", Host: u.Host, Path: truncateMiddle(rest, linkPreviewMaxPath)}
	if u.User != nil {
		link.UserInfo = u.User.String() + "@"
	}
	return link, true
}

func formatMailto(raw string) (LinkPreview, bool) {
	rest := raw[len("mailto:"):]
	address, query, hasQuery := strings.Cut(rest, "?")
	address, err := url.PathUnescape(address)
	if err != nil || address == "" || !isASCII(address) || !isPlainLink(address) {
		return LinkPreview{}, false
	}
	link := LinkPreview{Scheme: "mailto:", Host: address}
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

// LinkStatusPill builds the frosted pill that shows where a link goes, at the
// bottom left of the pane it is built in: a glyph, the quiet scheme, the host
// in strong text and the quiet path. Build it as the last child of a pane while
// a link is hovered or focused, so it floats over the content.
func LinkStatusPill(c *ui.Context, id string, link LinkPreview) ui.Element {
	p := theme.Of(c)
	glyph := icons.Link
	if link.Scheme == "mailto:" {
		glyph = icons.Envelope
	}
	quiet := func(s string) {
		if s != "" {
			ui.Text(c, s).SingleLine().FontSize(theme.Caption(c)).TextColor(p.TextSubtle)
		}
	}
	return ui.Row(c.Key(id)).
		Absolute().
		Left(linkPillInset).
		Bottom(linkPillInset).
		Height(theme.Scaled(c, linkPillHeight)).
		MaxWidth(linkPillMaxWidth).
		AlignItems(ui.Center).
		Gap(theme.SpaceS).
		PaddingStart(theme.SpaceS+theme.SpaceXXS).
		PaddingEnd(14).
		Background(p.Glass.Menu).
		Border(1, p.Glass.Rim).
		Radius(theme.RadiusPill).
		Shadow(0, 6, 18, -4, p.ShadowKey).
		Role(ui.RoleGroup).
		Label("Link destination " + link.String()).
		Children(func() {
			ui.Icon(c, glyph).FontSize(theme.Scaled(c, linkPillGlyphSize)).TextColor(p.TextSubtle)
			ui.Row(c.Key("url")).MinWidth(0).Children(func() {
				quiet(link.Scheme + link.UserInfo)
				ui.Text(c, link.Host).SingleLine().FontSize(theme.Caption(c)).TextColor(p.Text).Bold()
				quiet(link.Path)
			})
		})
}
