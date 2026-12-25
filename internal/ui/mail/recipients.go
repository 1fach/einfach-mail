package mail

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// The To, Cc and Bcc lines under the sender. A line shows three names and the
// count of the rest. Opened, the names wrap and scroll inside the header. Each
// name is its own element, so text direction never leaks across names. A line is
// one focus group: one Tab stop, with the arrow keys, Home and End moving
// between its names.

const (
	// collapsedRecipients is how many names a long line shows before "and N more".
	collapsedRecipients = 3
	// recipientNameWidth is the widest a name grows before it is cut.
	recipientNameWidth = 240
	// openRecipientsHeight is about six lines of 13 px text at the usual size.
	openRecipientsHeight = 112
	// recipientsPerFrame is how many names an opened line adds each frame, so
	// that a list of a thousand never builds in one frame.
	recipientsPerFrame = 40
	recipientLabelGap  = theme.SpaceXS
	// recipientRingX and recipientRingY are how far the focus ring of a name
	// stands off its text.
	recipientRingX   = 3
	recipientRingY   = 1
	recipientLineGap = theme.SpaceXXS
)

// recipientKind is a line: To, Cc or Bcc.
type recipientKind int

const (
	recipientTo recipientKind = iota
	recipientCc
	recipientBcc
	recipientKinds
)

func (k recipientKind) label() string {
	switch k {
	case recipientTo:
		return recipientsToLabel
	case recipientCc:
		return recipientsCcLabel
	default:
		return recipientsBccLabel
	}
}

// shownRecipient is what one name on a line shows. An address is always the
// real one, because the name is untrusted.
type shownRecipient struct {
	text    string
	address string
}

// atSigns are the characters that read as "@" in a name: the ASCII one and the
// two whose compatibility form (Unicode NFKC and NFKD) holds one, the full-width
// U+FF20 and the small U+FE6B. The standard library has no such folding, and a
// scan of every code point finds no other, so a short fixed list is enough.
const atSigns = "@\uFF20\uFE6B"

// showRecipient picks the text of a name. A name that holds an at sign and is
// not the address is a lookalike, so the real address replaces it. A name equal
// to the address shows once, and a missing name shows the address.
func showRecipient(a domainmail.Addressee) shownRecipient {
	name := a.Name()
	recipient, hasAddress := a.Address().Get()
	if !hasAddress {
		return shownRecipient{text: name}
	}
	address := recipient.Value()
	if name == "" || (strings.ContainsAny(name, atSigns) && !strings.EqualFold(name, address)) {
		name = address
	}
	return shownRecipient{text: name, address: address}
}

// accessibleName is the name with its address, once.
func (r shownRecipient) accessibleName() string {
	switch {
	case r.address == "":
		return r.text + ", " + recipientNoAddressTip
	case r.text == r.address:
		return r.address
	default:
		return r.text + ", " + r.address
	}
}

func (r shownRecipient) tooltip() string {
	if r.address == "" {
		return recipientNoAddressTip
	}
	return r.address
}

// recipientLine is one To, Cc or Bcc line that holds someone.
type recipientLine struct {
	kind   recipientKind
	people []shownRecipient
}

// recipientLinesOf drops the lines nobody is on.
func recipientLinesOf(r domainmail.MessageRecipients) []recipientLine {
	groups := [recipientKinds][]domainmail.Addressee{recipientTo: r.To(), recipientCc: r.Cc(), recipientBcc: r.Bcc()}
	var lines []recipientLine
	for kind, group := range groups {
		if len(group) == 0 {
			continue
		}
		line := recipientLine{kind: recipientKind(kind), people: make([]shownRecipient, len(group))}
		for i, person := range group {
			line.people[i] = showRecipient(person)
		}
		lines = append(lines, line)
	}
	return lines
}

// collapsible is true for a line with more names than it shows closed.
func (l recipientLine) collapsible() bool { return len(l.people) > collapsedRecipients }

// shown is how many names the line draws.
func (l recipientLine) shown(open bool) int {
	if l.collapsible() && !open {
		return collapsedRecipients
	}
	return len(l.people)
}

// recipientsOpen is which lines of the message a pane shows are opened. The pane
// clears it with the message, so another message starts closed.
type recipientsOpen [recipientKinds]bool

// buildRecipientLines draws the lines under the sender, then what the message
// could not list.
func (v *View) buildRecipientLines(pane *readerPane, lines []recipientLine, unlisted int) {
	for _, line := range lines {
		v.buildRecipientLine(pane, line)
	}
	if unlisted > 0 {
		ui.Text(unlistedRecipientsLabel(unlisted)).Key("mail-recipients-unlisted").
			Style(s.FontSize(theme.Label), s.TextColor(theme.Of().TextSubtle))
	}
}

func (v *View) buildRecipientLine(pane *readerPane, line recipientLine) {
	p := theme.Of()
	kind := line.kind
	open := live(v, func() bool { return pane.recipientsOpen[kind] })
	shown := derive(v, func() int { return line.shown(pane.recipientsOpen[kind]) })
	built := ui.NewSignal(min(collapsedRecipients, len(line.people)))
	// An opened line grows by a batch before each frame until it holds every
	// name, so no frame builds more than a batch, the one that opens the line
	// included. A line of a batch or less opens at once. A closed line starts
	// over, and the loop stops while nothing grows.
	grow := ui.OnFrame(func(ui.Frame) bool {
		want := shown.Peek()
		if want <= collapsedRecipients {
			built.Set(min(collapsedRecipients, len(line.people)))
			return false
		}
		next := min(built.Peek()+recipientsPerFrame, want)
		built.Set(next)
		return next < want
	})
	ui.Watch(shown.Get, func(int, int) { grow.Start() })
	ui.Row().Key("mail-recipients-"+kind.label()).
		Role(ui.RoleGroup).Label(kind.label()).
		FocusGroup(ui.Horizontal|ui.Vertical).
		Style(s.Gap(recipientLabelGap), s.Align(s.Start), s.MinWidth(0)).
		Children(func() {
			ui.Text(kind.label()).AccessHidden(true).
				Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle), s.NoShrink(true))
			// The scroll area leaves room for the ring of a name beyond its edges.
			ui.ScrollView().Style(
				s.Grow(1), s.MinWidth(0), s.MaxHeight(theme.Length(openRecipientsHeight)),
				s.Padding(recipientRingY, recipientRingX), s.Margin(-recipientRingY, -recipientRingX),
			).Children(func() {
				ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.GapX(recipientLabelGap), s.GapY(recipientLineGap)).Children(func() {
					ui.For(func() []int { return indexes(min(built.Get(), shown.Get())) }, func(i int) int { return i }, func(i int) {
						v.buildRecipient(line, i, shown)
					})
					if line.collapsible() {
						v.buildRecipientsMore(pane, line, open)
					}
				})
			})
		})
}

func indexes(n int) []int {
	all := make([]int, n)
	for i := range all {
		all[i] = i
	}
	return all
}

// buildRecipient is one name and the comma after it. The ring is around the
// name alone.
func (v *View) buildRecipient(line recipientLine, i int, shown *ui.Memo[int]) {
	p := theme.Of()
	person := line.people[i]
	ui.Row().Style(s.Align(s.Center), s.MinWidth(0)).Children(func() {
		name := ui.ButtonBase().
			Role(ui.RoleListItem).
			Label(person.accessibleName()).
			PositionInSet(i+1, len(line.people)).
			FocusRingOffset(-theme.FocusRingWidth).
			Style(
				s.MaxWidth(theme.Length(recipientNameWidth)), s.MinWidth(0), s.Radius(theme.RadiusXS),
				s.Padding(recipientRingY, recipientRingX), s.Margin(-recipientRingY, -recipientRingX),
				s.TextColor(p.TextSubtle), s.Hover(s.TextColor(p.Text)),
			)
		addressTooltip(name, person.tooltip())
		if person.address != "" {
			name.PopoverMenu(components.GlassMenu(func(m *ui.Menu) {
				v.rev.Follow()
				v.buildRecipientMenu(m, person.address)
			}))
		}
		name.Children(func() {
			ui.Text(person.text).Style(s.FontSize(theme.Label), s.SingleLine(true), s.MinWidth(0))
		})
		switch {
		case i == collapsedRecipients-1 && line.collapsible():
			// The last of three closed names takes no comma before "and N more".
			ui.Show(derive(v, func() bool { return shown.Get() > i+1 }), buildRecipientComma)
		case i < len(line.people)-1:
			buildRecipientComma()
		}
	})
}

// addressTooltip gives a name the design's glass tip, which holds the address
// and nothing else. It shows on hover and on keyboard focus.
func addressTooltip(name ui.Element, text string) {
	ui.TooltipBase(name, text, func(tip ui.Element) {
		tip.Style(components.GlassPanel(), s.Padding(theme.SpaceXS, theme.SpaceS), s.Radius(theme.RadiusXS))
		ui.Text(text).Style(s.FontSize(theme.Caption), s.TextColor(theme.Of().Text), s.SingleLine(true))
	})
	name.TooltipPlacement(ui.Placement{Side: ui.SideBottom, Offset: theme.SpaceXS})
}

func buildRecipientComma() {
	ui.Text(",").AccessHidden(true).Style(s.FontSize(theme.Label), s.TextColor(theme.Of().TextSubtle), s.NoShrink(true))
}

// buildRecipientsMore is the text button that opens a long line and, once it is
// open, closes it.
func (v *View) buildRecipientsMore(pane *readerPane, line recipientLine, open func() bool) {
	kind := line.kind
	hidden := len(line.people) - collapsedRecipients
	label := func() string {
		if open() {
			return recipientsShowLessLabel
		}
		return moreRecipientsLabel(hidden)
	}
	ui.ButtonBase().
		Role(ui.RoleButton).
		Label(label).
		FocusRingOffset(-theme.FocusRingWidth).
		OnClick(v.act(func() { pane.recipientsOpen[kind] = !pane.recipientsOpen[kind] })).
		Style(s.Radius(theme.RadiusXS), s.TextColor(theme.Of().TextAccent)).
		Children(func() {
			ui.Text(label).Style(s.FontSize(theme.Label), s.SingleLine(true))
		})
}

// buildRecipientMenu is the Address Book's person menu. New mail is left out,
// not disabled, where the account cannot send, and it is disabled while a sync
// runs, as the New mail button is, so that no composer opens late from here.
func (v *View) buildRecipientMenu(m *ui.Menu, address string) {
	if v.HasPrimaryAction() {
		components.MenuItem(m, components.MenuItemSpec{
			Label: recipientNewMailLabel, Icon: icons.Compose, Disabled: v.syncStatusActive(),
			OnClick: v.act(func() { v.openNewComposerTo(address) }),
		}).ID("recipient-new-mail")
	}
	components.MenuItem(m, components.MenuItemSpec{
		Label: recipientCopyLabel, Icon: icons.Copy, OnClick: func() { v.copyRecipientAddress(address) },
	}).ID("recipient-copy-address")
}

// copyRecipientAddress puts the address on the clipboard and says how it went,
// through the mail view's toast so that nothing else shows over it.
func (v *View) copyRecipientAddress(address string) {
	ui.Current().WriteClipboardThen(address, func(err error) {
		spec := components.StatusToastSpec{Kind: components.StatusSuccess, Message: recipientCopiedToast}
		if err != nil {
			spec = components.StatusToastSpec{Kind: components.StatusError, Message: recipientCopyFailedToast}
		}
		v.commit(func() { v.notify(spec) })
	})
}

func moreRecipientsLabel(hidden int) string { return fmt.Sprintf("and %d more", hidden) }

func unlistedRecipientsLabel(count int) string {
	if count == 1 {
		return "1 recipient could not be listed"
	}
	return fmt.Sprintf("%d recipients could not be listed", count)
}
