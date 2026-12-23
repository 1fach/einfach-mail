package mail

import (
	"fmt"
	"hash/fnv"
	"strings"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// unreadDotSize is the diameter of the unread dot at the start of a message row.
const unreadDotSize float32 = 8

func (v *View) buildMessageListPane(clock components.LocalClock, p theme.Palette) {
	// TODO(mygo 1.0): .Background(p.List) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("mail-message-list").
		Role(ui.RoleGroup).
		Label("Message list").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0), style.Background(p.List), style.BorderColor(p.Divider), style.BorderWidth(0, 1, 0, 0)).
		Children(func() {
			v.buildListHeader(p)
			v.buildSearchStatus(p)
			v.buildInboxTabs(p)
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch v.listState {
			case listLoading:
				ui.Column().Key("mail-list-loading").Style(style.Padding(theme.SpaceL)).Children(func() {
					ui.Row().Style(style.Gap(theme.SpaceS), style.Align(style.Center)).Role(ui.RoleStatus).Label("Loading messages…").Children(func() {
						ui.Spinner().Label("Loading messages…")
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Loading messages…").Style(style.TextColor(p.TextMuted))
					})
				})
			case listFailed:
				if v.selectedFolder == nil {
					return
				}
				msg := mailErrorMessage(v.listErr)
				if v.syncStatus == syncFailed && msg == mailErrorMessage(v.syncErr) {
					// The sync failure notice above already says this.
					return
				}
				ui.Column().Key("mail-list-error-wrap").Style(style.Padding(theme.SpaceM)).Children(func() {
					components.InfoBar(components.InfoBarSpec{
						ID:              "mail-list-error",
						Tone:            theme.ToneError,
						Message:         msg,
						Alert:           true,
						AccessibleLabel: msg,
						ActionLabel:     "Sync",
						OnAction:        v.Refresh,
					})
				})
			default:
				v.buildReadyMessageList(clock, p)
			}
		})
}

func (v *View) buildReadyMessageList(clock components.LocalClock, p theme.Palette) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if v.selectedFolder == nil {
		ui.Column().Key("mail-list-empty-folders").Style(style.Padding(theme.SpaceL)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("No visible mail folders were found.").Style(style.TextColor(p.TextMuted))
		})
		return
	}
	messages := v.listMessages()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(messages) == 0 {
		notice := "No messages in this folder."
		if v.search.shown {
			notice = searchNoMatches
		}
		if v.showingInboxTabs() {
			v.buildEmptyInboxTab(p)
			return
		}
		ui.Column().Key("mail-list-empty").Style(style.Padding(theme.SpaceL)).Children(func() {
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(notice).Style(style.TextColor(p.TextMuted))
		})
		return
	}

	selectedID, hasSelected := v.selectedMessageID()
	selectedIdx := components.NoSelection
	if hasSelected {
		for i, m := range messages {
			if m.ID() == selectedID {
				selectedIdx = i
				break
			}
		}
	}

	ui.ScrollView().Key("mail-message-scroll").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Key("mail-message-list-inner").Style(style.Padding(theme.SpaceXS)).Children(func() {
			components.ListBox(components.ListBoxSpec{
				ID:    "cached-message-list",
				Label: "Messages",
				OnNavigate: func(move components.ListNavigation) {
					v.navigateMessageList(move, selectedIdx)
				},
			}, func() {
				var lastDay *components.Date
				for i, msg := range messages {
					localTime := clock.In(msg.Metadata().ReceivedAt())
					msgDate := components.DateOf(localTime)
					if lastDay == nil || *lastDay != msgDate {
						d := msgDate
						lastDay = &d
						components.GroupHeader(

							"message-day-header-"+msg.ID().Value(),
							clock.DayLabel(msgDate),
						)
					}
					v.buildMessageRow(msg, i, len(messages), selectedIdx, clock, p)
				}
			})
			v.buildSearchMoreRow()
		})
	})
}

func (v *View) navigateMessageList(move components.ListNavigation, selectedIdx int) {
	if v.inlineComposerOpen() {
		return
	}
	if v.messageUpdateInProgress() {
		return
	}
	messages := v.listMessages()
	target, ok := move.Target(selectedIdx, len(messages))
	if !ok {
		return
	}
	msg := messages[target]
	v.messageFocus.Focus(msg.ID())
	if cur, hasCur := v.selectedMessageID(); hasCur && cur == msg.ID() {
		return
	}
	v.openMessage(msg.ID())
}

func (v *View) buildMessageRow(

	msg domainmail.Message,
	index int,
	count int,
	selectedIdx int,
	clock components.LocalClock,
	p theme.Palette,
) {
	id := msg.ID()
	summary := summarizeMessageRow(msg, clock)
	if v.search.uncached[id] {
		summary.notOnDevice = true
		summary.accessibleDetails += ". " + notOnDeviceText
	}
	selected := index == selectedIdx
	tabStop := selected || (selectedIdx == components.NoSelection && index == 0)
	updatePending := v.messageUpdateInProgress()
	// An open inline composer holds the reading pane, so a row does not open.
	composerOpen := v.inlineComposerOpen()
	label := summary.accessibleLabel
	if updatePending {
		label += ", mail action pending"
	}

	var expectedFolder domainmail.FolderReference
	if v.selectedFolder != nil {
		expectedFolder = *v.selectedFolder
	}

	opt := components.ListOption(components.ListOptionSpec{
		ID:       id.Value(),
		Label:    label,
		Index:    index,
		Count:    count,
		Selected: selected,
		TabStop:  tabStop,
		Focus:    v.messageFocus.Handle(id),
		OnActivate: func() {
			if updatePending || composerOpen || v.selectedFolder == nil || *v.selectedFolder != expectedFolder {
				return
			}
			v.messageFocus.Focus(id)
			v.compactPane = compactPaneReader
			v.openMessage(id)
		},
	}, func() {
		v.buildMessageRowBody(summary, p)
	})
	opt.Description(summary.accessibleDetails)
	if !v.mailCaps().IsReadOnly() && !composerOpen {
		// The menu's commands act on the open message, so the menu opening on a
		// row picks that row first. (A menu takes the right-click, so the row's
		// own RightClicked never reports it.)
		opt.PopoverMenu(func(m *ui.Menu) {
			if !updatePending {
				v.openMessageForRowMenu(id, expectedFolder)
			}
			v.buildMessageRowMenu(m, id.Value())
		}, components.GlassMenuOptions())
	}
}

// openMessageForRowMenu opens the message of a row whose menu is opening, unless
// it is the message already open or loading, or the folder changed under the
// row. The menu builder runs on every pass while the menu shows, so this takes
// no focus, which would steal it from the menu and redraw without end, and it
// stays on the list in a compact window, because the reader would replace the
// list and drop the menu with it.
func (v *View) openMessageForRowMenu(id domainshared.MessageID, expectedFolder domainmail.FolderReference) {
	if v.selectedFolder == nil || *v.selectedFolder != expectedFolder {
		return
	}
	if current, ok := v.selectedMessageID(); ok && current == id {
		return
	}
	v.openMessage(id)
}

func (v *View) buildMessageRowBody(s messageRowSummary, p theme.Palette) {
	timeColor := p.TextMuted
	if s.unread {
		timeColor = p.TextAccent
	}
	ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(theme.SpaceS)).Children(func() {
		if s.unread {
			// TODO(mygo 1.0): .Background(p.Primary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Box().Style(style.Width(unreadDotSize), style.Height(unreadDotSize), style.Radius(theme.RadiusPill), style.Background(p.Primary), style.NoShrink(true))
		} else {
			ui.Box().Style(style.Width(unreadDotSize), style.Height(unreadDotSize), style.NoShrink(true))
		}
		buildSenderAvatar(p, s)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(theme.SpaceXXS)).Children(func() {
			ui.Row().Style(style.Gap(theme.SpaceS), style.Align(style.Center)).Children(func() {
				senderText := ui.Text(s.senderName).Style(style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if s.unread {
					// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
					senderText.Bold()
				}
				if s.isDraft {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Badge(draftBadgeLabel).Style(style.TextColor(p.TextMuted))
				}
				// TODO(mygo 1.0): .TextColor(timeColor) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				timeText := ui.Text(s.timeLabel).Style(style.FontSize(theme.Caption()), style.TextColor(timeColor), style.SingleLine(true), style.NoShrink(true))
				if s.unread {
					// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
					timeText.Bold()
				}
			})
			ui.Row().Style(style.Gap(theme.SpaceS), style.Align(style.Center)).Children(func() {
				subjText := ui.Text(s.subject).Style(style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				if s.unread {
					// TODO(mygo 1.0): .Bold is an attribute now: put s.FontWeight(s.Bold) in the element's Style, given a signal or a function of the state
					subjText.Bold()
				}
				if s.highImportance {
					// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icons.Exclamation).Style(style.FontSize(theme.Caption()), style.TextColor(p.Danger.Base))
				}
				if s.notOnDevice {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Badge(notOnDeviceText).Style(style.TextColor(p.TextMuted))
				}
				if s.hasAttachments {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icons.Paperclip).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
				switch s.flagStatus {
				case domainmail.FollowUpFlagged:
					// TODO(mygo 1.0): .TextColor(p.Warning.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icons.Flag).Style(style.FontSize(theme.Caption()), style.TextColor(p.Warning.Base))
				case domainmail.FollowUpComplete:
					// TODO(mygo 1.0): .TextColor(p.Success.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Icon(icons.Flag).Style(style.FontSize(theme.Caption()), style.TextColor(p.Success.Base))
				}
			})
			preview := s.preview
			if preview == "" {
				preview = " "
			}
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(preview).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted), style.SingleLine(true))
			v.buildRowCategories(p, s.categories)
		})
	})
}

// buildSenderAvatar draws the sender's initials on a tinted disc. The tint is
// one of the palette's four pairs, picked from the sender's address, so the same
// sender always has the same color.
func buildSenderAvatar(p theme.Palette, s messageRowSummary) {
	tone := p.Avatar[avatarToneIndex(s.senderKey)]
	size := theme.Scaled(theme.AvatarMedium)
	// TODO(mygo 1.0): .Background(tone.Fill) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().
		Style(style.Width(size), style.Height(size), style.NoShrink(true), style.Radius(theme.RadiusPill), style.Background(tone.Fill), style.Align(style.Center), style.Justify(style.Center)).
		Children(func() {
			// TODO(mygo 1.0): .TextColor(tone.Ink) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(senderInitials(s.senderName)).
				Style(style.SingleLine(true), style.FontWeight(style.Bold), style.FontSize(theme.Caption()), style.TextColor(tone.Ink))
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
