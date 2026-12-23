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

// unreadDotSize is the diameter of the unread dot at the start of a message row.
const unreadDotSize float32 = 8

// messageRowHeight is about the height of a message row, for the rows that were
// never in view.
const messageRowHeight float32 = 76

// buildMessageListPane builds the list pane. Its header and search field stay
// while the list below them changes.
func (v *View) buildMessageListPane(clock func() components.LocalClock) {
	p := theme.Of()
	ui.Column().Key("mail-message-list").
		Role(ui.RoleGroup).
		Label("Message list").
		Style(paneStyle, s.Background(p.List), s.BorderColor(p.Divider), s.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			v.buildListHeader()
			v.buildSearchStatus()
			v.buildInboxTabs()
			switchOn(v, v.listContent, func(content listContent) { v.buildListContent(content, clock) })
		})
}

// listContent is what the list pane shows below its header.
type listContent struct {
	kind listContentKind
	// notice is the text of an empty list, and tab the Inbox tab that is empty.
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
		ui.Column().Key("mail-list-loading").Style(s.Padding(theme.SpaceL)).Children(func() {
			ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Role(ui.RoleStatus).Label("Loading messages…").Children(func() {
				ui.Spinner().Label("Loading messages…")
				ui.Text("Loading messages…").Style(muted)
			})
		})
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

// messageListEntry is one row of the list: a message, the header of a day, or
// the row that loads more results. A change to a message leaves its entry, so
// its row, with the focus and the scroll position, stays.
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

// shownMessages is the list as it is after one commit, with the place of each
// message in it.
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

// place returns the index of the message, or components.NoSelection.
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

// headerID returns no ID for the first header of a day, so that a new message at
// its top keeps the header, and first for a later one.
func headerID(entries []messageListEntry, day components.Date, first domainshared.MessageID) domainshared.MessageID {
	if slices.Contains(entries, messageListEntry{kind: dayEntry, day: day}) {
		return first
	}
	return domainshared.MessageID{}
}

// buildReadyMessageList builds the rows in view, so a folder of any length costs
// the same. The row that is to take the focus is built wherever it is.
func (v *View) buildReadyMessageList(clock func() components.LocalClock) {
	shown := derive(v, v.shownMessages)
	entries := ui.NewMemoFunc(func() []messageListEntry {
		now, messages := clock(), shown.Get()
		return live(v, func() []messageListEntry { return v.messageListEntries(messages, now) })()
	}, slices.Equal[[]messageListEntry])
	selected := derive(v, func() int {
		if id, ok := v.selectedMessageID(); ok {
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
			Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceXS), s.Gap(theme.SpaceXXS))
		v.revealWantedMessage(list, focusWanted.Peek)
	}).Style(s.Grow(1), s.MinHeight(0))
}

// revealWantedMessage scrolls to the row that is asked to take the focus. A sync
// that moves the row asks nothing, so nothing scrolls.
func (v *View) revealWantedMessage(list *ui.ListElement[messageListEntry, messageListEntry], wanted func() []int) {
	ui.Watch(derive(v, func() uint64 { return v.messageFocusAsked }).Get, func(_, _ uint64) {
		for _, i := range wanted() {
			list.ScrollTo(i, 0)
		}
	})
}

// focusMessage moves the keyboard focus to the row of a message.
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
	current, hasCurrent := v.selectedMessageID()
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

// messageRow is what a message row reads: the list and its selection, which are
// the same for every row.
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
		Index:    row.index,
		Count:    func() int { return len(row.shown.Get().messages) },
		Selected: selected,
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

// messageRowSummary follows what the row of a message shows. A row that is going
// keeps what it showed.
func (v *View) messageRowSummary(row messageRow) *ui.Memo[messageRowSummary] {
	var last messageRowSummary
	return ui.NewMemoFunc(live(v, func() messageRowSummary {
		now, shown := row.clock(), row.shown.Get()
		i := shown.place(row.id)
		if i == components.NoSelection {
			return last
		}
		last = summarizeMessageRow(shown.messages[i], now)
		if v.search.uncached[row.id] {
			last.notOnDevice = true
			last.accessibleDetails += ". " + notOnDeviceText
		}
		return last
	}), func(a, b messageRowSummary) bool { return reflect.DeepEqual(a, b) })
}

// canOpenForRowMenu reports whether openMessageForRowMenu would open the
// message of a row whose menu is showing.
func (v *View) canOpenForRowMenu(id domainshared.MessageID, expectedFolder domainmail.FolderReference) bool {
	if v.workflow == nil || v.messageUpdateInProgress() || v.selectedFolder == nil || *v.selectedFolder != expectedFolder {
		return false
	}
	if current, ok := v.selectedMessageID(); ok && current == id {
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

func (v *View) buildMessageRowBody(summary func() messageRowSummary) {
	p := theme.Of()
	field := func(read func(messageRowSummary) string) func() string {
		return func() string { return read(summary()) }
	}
	when := func(read func(messageRowSummary) bool) func() bool {
		return func() bool { return read(summary()) }
	}
	unread := when(func(r messageRowSummary) bool { return r.unread })
	strong := s.When(unread, s.FontWeight(s.Bold))
	line := s.Of(s.SingleLine(true), s.Grow(1), s.MinWidth(0))
	caption := s.Of(s.FontSize(theme.Caption), s.TextColor(p.TextMuted))
	glyph := func(shown func() bool, icon *ui.SVG, color s.Color) {
		ui.Show(shown, func() { ui.Icon(icon).Style(s.FontSize(theme.Caption), s.TextColor(color)) })
	}
	badge := func(shown func() bool, label string) {
		ui.Show(shown, func() { ui.Badge(label).Style(s.TextColor(p.TextMuted)) })
	}
	flag := func(status domainmail.FollowUpFlagStatus) func() bool {
		return when(func(r messageRowSummary) bool { return r.flagStatus == status })
	}

	ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.SpaceS)).Children(func() {
		ui.Box().Style(
			s.Width(unreadDotSize), s.Height(unreadDotSize), s.Radius(theme.RadiusPill), s.NoShrink(true),
			s.When(unread, s.Background(p.Primary)),
		)
		buildSenderAvatar(summary)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
			ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				ui.Text(field(func(r messageRowSummary) string { return r.senderName })).Style(line, strong)
				badge(when(func(r messageRowSummary) bool { return r.isDraft }), draftBadgeLabel)
				ui.Text(field(func(r messageRowSummary) string { return r.timeLabel })).
					Style(caption, s.SingleLine(true), s.NoShrink(true), strong, s.When(unread, s.TextColor(p.TextAccent)))
			})
			ui.Row().Style(s.Gap(theme.SpaceS), s.Align(s.Center)).Children(func() {
				ui.Text(field(func(r messageRowSummary) string { return r.subject })).Style(line, strong)
				glyph(when(func(r messageRowSummary) bool { return r.highImportance }), icons.Exclamation, p.Danger.Base)
				badge(when(func(r messageRowSummary) bool { return r.notOnDevice }), notOnDeviceText)
				glyph(when(func(r messageRowSummary) bool { return r.hasAttachments }), icons.Paperclip, p.TextMuted)
				glyph(flag(domainmail.FollowUpFlagged), icons.Flag, p.Warning.Base)
				glyph(flag(domainmail.FollowUpComplete), icons.Flag, p.Success.Base)
			})
			ui.Text(field(func(r messageRowSummary) string {
				if r.preview == "" {
					return " "
				}
				return r.preview
			})).Style(caption, s.SingleLine(true))
			v.buildRowCategories(func() []domainmail.CategoryName { return summary().categories })
		})
	})
}

// buildSenderAvatar draws the sender's initials on a tinted disc. The tint is
// one of the palette's four pairs, picked from the sender's address, so the same
// sender always has the same color.
func buildSenderAvatar(summary func() messageRowSummary) {
	p := theme.Of()
	tone := func() theme.AvatarTone { return p.Avatar[avatarToneIndex(summary().senderKey)] }
	size := theme.Length(theme.AvatarMedium)
	ui.Row().
		Style(
			s.Width(size), s.Height(size), s.NoShrink(true), s.Radius(theme.RadiusPill),
			s.Background(func() s.Color { return tone().Fill }), s.Align(s.Center), s.Justify(s.Center),
		).
		Children(func() {
			ui.Text(func() string { return senderInitials(summary().senderName) }).
				Style(s.SingleLine(true), s.FontWeight(s.Bold), s.FontSize(theme.Caption), s.TextColor(func() s.Color { return tone().Ink }))
		})
}

// avatarToneIndex picks one of the palette's avatar tones from key, the same
// one every time.
func avatarToneIndex(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(key)))
	return int(h.Sum32() % uint32(theme.AvatarToneCount))
}

// senderInitials is the first letter of the first and the last word of name,
// in capitals, or the first letter of a single word.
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
	// senderKey picks the avatar tone: the sender's address, or the name when
	// the message has none.
	senderKey         string
	senderFull        string
	subject           string
	dayLabel          string
	timeLabel         string
	unread            bool
	isDraft           bool
	flagStatus        domainmail.FollowUpFlagStatus
	hasAttachments    bool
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
	if dn, hasDN := mb.DisplayName().Get(); hasDN && strings.TrimSpace(dn) != "" {
		return strings.TrimSpace(dn)
	}
	return mb.Address()
}

func messageSenderFull(msg domainmail.Message) string {
	mb, ok := senderMailbox(msg)
	if !ok {
		return "Unknown sender"
	}
	if dn, hasDN := mb.DisplayName().Get(); hasDN && strings.TrimSpace(dn) != "" {
		return fmt.Sprintf("%s <%s>", strings.TrimSpace(dn), mb.Address())
	}
	return mb.Address()
}
