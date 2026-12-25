package mail

import (
	"fmt"
	"hash/fnv"
	"reflect"
	"slices"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const (
	// unreadDotSize is the unread dot, 5 px in from the left edge of its row and
	// 22 px down.
	unreadDotSize                 = 7
	unreadDotLeft         float32 = 5
	unreadDotTop          float32 = 22
	messageRowRadius      float32 = 10
	messageTagGap         float32 = 6
	attachmentTagHeight   float32 = 20
	attachmentTagGlyph    float32 = 12
	attachmentTagFallback         = "Attachment"
	attachmentTagMaxWidth float32 = 180
)

// messageRowHeight estimates the height of a row that was never in view.
const messageRowHeight float32 = 76

// buildMessageListPane keeps its header and search field while the list below
// them changes. A list that fills the window carries the feedback banners,
// which otherwise sit in the reading pane.
func (v *View) buildMessageListPane(clock func() components.LocalClock, banners bool) {
	p := theme.Of()
	ui.Column().Key("mail-message-list").
		Role(ui.RoleGroup).
		Label("Message list").
		Style(paneStyle, s.Background(p.List), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			if banners {
				v.buildTopFeedbackBanners(clock)
			}
			v.buildListHeader()
			v.buildSearchStatus()
			v.buildInboxTabs()
			switchOn(v, v.listContent, func(content listContent) { v.buildListContent(content, clock) })
		})
}

type listContent struct {
	kind   listContentKind
	notice string
	tab    inboxTab
}

type listContentKind int

const (
	listShowsMessages listContentKind = iota
	listShowsLoading
	listShowsError
	listShowsNoFolders
	listShowsEmpty
	listShowsEmptyTab
)

func (v *View) listContent() listContent {
	switch {
	case v.listState == listLoading:
		return listContent{kind: listShowsLoading}
	case v.listState == listFailed:
		return listContent{kind: listShowsError}
	case v.selectedFolder == nil:
		return listContent{kind: listShowsNoFolders}
	case len(v.listMessages()) > 0:
		return listContent{kind: listShowsMessages}
	case v.showingInboxTabs():
		return listContent{kind: listShowsEmptyTab, tab: v.inboxTab}
	case v.search.shown:
		return listContent{kind: listShowsEmpty, notice: searchNoMatches}
	default:
		return listContent{kind: listShowsEmpty, notice: "No messages in this folder."}
	}
}

func (v *View) buildListContent(content listContent, clock func() components.LocalClock) {
	muted := s.TextColor(theme.Of().TextMuted)
	switch content.kind {
	case listShowsLoading:
		ui.Column().Key("mail-list-loading").
			Role(ui.RoleStatus).
			Label("Loading messages…").
			Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(theme.SpaceL)).
			Children(func() { components.InlineLoading("Loading messages…") })
	case listShowsError:
		v.show(func() bool { _, visible := v.listErrorNotice(); return visible }, func() {
			ui.Column().Key("mail-list-error-wrap").Style(s.Padding(theme.SpaceM)).Children(func() {
				v.notice(v.listErrorNotice)
			})
		})
	case listShowsNoFolders:
		ui.Column().Key("mail-list-empty-folders").Style(s.Padding(theme.SpaceL)).Children(func() {
			ui.Text("No visible mail folders were found.").Style(muted)
		})
	case listShowsEmptyTab:
		v.buildEmptyInboxTab(content.tab)
	case listShowsEmpty:
		ui.Column().Key("mail-list-empty").Style(s.Padding(theme.SpaceL)).Children(func() {
			ui.Text(content.notice).Style(muted)
		})
	default:
		v.buildReadyMessageList(clock)
	}
}

func (v *View) listErrorNotice() (components.InfoBarSpec, bool) {
	if v.listState != listFailed || v.selectedFolder == nil {
		return components.InfoBarSpec{}, false
	}
	msg := mailErrorMessage(v.listErr)
	if v.syncStatus == syncFailed && msg == mailErrorMessage(v.syncErr) {
		// The sync failure notice above already says this.
		return components.InfoBarSpec{}, false
	}
	return components.InfoBarSpec{
		ID:              "mail-list-error",
		Tone:            theme.ToneError,
		Message:         msg,
		Alert:           true,
		AccessibleLabel: msg,
		ActionLabel:     "Sync",
		OnAction:        v.Refresh,
	}, true
}

// messageListEntry is one row of the list. A change to a message leaves its
// entry as it was, so the row keeps its focus and scroll position.
type messageListEntry struct {
	kind messageListEntryKind
	id   domainshared.MessageID
	day  components.Date
}

type messageListEntryKind int

const (
	messageEntry messageListEntryKind = iota
	dayEntry
	searchMoreEntry
)

type shownMessages struct {
	messages []domainmail.Message
	places   map[domainshared.MessageID]int
}

func (v *View) shownMessages() *shownMessages {
	shown := &shownMessages{messages: v.listMessages()}
	shown.places = make(map[domainshared.MessageID]int, len(shown.messages))
	for i, msg := range shown.messages {
		shown.places[msg.ID()] = i
	}
	return shown
}

func (m *shownMessages) place(id domainshared.MessageID) int {
	if i, ok := m.places[id]; ok {
		return i
	}
	return components.NoSelection
}

func (v *View) messageListEntries(shown *shownMessages, clock components.LocalClock) []messageListEntry {
	entries := make([]messageListEntry, 0, len(shown.messages)+1)
	var lastDay components.Date
	for i, msg := range shown.messages {
		day := components.DateOf(clock.In(msg.Metadata().ReceivedAt()))
		if i == 0 || day != lastDay {
			// Results out of date order may come back to a day, whose header is
			// then told from the first by its message.
			entries = append(entries, messageListEntry{kind: dayEntry, day: day, id: headerID(entries, day, msg.ID())})
			lastDay = day
		}
		entries = append(entries, messageListEntry{kind: messageEntry, id: msg.ID()})
	}
	if v.searchHasMore() {
		entries = append(entries, messageListEntry{kind: searchMoreEntry})
	}
	return entries
}

// headerID returns no ID for the first header of a day, so that a new message
// at its top keeps the header. A later header of that day gets first.
func headerID(entries []messageListEntry, day components.Date, first domainshared.MessageID) domainshared.MessageID {
	if slices.Contains(entries, messageListEntry{kind: dayEntry, day: day}) {
		return first
	}
	return domainshared.MessageID{}
}

// buildReadyMessageList builds only the rows in view, and the row that is to
// take the focus wherever it is.
func (v *View) buildReadyMessageList(clock func() components.LocalClock) {
	shown := derive(v, v.shownMessages)
	entries := ui.NewMemoFunc(func() []messageListEntry {
		now, messages := clock(), shown.Get()
		return live(v, func() []messageListEntry { return v.messageListEntries(messages, now) })()
	}, slices.Equal[[]messageListEntry])
	selected := derive(v, func() int {
		if id, ok := v.mainReader.selectedMessageID(); ok {
			return shown.Get().place(id)
		}
		return components.NoSelection
	})
	focusWanted := ui.NewMemoFunc(live(v, func() []int {
		if i := slices.Index(entries.Get(), messageListEntry{kind: messageEntry, id: v.messageFocusWanted}); i >= 0 {
			return []int{i}
		}
		return nil
	}), slices.Equal[[]int])

	components.ListBox(components.ListBoxSpec{
		ID:    "cached-message-list",
		Label: "Messages",
		OnNavigate: func(move components.ListNavigation) {
			v.commit(func() { v.navigateMessageList(move) })
		},
	}, func() {
		list := ui.List(entries, func(e messageListEntry) messageListEntry { return e }, func(e messageListEntry, r ui.ListRow) {
			r.Element().Role(ui.RoleGroup)
			switch e.kind {
			case dayEntry:
				components.GroupHeader("message-day-header", func() string { return clock().DayLabel(e.day) })
			case searchMoreEntry:
				v.buildSearchMoreRow()
			default:
				v.buildMessageRow(messageRow{
					id:       e.id,
					shown:    shown,
					selected: selected,
					clock:    clock,
				})
			}
		}).
			EstimatedRowHeight(messageRowHeight).
			Keep(focusWanted.Peek).
			Role(ui.RoleGroup).
			Style(s.Grow(1), s.MinHeight(0), s.Padding(0, theme.SpaceS, theme.SpaceS, theme.SpaceS), s.Gap(theme.SpaceXXS))
		v.revealWantedMessage(list, focusWanted.Peek)
	}).Style(s.Grow(1), s.MinHeight(0))
}

// revealWantedMessage scrolls only when a row is asked to take the focus, not
// when a sync moves it.
func (v *View) revealWantedMessage(list *ui.ListElement[messageListEntry, messageListEntry], wanted func() []int) {
	ui.Watch(derive(v, func() uint64 { return v.messageFocusAsked }).Get, func(_, _ uint64) {
		for _, i := range wanted() {
			list.ScrollTo(i, 0)
		}
	})
}

func (v *View) focusMessage(id domainshared.MessageID) {
	v.messageFocusWanted = id
	v.messageFocusAsked++
	v.messageFocus.Focus(id)
}

func (v *View) navigateMessageList(move components.ListNavigation) {
	if v.inlineComposerOpen() || v.messageUpdateInProgress() {
		return
	}
	shown := v.shownMessages()
	current, hasCurrent := v.mainReader.selectedMessageID()
	selectedIdx := components.NoSelection
	if hasCurrent {
		selectedIdx = shown.place(current)
	}
	target, ok := move.Target(selectedIdx, len(shown.messages))
	if !ok {
		return
	}
	id := shown.messages[target].ID()
	v.focusMessage(id)
	if hasCurrent && current == id {
		return
	}
	v.openMessage(id)
}

type messageRow struct {
	id       domainshared.MessageID
	shown    *ui.Memo[*shownMessages]
	selected *ui.Memo[int]
	clock    func() components.LocalClock
}

func (r messageRow) index() int { return r.shown.Get().place(r.id) }

func (v *View) buildMessageRow(row messageRow) {
	id := row.id
	summary := v.messageRowSummary(row)
	selected := func() bool { return row.selected.Get() == row.index() }
	var expectedFolder domainmail.FolderReference
	if v.selectedFolder != nil {
		expectedFolder = *v.selectedFolder
	}

	opt := components.ListOption(components.ListOptionSpec{
		ID: id.Value(),
		Label: live(v, func() string {
			label := summary.Get().accessibleLabel
			if v.messageUpdateInProgress() {
				label += ", mail action pending"
			}
			return label
		}),
		Index:          row.index,
		Count:          func() int { return len(row.shown.Get().messages) },
		Selected:       selected,
		Radius:         messageRowRadius,
		Padding:        s.Padding(10, theme.SpaceM, 10, theme.SpaceL),
		SelectedRim:    true,
		SelectedShadow: true,
		Instant:        true,
		TabStop: func() bool {
			return selected() || (row.selected.Get() == components.NoSelection && row.index() == 0)
		},
		Focus: v.messageFocus.Target(id),
		OnActivate: v.act(func() {
			// An open inline composer holds the reading pane, so a row does not open.
			if v.messageUpdateInProgress() || v.inlineComposerOpen() || v.selectedFolder == nil || *v.selectedFolder != expectedFolder {
				return
			}
			v.focusMessage(id)
			v.compactPane = compactPaneReader
			v.openMessage(id)
		}),
	}, func() {
		v.buildMessageRowBody(summary.Get)
	})
	opt.Description(func() string { return summary.Get().accessibleDetails })
	if v.mailCaps().IsReadOnly() {
		return
	}
	// The menu's commands act on the open message, so the menu opening on a row
	// picks that row first. The menu is built in a binding, so it posts the pick.
	window := ui.Current()
	opt.PopoverMenu(components.GlassMenu(func(m *ui.Menu) {
		v.rev.Follow()
		if v.inlineComposerOpen() {
			return
		}
		if v.canOpenForRowMenu(id, expectedFolder) {
			window.Post(v.act(func() { v.openMessageForRowMenu(id, expectedFolder) }))
		}
		v.buildMessageRowMenu(m, id.Value())
	}))
	// An element keeps its menu for good, and a right-click on one moves the
	// focus to the list even when the menu is empty. MyGo opens none through a
	// disabled element, while a click passes through it to the row.
	v.show(v.inlineComposerOpen, func() {
		ui.Box().Key("message-row-menu-shield").
			Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0)).
			Disabled(true)
	})
}

// messageRowSummary keeps, for a row that is going, what it showed.
func (v *View) messageRowSummary(row messageRow) *ui.Memo[messageRowSummary] {
	var last messageRowSummary
	return ui.NewMemoFunc(live(v, func() messageRowSummary {
		now, shown := row.clock(), row.shown.Get()
		i := shown.place(row.id)
		if i == components.NoSelection {
			return last
		}
		last = summarizeMessageRow(shown.messages[i], now)
		last.attachment, last.attachmentNamed = v.mainReader.firstAttachmentOf(row.id)
		if v.search.uncached[row.id] {
			last.notOnDevice = true
			last.accessibleDetails += ". " + notOnDeviceText
		}
		return last
	}), func(a, b messageRowSummary) bool { return reflect.DeepEqual(a, b) })
}

func (v *View) canOpenForRowMenu(id domainshared.MessageID, expectedFolder domainmail.FolderReference) bool {
	if v.workflow == nil || v.messageUpdateInProgress() || v.selectedFolder == nil || *v.selectedFolder != expectedFolder {
		return false
	}
	if current, ok := v.mainReader.selectedMessageID(); ok && current == id {
		return false
	}
	_, serverOnly := v.uncachedSearchHit(id)
	return serverOnly || v.selectedMessageIsCached(id)
}

// openMessageForRowMenu opens the message of a row whose menu is opening, unless
// it is the message already open or loading, or the folder changed under the
// row. The menu follows the view while it shows, so this takes no focus, which
// would steal it from the menu, and it stays on the list in a compact window,
// because the reader would replace the list and drop the menu with it.
func (v *View) openMessageForRowMenu(id domainshared.MessageID, expectedFolder domainmail.FolderReference) {
	if v.canOpenForRowMenu(id, expectedFolder) {
		v.openMessage(id)
	}
}

// buildMessageRowBody lays a row out as the design does: the unread dot on the
// row's own edge, then the avatar beside a column of the sender and time, the
// subject, the preview and the tags.
func (v *View) buildMessageRowBody(summary func() messageRowSummary) {
	p := theme.Of()
	field := func(read func(messageRowSummary) string) func() string {
		return func() string { return read(summary()) }
	}
	when := func(read func(messageRowSummary) bool) func() bool {
		return func() bool { return read(summary()) }
	}
	unread := when(func(r messageRowSummary) bool { return r.unread })
	semiboldWhenUnread := s.When(unread, s.FontWeight(s.Semibold))
	line := s.Of(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	badge := func(shown func() bool, label string) {
		ui.Show(shown, func() { ui.Badge(label).Style(s.TextColor(p.TextMuted)) })
	}
	flag := func(status domainmail.FollowUpFlagStatus, color s.Color) {
		ui.Show(when(func(r messageRowSummary) bool { return r.flagStatus == status }), func() {
			ui.Icon(icons.Flag).Style(s.FontSize(theme.Length(theme.IconXS)), s.NoShrink(true), s.TextColor(color))
		})
	}

	ui.Show(unread, func() {
		ui.Box().Key("message-unread-dot").
			Style(
				s.Position(s.Absolute), s.Left(unreadDotLeft), s.Top(unreadDotTop),
				s.Width(unreadDotSize), s.Height(unreadDotSize), s.Radius(theme.RadiusPill), s.Background(p.Primary),
			)
	})
	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Start), s.Gap(theme.SpaceM)).Children(func() {
		buildSenderAvatar(summary)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
			ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				ui.Text(field(func(r messageRowSummary) string { return r.senderName })).
					Style(line, s.FontSize(theme.Body), s.FontWeight(s.Medium), semiboldWhenUnread)
				badge(when(func(r messageRowSummary) bool { return r.isDraft }), draftBadgeLabel)
				ui.Row().Style(s.NoShrink(true), s.Align(s.Center), s.Gap(messageTagGap)).Children(func() {
					flag(domainmail.FollowUpFlagged, p.Danger.Base)
					flag(domainmail.FollowUpComplete, p.Success.Base)
					ui.Text(field(func(r messageRowSummary) string { return r.timeLabel })).
						Style(
							s.SingleLine(true), s.NoShrink(true), s.FontSize(theme.Caption), s.TextColor(p.TextSubtle),
							s.When(unread, s.FontWeight(s.Semibold), s.TextColor(p.TextAccent)),
						)
				})
			})
			ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				ui.Text(field(func(r messageRowSummary) string { return r.subject })).
					Style(line, s.FontSize(theme.Label), semiboldWhenUnread)
				badge(when(func(r messageRowSummary) bool { return r.notOnDevice }), notOnDeviceText)
			})
			ui.Text(field(func(r messageRowSummary) string {
				if r.preview == "" {
					return " "
				}
				return r.preview
			})).Style(s.SingleLine(true), s.FontSize(theme.Label), s.TextColor(p.TextSubtle))
			v.buildMessageTags(summary)
		})
	})
}

// buildMessageTags is the row of category chips and the attachment tag under a
// row's preview. It has no height while the message has neither.
func (v *View) buildMessageTags(summary func() messageRowSummary) {
	chips := ui.NewMemoFunc(live(v, func() chipSet { return v.chips(summary().categories, maxRowCategoryChips) }), chipSet.equal)
	hasAttachment := func() bool { return summary().hasAttachments }
	ui.Show(func() bool { return len(chips.Get().chips) > 0 || hasAttachment() }, func() {
		ui.Row().Key("message-tags").
			Style(s.Padding(theme.SpaceXS, 0, 0, 0), s.Gap(messageTagGap), s.Align(s.Center), s.Wrap(true), s.MinWidth(0)).
			Children(func() {
				buildChipSet(chips.Get)
				ui.Show(hasAttachment, func() { buildAttachmentTag(summary) })
			})
	})
}

// buildAttachmentTag names the first attachment while the message is open and
// its attachments are loaded. The row alone knows only that there are some.
func buildAttachmentTag(summary func() messageRowSummary) {
	p := theme.Of()
	ui.Row().Key("message-attachment-tag").
		Style(
			s.Height(theme.Length(attachmentTagHeight)), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.SpaceXS),
			s.Padding(0, theme.SpaceS, 0, 6), s.Radius(theme.RadiusPill), s.Background(p.Muted),
			s.BorderWidth(1), s.BorderColor(p.HairlineStrong),
		).
		Children(func() {
			ui.Icon(func() *ui.SVG {
				if r := summary(); r.attachmentNamed {
					return attachmentTint(r.attachment).icon
				}
				return icons.Paperclip
			}).Style(
				s.FontSize(theme.Length(attachmentTagGlyph)), s.NoShrink(true),
				s.Dynamic(func() s.Attr {
					if r := summary(); r.attachmentNamed {
						return s.TextColor(attachmentTint(r.attachment).ink)
					}
					return s.TextColor(p.TextMuted)
				}),
			)
			ui.Text(func() string {
				if r := summary(); r.attachmentNamed {
					return r.attachment.Name()
				}
				return attachmentTagFallback
			}).Style(s.SingleLine(true), s.FontSize(theme.Micro), s.FontWeight(s.Medium), s.TextColor(p.TextMuted), s.MaxWidth(theme.Length(attachmentTagMaxWidth)))
		})
}

// buildSenderAvatar picks the tint from the sender's address, so a sender
// always has the same color.
func buildSenderAvatar(summary func() messageRowSummary) {
	p := theme.Of()
	tone := func() theme.AvatarTone { return p.Avatar[avatarToneIndex(summary().senderKey)] }
	size := theme.Length(theme.AvatarMedium)
	ui.Row().
		Style(
			s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusPill),
			s.Background(func() s.Color { return tone().Fill }), s.Align(s.Center), s.Justify(s.Center),
			s.BorderWidth(1), s.BorderColor(p.Divider),
		).
		Children(func() {
			ui.Text(func() string { return senderInitials(summary().senderName) }).
				Style(s.SingleLine(true), s.FontWeight(s.Semibold), s.FontSize(theme.Caption), s.TextColor(func() s.Color { return tone().Ink }))
		})
}

func avatarToneIndex(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(key)))
	return int(h.Sum32() % uint32(theme.AvatarToneCount))
}

func senderInitials(name string) string {
	words := strings.Fields(name)
	if len(words) == 0 {
		return "?"
	}
	first := firstLetter(words[0])
	if len(words) == 1 {
		return first
	}
	return first + firstLetter(words[len(words)-1])
}

func firstLetter(word string) string {
	for _, r := range word {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return strings.ToUpper(string(r))
		}
	}
	return "?"
}

type messageRowSummary struct {
	senderName string
	// senderKey is the sender's address, or the name when the message has none.
	senderKey      string
	senderFull     string
	subject        string
	dayLabel       string
	timeLabel      string
	unread         bool
	isDraft        bool
	flagStatus     domainmail.FollowUpFlagStatus
	hasAttachments bool
	// attachment is the first attachment of the message while it is open with
	// its attachments loaded, and attachmentNamed says so.
	attachment        domainmail.Attachment
	attachmentNamed   bool
	notOnDevice       bool
	highImportance    bool
	preview           string
	categories        []domainmail.CategoryName
	accessibleLabel   string
	accessibleDetails string
}

func summarizeMessageRow(msg domainmail.Message, clock components.LocalClock) messageRowSummary {
	meta := msg.Metadata()
	localTime := clock.In(meta.ReceivedAt())
	day := clock.DayLabel(components.DateOf(localTime))
	tm := clock.FormatTime(meta.ReceivedAt())
	senderName := messageSenderName(msg)
	senderFull := messageSenderFull(msg)
	senderKey := senderName
	if mb, ok := senderMailbox(msg); ok {
		senderKey = mb.Address()
	}
	subject := "(No subject)"
	if s, ok := meta.Subject().Get(); ok && strings.TrimSpace(s) != "" {
		subject = s
	}
	unread := meta.ReadState() == domainmail.ReadStateUnread
	isDraft, _ := meta.IsDraft().Get()
	flagStatus, _ := meta.FollowUpFlagStatus().Get()
	hasAttachments, _ := meta.HasAttachments().Get()
	importance, _ := meta.Importance().Get()
	highImportance := importance == domainmail.ImportanceHigh
	previewText := ""
	if pv, ok := meta.Preview().Get(); ok {
		previewText = pv.Value()
	}

	var details []string
	if unread {
		details = append(details, "Unread")
	}
	if isDraft {
		details = append(details, draftBadgeLabel)
	}
	details = append(details, fmt.Sprintf("%s, %s", day, tm))
	if highImportance {
		details = append(details, highImportanceLabel)
	}
	switch flagStatus {
	case domainmail.FollowUpFlagged:
		details = append(details, "Flagged")
	case domainmail.FollowUpComplete:
		details = append(details, "Flag complete")
	}
	if hasAttachments {
		details = append(details, "Has attachments")
	}
	categories, _ := categoriesOf(msg)
	if len(categories) > 0 {
		details = append(details, "Categories: "+categoryNames(categories))
	}
	if previewText != "" {
		details = append(details, previewText)
	}

	return messageRowSummary{
		senderName:        senderName,
		senderKey:         senderKey,
		senderFull:        senderFull,
		subject:           subject,
		dayLabel:          day,
		timeLabel:         tm,
		unread:            unread,
		isDraft:           isDraft,
		flagStatus:        flagStatus,
		hasAttachments:    hasAttachments,
		highImportance:    highImportance,
		preview:           previewText,
		categories:        categories,
		accessibleLabel:   fmt.Sprintf("%s. %s", senderFull, subject),
		accessibleDetails: strings.Join(details, ". "),
	}
}

func senderMailbox(msg domainmail.Message) (domainmail.Mailbox, bool) {
	origin := msg.Metadata().Origin()
	if from, ok := origin.From().Get(); ok {
		return from, true
	}
	if sender, ok := origin.Sender().Get(); ok {
		return sender, true
	}
	return domainmail.Mailbox{}, false
}

func messageSenderName(msg domainmail.Message) string {
	mb, ok := senderMailbox(msg)
	if !ok {
		return "Unknown sender"
	}
	if dn := senderDisplayName(mb); dn != "" {
		return dn
	}
	return senderDisplayAddress(mb)
}

// senderDisplayName is the name the server gave, cleaned of control and
// direction characters. The mailbox keeps the raw name, which a forward quotes.
func senderDisplayName(mb domainmail.Mailbox) string {
	dn, _ := mb.DisplayName().Get()
	return domainmail.SanitizeDisplayName(dn)
}

// senderDisplayAddress is the address cleaned the way the name is, so that a
// direction character in it cannot reorder what is drawn. The mailbox keeps the
// raw address, which replies and forwards use.
func senderDisplayAddress(mb domainmail.Mailbox) string {
	return domainmail.SanitizeDisplayName(mb.Address())
}

func messageSenderFull(msg domainmail.Message) string {
	mb, ok := senderMailbox(msg)
	if !ok {
		return "Unknown sender"
	}
	if dn := senderDisplayName(mb); dn != "" {
		return fmt.Sprintf("%s <%s>", dn, senderDisplayAddress(mb))
	}
	return senderDisplayAddress(mb)
}
