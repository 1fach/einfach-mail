package mail

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

// messageAvatarSize is the size of a message row's sender avatar at the usual
// text size. Its initials are text, so it grows with the desktop's text size.
const messageAvatarSize float32 = 28

func (v *View) buildMessageListPane(c *ui.Context, clock components.LocalClock, p theme.Palette) {
	ui.Column(c.Key("mail-message-list")).
		Role(ui.RoleGroup).
		Label("Message list").
		Fill().
		MinWidth(0).
		MinHeight(0).
		BorderWidth(0, 1, 0, 0).
		BorderColor(p.Divider).
		Children(func() {
			v.buildSearchHeader(c, p)
			v.buildInboxTabs(c, p)
			switch v.listState {
			case listLoading:
				ui.Column(c.Key("mail-list-loading")).Padding(theme.SpaceL).Children(func() {
					ui.Row(c).Gap(theme.SpaceS).AlignItems(ui.Center).Role(ui.RoleStatus).Label("Loading messages…").Children(func() {
						ui.Spinner(c).Label("Loading messages…")
						ui.Text(c, "Loading messages…").TextColor(p.TextMuted)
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
				ui.Column(c.Key("mail-list-error-wrap")).Padding(theme.SpaceM).Children(func() {
					components.InfoBar(c, components.InfoBarSpec{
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
				v.buildReadyMessageList(c, clock, p)
			}
		})
}

func (v *View) buildReadyMessageList(c *ui.Context, clock components.LocalClock, p theme.Palette) {
	if v.selectedFolder == nil {
		ui.Column(c.Key("mail-list-empty-folders")).Padding(theme.SpaceL).Children(func() {
			ui.Text(c, "No visible mail folders were found.").TextColor(p.TextMuted)
		})
		return
	}
	messages := v.listMessages()
	if len(messages) == 0 {
		notice := "No messages in this folder."
		if v.search.shown {
			notice = searchNoMatches
		}
		if v.showingInboxTabs() {
			v.buildEmptyInboxTab(c, p)
			return
		}
		ui.Column(c.Key("mail-list-empty")).Padding(theme.SpaceL).Children(func() {
			ui.Text(c, notice).TextColor(p.TextMuted)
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

	ui.Scroll(c.Key("mail-message-scroll")).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c.Key("mail-message-list-inner")).Padding(theme.SpaceXS).Children(func() {
			components.ListBox(c, components.ListBoxSpec{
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
							c,
							"message-day-header-"+msg.ID().Value(),
							clock.DayLabel(msgDate),
						)
					}
					v.buildMessageRow(c, msg, i, len(messages), selectedIdx, clock, p)
				}
			})
			v.buildSearchMoreRow(c)
		})
	})
}

func (v *View) navigateMessageList(move components.ListNavigation, selectedIdx int) {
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
	c *ui.Context,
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
	label := summary.accessibleLabel
	if updatePending {
		label += ", mail action pending"
	}

	var expectedFolder domainmail.FolderReference
	if v.selectedFolder != nil {
		expectedFolder = *v.selectedFolder
	}

	opt := components.ListOption(c, components.ListOptionSpec{
		ID:       id.Value(),
		Label:    label,
		Index:    index,
		Count:    count,
		Selected: selected,
		TabStop:  tabStop,
		Focus:    v.messageFocus.Handle(id),
		OnActivate: func() {
			if updatePending || v.selectedFolder == nil || *v.selectedFolder != expectedFolder {
				return
			}
			v.messageFocus.Focus(id)
			v.compactPane = compactPaneReader
			v.openMessage(id)
		},
	}, func() {
		v.buildMessageRowBody(c, summary, p)
	})
	opt.Description(summary.accessibleDetails)
}

func (v *View) buildMessageRowBody(c *ui.Context, s messageRowSummary, p theme.Palette) {
	timeColor := p.TextMuted
	if s.unread {
		timeColor = p.Primary
	}
	ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.SpaceS).Children(func() {
		if s.unread {
			ui.Box(c).Size(8, 8).Radius(theme.RadiusPill).Background(p.Primary).Shrink(0)
		} else {
			ui.Box(c).Size(8, 8).Shrink(0)
		}
		avatar := theme.Scaled(c, messageAvatarSize)
		ui.Avatar(c, s.senderName, nil).Size(avatar, avatar)
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.SpaceXXS).Children(func() {
			ui.Row(c).Gap(theme.SpaceS).AlignItems(ui.Center).Children(func() {
				senderText := ui.Text(c, s.senderName).SingleLine().Grow(1).MinWidth(0)
				if s.unread {
					senderText.Bold()
				}
				if s.unread {
					ui.Badge(c, "Unread").Background(p.Primary).TextColor(p.OnPrimary)
				}
				if s.isDraft {
					ui.Badge(c, draftBadgeLabel).TextColor(p.TextMuted)
				}
				timeText := ui.Text(c, s.timeLabel).FontSize(theme.Caption(c)).TextColor(timeColor).SingleLine().Shrink(0)
				if s.unread {
					timeText.Bold()
				}
			})
			ui.Row(c).Gap(theme.SpaceS).AlignItems(ui.Center).Children(func() {
				subjText := ui.Text(c, s.subject).SingleLine().Grow(1).MinWidth(0)
				if s.unread {
					subjText.Bold()
				}
				if s.highImportance {
					ui.Icon(c, icons.Exclamation).FontSize(theme.Caption(c)).TextColor(p.Danger.Base)
				}
				if s.notOnDevice {
					ui.Badge(c, notOnDeviceText).TextColor(p.TextMuted)
				}
				if s.hasAttachments {
					ui.Icon(c, icons.Paperclip).FontSize(theme.Caption(c)).TextColor(p.TextMuted)
				}
				switch s.flagStatus {
				case domainmail.FollowUpFlagged:
					ui.Icon(c, icons.Flag).FontSize(theme.Caption(c)).TextColor(p.Warning.Base)
				case domainmail.FollowUpComplete:
					ui.Icon(c, icons.Flag).FontSize(theme.Caption(c)).TextColor(p.Success.Base)
				}
			})
			v.buildRowCategories(c, p, s.categories)
			if s.preview != "" {
				ui.Text(c, s.preview).FontSize(theme.Caption(c)).TextColor(p.TextMuted).SingleLine()
			} else {
				ui.Text(c, " ").FontSize(theme.Caption(c)).TextColor(p.TextMuted).SingleLine()
			}
		})
	})
}

type messageRowSummary struct {
	senderName        string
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
