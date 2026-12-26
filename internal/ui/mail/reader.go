package mail

import (
	"errors"
	"fmt"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

var paneStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))

var (
	mutedText    = s.TextColor(theme.Of().TextMuted)
	mutedCaption = s.Of(s.FontSize(theme.Caption), mutedText)
)

type paneLayout int

const (
	layoutSplit paneLayout = iota
	layoutComposer
	layoutList
	layoutReader
)

// BuildContent follows mode, because the navigation takes some of the width.
func (v *View) BuildContent(mode func() components.NavigationMode) {
	v.attach()
	v.buildToasts()
	clock := v.viewClock()
	size := ui.Current().Size()
	layout := func() paneLayout {
		contentWidth := size.Get().Width - mode().Width()
		switch {
		case contentWidth >= v.listWidth.Get()+messageReaderMinWidth+splitHandleReserve:
			return layoutSplit
		case v.inlineComposerOpen():
			return layoutComposer
		case v.compactPane == compactPaneList:
			return layoutList
		default:
			return layoutReader
		}
	}

	ui.Column().Key("mail-content").Style(paneStyle).Children(func() {
		ui.Column().Key("mail-panes-host").Style(s.Grow(1), s.MinWidth(0), s.MinHeight(0)).Children(func() {
			switchOn(v, layout, func(layout paneLayout) { v.buildPanes(layout, clock) })
		})
	})

	v.buildMarkFolderReadAlert()
	v.buildMessagePickerModal(v.mainReader)
	v.buildCategoryPickerModal(v.mainReader)
	v.buildPermanentDeleteDialog(v.mainReader)
	v.buildEmptyDeletedDialog()
	v.buildOpenAttachmentConfirmDialog(v.mainReader)
	v.buildAttachmentViewer(v.mainReader, v.opts.ModalTitleBar, v.opts.ModalShortcuts)
	v.buildFolderDialogs()
	// A popped-out composer shows its dialogs in its own window.
	v.show(func() bool { return v.composerWindow == nil }, v.buildComposerDialogs)
}

func (v *View) folderReadUnavailableReason() string {
	if v.folderWriteSyncReq {
		return "Sync this folder before marking its messages as read."
	}
	if v.messageUpdateInProgress() {
		return updateInProgressReason
	}
	return "Complete a successful mail sync before marking messages as read."
}

func (v *View) buildTopFeedbackBanners(clock func() components.LocalClock) {
	const pendingDraftID = "mail-pending-draft-banner"
	notices := []func() (components.InfoBarSpec, bool){
		v.draftNoticeBar,
		v.folderReadNotice,
		v.emptyDeletedFeedback,
		v.emptyFolderFeedback,
		func() (components.InfoBarSpec, bool) { return v.categoriesNoticeBar("mail-categories-notice") },
		v.folderFeedbackNotice,
	}
	syncFailure := func() (components.InfoBarSpec, bool) { return v.syncFailureNotice(clock().Now()) }
	v.show(func() bool {
		if v.syncStatus == syncFailed || v.pendingSend != nil || v.pendingDraft != nil || v.recovery.offer != nil {
			return true
		}
		return slices.ContainsFunc(notices, func(notice func() (components.InfoBarSpec, bool)) bool {
			_, visible := notice()
			return visible
		})
	}, func() {
		ui.Column().Key("mail-top-feedback").Style(s.Padding(theme.SpaceS, theme.SpaceL, 0, theme.SpaceL), s.Gap(theme.SpaceXS)).Children(func() {
			v.notice(syncFailure)
			v.notice(v.pendingSendNotice)
			v.buildPendingDraftBanner(pendingDraftID)
			v.buildRecoveryOffer("mail-recovery-offer")
			for _, notice := range notices {
				v.notice(notice)
			}
		})
	})
}

func (v *View) pendingSendNotice() (components.InfoBarSpec, bool) {
	const message = "A previous mail send needs review before sending another message."
	spec := components.InfoBarSpec{
		ID:              "mail-pending-send-banner",
		Tone:            theme.ToneWarning,
		Message:         message,
		Alert:           true,
		AccessibleLabel: message,
	}
	if v.mailCaps().Supports(domainaccount.MailActionSend) {
		spec.ActionLabel = "Resolve send…"
		spec.OnAction = v.openNewComposer
	}
	return spec, v.pendingSend != nil
}

func (v *View) folderReadNotice() (components.InfoBarSpec, bool) {
	if v.folderRead.kind == writeIdle || v.selectedFolder == nil || v.folderRead.folder != *v.selectedFolder {
		return components.InfoBarSpec{}, false
	}
	tone := theme.ToneInfo
	if v.folderRead.isAlert {
		tone = theme.ToneError
	}
	spec := components.InfoBarSpec{
		ID:              "folder-read-feedback",
		Tone:            tone,
		Message:         v.folderRead.message,
		Alert:           v.folderRead.isAlert,
		AccessibleLabel: v.folderRead.message,
	}
	if errors.Is(v.folderRead.err, appshared.ErrAccessDenied) && v.canReviewMailWritePermission() {
		spec.Icon = icons.ShieldWarning
		spec.ActionLabel = "Review permissions…"
		spec.OnAction = v.requestMailWritePermission
	}
	return spec, true
}

func (v *View) folderFeedbackNotice() (components.InfoBarSpec, bool) {
	if v.folderFeedbackMsg == "" || v.folderCreate.open || v.folderRename.open || v.folderMove.open {
		return components.InfoBarSpec{}, false
	}
	tone := theme.ToneSuccess
	if v.folderFeedbackAlert {
		tone = theme.ToneError
	}
	spec := components.InfoBarSpec{
		ID:              "mail-folder-feedback",
		Tone:            tone,
		Message:         v.folderFeedbackMsg,
		Alert:           v.folderFeedbackAlert,
		AccessibleLabel: v.folderFeedbackMsg,
	}
	if v.folderFeedbackPerm {
		spec.Icon = icons.ShieldWarning
		spec.ActionLabel = "Review permissions…"
		spec.OnAction = v.requestMailWritePermission
	}
	return spec, true
}

func (v *View) buildPanes(layout paneLayout, clock func() components.LocalClock) {
	switch layout {
	case layoutSplit:
		ui.Split(v.listWidth, func() {
			v.buildMessageListPane(clock, false)
		}, func() {
			v.buildReadingSlot(clock, false)
		}).
			Limits(ui.SplitLimits{
				FirstMin:  messageListMinWidth,
				FirstMax:  messageListMaxWidth,
				SecondMin: messageReaderMinWidth,
			}).
			Reset(messageListDefaultWidth).
			// The list pane's own border is the line, in the colour of the
			// other panes' dividers. The split's line is a control's outline.
			Gap(0).
			Key("mail-split").
			Style(s.Width(s.Fill), s.Height(s.Fill))
	case layoutComposer:
		v.buildComposerSlot(clock, true)
	case layoutList:
		v.buildMessageListPane(clock, true)
	case layoutReader:
		v.buildCompactReader(clock)
	}
}

func (v *View) buildCompactReader(clock func() components.LocalClock) {
	back := v.act(v.returnToMessageList)
	reader := ui.Column().Key("mail-compact-reader").Style(paneStyle)
	reader.OnShortcut(0, ui.KeyEscape, back)
	reader.Children(func() {
		v.buildReaderStrip(v.mainReader, func() {
			if v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle()
			}
			button := ui.Button("").Key("mail-reader-back").
				Label("Back to messages").
				Tooltip("Back to messages").
				OnClick(back).
				Style(s.Gap(theme.SpaceXS)).
				Children(func() {
					ui.Icon(icons.ChevronLeft).Style(s.FontSize(theme.Body))
					ui.Text("Back").Style(s.SingleLine(true))
				})
			v.backFocus.Bind(button)
		})
		v.buildReadingSlot(clock, true)
	})
}

type readingSlot int

const (
	slotReader readingSlot = iota
	slotComposer
	slotReaderPopped
	slotComposerPopped
)

func (v *View) readingSlot() readingSlot {
	switch {
	case v.inlineComposerOpen():
		return slotComposer
	case v.readerPoppedOut():
		return slotReaderPopped
	case v.composerPoppedOut():
		return slotComposerPopped
	default:
		return slotReader
	}
}

func (v *View) buildReadingSlot(clock func() components.LocalClock, compact bool) {
	switchOn(v, v.readingSlot, func(slot readingSlot) {
		switch slot {
		case slotComposer:
			v.buildComposerSlot(clock, compact)
		case slotReaderPopped:
			v.buildReadingPlaceholder(readerPoppedPlaceholder, clock)
		case slotComposerPopped:
			v.buildReadingPlaceholder(composerPoppedPlaceholder, clock)
		default:
			v.buildMessageReaderPane(v.mainReader, clock, compact)
		}
	})
}

const placeholderGlyphSize = 24

const (
	readerPoppedPlaceholder   = "Open in its own window"
	composerPoppedPlaceholder = "Draft open in its own window"
)

// buildComposerSlot keeps the feedback banners above the inline composer, which
// builds its own layout.
func (v *View) buildComposerSlot(clock func() components.LocalClock, compact bool) {
	ui.Column().Key("mail-composer-slot").Style(paneStyle).Children(func() {
		v.buildTopFeedbackBanners(clock)
		v.buildComposerPane(compact)
	})
}

func (v *View) buildReadingPlaceholder(text string, clock func() components.LocalClock) {
	ui.Column().Key("mail-reader-placeholder").
		Role(ui.RoleGroup).
		Label("Message reader").
		Style(paneStyle, s.Background(theme.Of().Card)).
		Children(func() {
			v.buildTopFeedbackBanners(clock)
			// A write whose outcome is unknown blocks the folder, whichever window
			// started it, so its notices stay where the message was.
			v.notice(v.writeRecoveryNotice)
			v.notice(v.folderReconciliationNotice)
			ui.Column().Key("mail-reader-placeholder-text").Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceS), s.MinWidth(0), s.MinHeight(0), s.Padding(theme.SpaceL)).Children(func() {
				ui.Icon(icons.PopOut).Style(s.FontSize(theme.Length(placeholderGlyphSize)), s.TextColor(theme.Of().TextSubtle))
				ui.Text(text).Style(mutedText)
			})
		})
}

func (v *View) returnToMessageList() {
	v.compactPane = compactPaneList
	v.mainReader.forgetLinks()
	if id, ok := v.mainReader.selectedMessageID(); ok {
		v.focusMessage(id)
		return
	}
	v.listFocus.Focus()
}

// readerContent is what the reader shows: another message, or another stage of
// the same one, builds the pane anew.
type readerContent struct {
	kind messageDetailKind
	id   domainshared.MessageID
}

func (v *View) buildMessageReaderPane(pane *readerPane, clock func() components.LocalClock, compact bool) {
	content := func() readerContent {
		id, _ := pane.selectedMessageID()
		return readerContent{kind: pane.detail.kind, id: id}
	}
	ui.Column().Key("mail-reader").
		Role(ui.RoleGroup).
		Label("Message reader").
		Style(paneStyle, s.Background(theme.Of().Card)).
		Children(func() {
			switchOn(v, content, func(content readerContent) {
				if content.kind == detailOpened {
					v.buildOpenedMessage(pane, clock, compact)
					return
				}
				// An opened message puts them under its command strip.
				v.buildTopFeedbackBanners(clock)
				switch content.kind {
				case detailEmpty:
					v.buildEmptyReader()
				case detailLoading:
					buildLoadingReader()
				case detailFailed:
					v.buildFailedReader(pane)
				case detailClassificationCompleted:
					v.buildClassificationCompleted(pane)
				}
			})
			v.buildLinkStatusPill(pane)
		})
}

func buildLoadingReader() {
	const loading = "Loading message…"
	ui.Column().Key("mail-reader-loading").
		Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center)).
		Role(ui.RoleStatus).Label(loading).
		Children(func() { components.InlineLoading(loading) })
}

func (v *View) buildFailedReader(pane *readerPane) {
	msg := mailErrorMessage(pane.detail.err)
	ui.Column().Key("mail-reader-failed").Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceM)).Children(func() {
		components.InfoBar(components.Fixed(components.InfoBarSpec{
			ID:              "mail-message-error",
			Tone:            theme.ToneError,
			Message:         msg,
			Alert:           true,
			AccessibleLabel: msg,
		}))
		v.notice(v.writeRecoveryNotice)
	})
}

// The reading card's padding and the gap between its layers, from the design.
// Its bottom padding, readerBodyBottom, lives inside the body, so that a body
// which scrolls runs to the pane's edge.
const (
	readerCardTop  = 16
	readerCardSide = 40
	readerCardGap  = 20
)

// buildOpenedMessage stacks the feedback banners, the header, a rule, the HTML
// notice, the attachments and the body. The body takes the rest of the height,
// whether it scrolls or is a web view.
func (v *View) buildOpenedMessage(pane *readerPane, clock func() components.LocalClock, compact bool) {
	if !compact {
		v.buildReaderStrip(pane, nil)
	}
	v.buildTopFeedbackBanners(clock)
	opened := pane.detail.opened
	ui.Column().Key("mail-opened-card").
		Style(
			s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Gap(readerCardGap),
			s.Padding(readerCardTop, readerCardSide, 0, readerCardSide),
		).
		Children(func() {
			v.buildNotOnDeviceNotice(opened.Message().ID())
			v.buildOpenedMessageHeader(pane, opened, clock)
			ui.Box().Key("mail-header-rule").Style(s.Width(s.Fill), s.Height(1), s.NoShrink(true), s.Background(theme.Of().Divider))
			if sanitized, ok := opened.Body().HTML(); ok && opened.Body().Kind() == appmail.DisplaySanitizedHTML {
				v.buildHTMLTools(pane, sanitized)
			}
			v.buildMessageAttachmentsStrip(pane)
			v.buildMessageBody(pane, opened.Body())
		})
}

// buildLinkStatusPill never shows while the Links menu is open, whose rows
// already name each destination, nor while a status toast is up, which would
// fight it for the corner.
func (v *View) buildLinkStatusPill(pane *readerPane) {
	preview := func() (components.LinkPreview, bool) {
		if v.linkPillSuppressed(pane) {
			return components.LinkPreview{}, false
		}
		return components.FormatLinkPreview(pane.previewedLink())
	}
	v.show(func() bool { _, ok := preview(); return ok }, func() {
		components.LinkStatusPill("mail-link-status", live(v, func() components.LinkPreview {
			link, _ := preview()
			return link
		}))
	})
}

func (v *View) linkPillSuppressed(pane *readerPane) bool {
	return pane.linksOpen.Get() || v.toastShowing
}

func (v *View) buildEmptyReader() {
	ui.Column().Key("mail-reader-empty").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Align(s.Center), s.Justify(s.Center), s.Padding(theme.SpaceL), s.Gap(theme.SpaceM)).Children(func() {
		v.show(v.writeRecoveryNoticeVisible, func() {
			v.notice(v.writeRecoveryNotice)
		}, func() {
			v.notice(v.permanentDeleteNotice)
			ui.Text(live(v, func() string {
				if v.listState == listReady && v.selectedFolder != nil && len(v.messages) > 0 {
					return "Select a message to read it"
				}
				return "No message selected"
			})).Style(mutedText)
		})
	})
}

func (v *View) buildNotOnDeviceNotice(id domainshared.MessageID) {
	v.notice(func() (components.InfoBarSpec, bool) {
		return components.InfoBarSpec{
			ID:              "mail-not-on-device",
			Tone:            theme.ToneInfo,
			Message:         notOnDeviceReason,
			AccessibleLabel: notOnDeviceReason,
		}, !v.selectedMessageIsCached(id)
	})
}

const (
	readerSubjectGap  = 12
	readerSenderGap   = 12
	readerHeaderGap   = theme.SpaceL
	readerSubjectSize = theme.AvatarLarge
)

func (v *View) buildOpenedMessageHeader(pane *readerPane, opened appmail.OpenedMessage, clock func() components.LocalClock) {
	msg := opened.Message()
	msgID := msg.ID()

	ui.Column().Key("mail-opened-header").Style(s.Gap(readerHeaderGap)).Children(func() {
		v.buildReaderSubjectRow(pane, msg)
		v.buildReaderSenderRow(pane, opened, clock)
		v.buildWriteStatusBar(pane, "message-read-state-feedback", msgID, func() messageWriteStatus { return v.readStateFeedback })
		v.buildWriteStatusBar(pane, "message-follow-up-flag-feedback", msgID, func() messageWriteStatus { return v.flagFeedback })
		v.buildWriteStatusBar(pane, "message-classification-feedback", msgID, func() messageWriteStatus { return v.classificationFeedback })
		v.buildWriteStatusBar(pane, "message-categories-feedback", msgID, func() messageWriteStatus { return v.categoryFeedback })
		v.buildWriteStatusBar(pane, "message-junk-status-feedback", msgID, func() messageWriteStatus { return v.junkFeedback })
		v.buildWriteStatusBar(pane, "message-copy-feedback", msgID, func() messageWriteStatus { return v.copyFeedback })
		v.buildWriteStatusBar(pane, "message-move-feedback", msgID, func() messageWriteStatus { return v.moveFeedback })
		v.buildWriteStatusBar(pane, "message-well-known-feedback", msgID, func() messageWriteStatus { return v.wellKnownFeedback })
		v.buildWriteStatusBar(pane, "message-permanent-delete-feedback", msgID, func() messageWriteStatus { return v.permanentFeedback })
		// The viewer's overlay covers the header, so it shows the notice itself.
		v.failureNotice(pane, "message-failure", func(failure readerFailure) bool {
			return failure.viewer == nil && (!pane.viewer.open() || pane.viewer.window != nil)
		})
		v.notice(v.writeRecoveryNotice)
		v.notice(v.permanentDeleteNotice)
		v.notice(v.folderReconciliationNotice)
	})
}

// buildReaderSubjectRow sets the subject with the message's categories, and
// its draft and classification badges, beside it.
func (v *View) buildReaderSubjectRow(pane *readerPane, msg domainmail.Message) {
	meta, msgID := msg.Metadata(), msg.ID()
	subject := "(No subject)"
	if text, ok := meta.Subject().Get(); ok && text != "" {
		subject = text
	}
	ui.Row().Key("mail-subject-row").Style(s.Gap(readerSubjectGap), s.Align(s.Center), s.Wrap(true)).Children(func() {
		ui.Text(subject).
			Style(s.FontSize(theme.Title), s.FontWeight(s.Semibold), s.TextColor(theme.Of().Text), s.MinWidth(0)).
			Role(ui.RoleHeading).Level(3)
		v.buildReaderCategories(pane, msgID)
		v.buildInferenceClassificationBadge(msgID)
		if isDraft, _ := meta.IsDraft().Get(); isDraft {
			ui.Badge(draftBadgeLabel).Style(mutedText)
		}
	})
}

// buildReaderSenderRow shows who sent the message on the left and when it
// arrived on the right.
func (v *View) buildReaderSenderRow(pane *readerPane, opened appmail.OpenedMessage, clock func() components.LocalClock) {
	p := theme.Of()
	msg := opened.Message()
	meta := msg.Metadata()
	recipients := opened.Recipients()
	lines := recipientLinesOf(recipients)
	name := messageSenderName(msg)
	address := ""
	if mailbox, ok := senderMailbox(msg); ok && senderDisplayAddress(mailbox) != name {
		address = senderDisplayAddress(mailbox)
	}
	sender := ""
	if other, hasSender := meta.Origin().Sender().Get(); hasSender {
		from, hasFrom := meta.Origin().From().Get()
		if !hasFrom || other.Address() != from.Address() {
			sender = "Sender: " + senderDisplayAddress(other)
		}
	}
	// With lines under the name, the avatar and the time stay at the top of them.
	rowAlign := s.Center
	if len(lines) > 0 || recipients.Unlisted() > 0 {
		rowAlign = s.Start
	}
	ui.Row().Key("mail-sender-row").
		Style(s.Justify(s.SpaceBetween), s.Align(rowAlign), s.Gap(readerSenderGap), s.Wrap(true)).
		Children(func() {
			ui.Row().Style(s.Align(rowAlign), s.Gap(readerSenderGap), s.MinWidth(0), s.Grow(1)).Children(func() {
				components.Avatar(name, readerSubjectSize)
				ui.Column().Style(s.MinWidth(0), s.Grow(1), s.Gap(theme.SpaceXXS)).Children(func() {
					// The address goes under a name too long for both, so
					// neither is cut off the other.
					ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.SpaceS), s.Wrap(true), s.MinWidth(0)).Children(func() {
						ui.Text(name).Style(s.FontSize(theme.Body), s.FontWeight(s.Semibold), s.SingleLine(true), s.MinWidth(0))
						if address != "" {
							ui.Text(address).Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle), s.SingleLine(true), s.MinWidth(0))
						}
					})
					if sender != "" {
						ui.Text(sender).Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle), s.SingleLine(true))
					}
					v.buildRecipientLines(pane, lines, recipients.Unlisted())
				})
			})
			ui.Text(func() string { return clock().FormatInstant(meta.ReceivedAt()) }).
				Style(s.FontSize(theme.Label), s.TextColor(p.TextSubtle), s.SingleLine(true), s.NoShrink(true))
		})
}

// buildWriteStatusBar leaves out what a toast says.
func (v *View) buildWriteStatusBar(pane *readerPane, id string, msgID domainshared.MessageID, status func() messageWriteStatus) {
	v.notice(func() (components.InfoBarSpec, bool) {
		st := status()
		if st.kind == writeIdle || st.announced || st.messageID != msgID || st.message == "" || (st.reader != nil && st.reader != pane) {
			return components.InfoBarSpec{}, false
		}
		tone := theme.ToneInfo
		if st.kind == writeConfirmed {
			tone = theme.ToneSuccess
		} else if st.isAlert {
			tone = theme.ToneError
		}
		spec := components.InfoBarSpec{
			ID:              id,
			Tone:            tone,
			Message:         st.message,
			Alert:           st.isAlert,
			AccessibleLabel: st.message,
		}
		if st.allowPerm && v.canReviewMailWritePermission() {
			spec.Icon = icons.ShieldWarning
			spec.ActionLabel = "Review mail permissions…"
			spec.OnAction = v.requestMailWritePermission
		}
		return spec, true
	})
}

// writeRecoveryNoticeVisible hides the first-sync requirement while a sync runs
// or has failed, because the sync state already says it and offers the retry.
func (v *View) writeRecoveryNoticeVisible() bool {
	if v.writeRecovery == recoveryNone {
		return false
	}
	return v.writeRecovery != recoveryInitialSyncRequired || (!v.syncStatus.isActive() && v.syncStatus != syncFailed)
}

func (v *View) writeRecoveryNotice() (components.InfoBarSpec, bool) {
	msg := writeRecoveryMessage(v.writeRecovery)
	return components.InfoBarSpec{
		ID:              "mail-write-recovery",
		Tone:            theme.ToneWarning,
		Message:         msg,
		Alert:           true,
		AccessibleLabel: msg,
		ActionLabel:     "Sync mail",
		OnAction:        v.Refresh,
	}, v.writeRecoveryNoticeVisible() && msg != ""
}

// folderReconciliationNotice stays out of the way of a failed sync, which has
// its own notice above the panes.
func (v *View) folderReconciliationNotice() (components.InfoBarSpec, bool) {
	if v.selectedFolder == nil || !v.folderWriteSyncReq || v.syncStatus == syncFailed {
		return components.InfoBarSpec{}, false
	}
	msg := "A message change in this folder needs syncing."
	if actions := syncGatedActions(v.mailCaps()); actions != "" {
		msg += " Sync mail before " + actions + " again."
	} else {
		msg += " Sync mail to bring this folder up to date."
	}
	spec := components.InfoBarSpec{
		ID:              "read-state-reconciliation",
		Tone:            theme.ToneWarning,
		Message:         msg,
		Alert:           true,
		AccessibleLabel: msg,
	}
	v.addSyncAction(&spec)
	return spec, true
}

// disabledNotOnDevice disables every command, because each action is
// cache-backed, and writing around the cache is what read-only search results
// exist to avoid.
func disabledNotOnDevice(cmds []components.Command) []components.Command {
	for i := range cmds {
		cmds[i].Disabled = true
		cmds[i].Tooltip = notOnDeviceReason
	}
	return cmds
}

func (v *View) replyCommands(pane *readerPane, caps domainaccount.MailCapabilities) []components.Command {
	if pane.isDraft() {
		return v.draftCommands(pane, caps)
	}
	noPendingSend := v.pendingSendLoaded && v.pendingSend == nil && v.pendingSendErr == nil
	disabled := v.syncStatus.isActive() || v.messageUpdateInProgress() || !noPendingSend
	specs := []struct {
		action  domainaccount.MailAction
		id      string
		label   string
		icon    *ui.SVG
		onClick func()
	}{
		{domainaccount.MailActionReply, "message-reply", "Reply", icons.Reply, func() { v.openReplyComposer(pane) }},
		{domainaccount.MailActionReplyAll, "message-reply-all", "Reply all", icons.ReplyAll, func() { v.openReplyAllComposer(pane) }},
		{domainaccount.MailActionForward, "message-forward", "Forward", icons.Forward, func() { v.openForwardComposer(pane) }},
	}
	var cmds []components.Command
	for _, s := range specs {
		if !caps.Supports(s.action) {
			continue
		}
		cmds = append(cmds, components.Command{
			ID:       s.id,
			Label:    s.label,
			Icon:     s.icon,
			Disabled: disabled,
			OnClick:  s.onClick,
		})
	}
	return cmds
}

func (v *View) folderTransferCommands(
	pane *readerPane,
	msgID domainshared.MessageID,
	caps domainaccount.MailCapabilities,
) []components.Command {
	var cmds []components.Command
	if caps.Supports(domainaccount.MailActionCopy) {
		dests := v.copyDestinations()
		tooltip := "Copy to…"
		if len(dests) == 0 {
			tooltip = copyNoDestinationReason
		}
		label := "Copy to…"
		if v.copyFeedback.kind == writePending && v.copyFeedback.messageID == msgID {
			label = "Copying…"
		}
		cmds = append(cmds, components.Command{
			ID:       "message-copy",
			Label:    label,
			Icon:     icons.Copy,
			Tooltip:  tooltip,
			Disabled: !v.mailWriteAllowed(domainaccount.MailActionCopy) || len(dests) == 0,
			OnClick:  func() { v.openMessagePicker(pane, true) },
		})
	}
	if caps.Supports(domainaccount.MailActionMove) {
		if v.hasVisibleFolderKind(domainmail.FolderKindArchive) {
			label := "Archive"
			if v.wellKnownFeedback.kind == writePending && v.wellKnownFeedback.messageID == msgID && v.wellKnownFeedback.actionKind == "archive" {
				label = "Archiving…"
			}
			cmds = append(cmds, components.Command{
				ID:       "message-archive",
				Label:    label,
				Icon:     icons.Archive,
				Disabled: !v.mailWriteAllowed(domainaccount.MailActionMove),
				OnClick:  func() { v.startWellKnownMove(pane, domainmail.FolderKindArchive) },
			})
		}
		moveDests := v.moveDestinations()
		moveLabel := "Move to…"
		if v.moveFeedback.kind == writePending && v.moveFeedback.messageID == msgID {
			moveLabel = "Moving…"
		}
		cmds = append(cmds, components.Command{
			ID:       "message-move",
			Label:    moveLabel,
			Icon:     icons.FolderMove,
			Disabled: !v.mailWriteAllowed(domainaccount.MailActionMove) || len(moveDests) == 0,
			OnClick:  func() { v.openMessagePicker(pane, false) },
		})
	}
	if caps.Supports(domainaccount.MailActionDelete) {
		label := "Delete"
		if v.wellKnownFeedback.kind == writePending && v.wellKnownFeedback.messageID == msgID && v.wellKnownFeedback.actionKind == "delete" {
			label = "Deleting…"
		}
		cmds = append(cmds, components.Command{
			ID:       "message-delete",
			Label:    label,
			Icon:     icons.Trash,
			Disabled: !v.mailWriteAllowed(domainaccount.MailActionDelete),
			OnClick:  func() { v.startWellKnownMove(pane, domainmail.FolderKindDeletedItems) },
		})
	}
	cmds = append(cmds, v.permanentDeleteCommands(pane, msgID)...)
	return cmds
}

func (v *View) readStateCommand(pane *readerPane, msgID domainshared.MessageID) components.Command {
	current, ok := v.cachedReadState(msgID)
	label := "Mark as read"
	icon := icons.EnvelopeOpen
	if ok && current == domainmail.ReadStateRead {
		label = "Mark as unread"
		icon = icons.Envelope
	}
	if v.readStateFeedback.kind == writePending && v.readStateFeedback.messageID == msgID {
		label = "Updating…"
	}
	disabled := !ok || v.selectedFolder == nil || !v.canUpdateMessageIn(*v.selectedFolder, domainaccount.MailActionSetReadState)
	return components.Command{
		ID:        "message-read-state",
		Label:     label,
		Icon:      icon,
		Secondary: true,
		Disabled:  disabled,
		OnClick:   func() { v.toggleSelectedReadState(pane) },
	}
}

func (v *View) followUpFlagCommands(pane *readerPane, msgID domainshared.MessageID) []components.Command {
	status, _ := v.cachedFollowUpFlag(msgID)
	disabled := v.selectedFolder == nil || !v.canUpdateMessageIn(*v.selectedFolder, domainaccount.MailActionSetFollowUpFlagStatus)
	pending := v.flagFeedback.kind == writePending && v.flagFeedback.messageID == msgID

	switch status {
	case domainmail.FollowUpFlagged:
		completeLabel, clearLabel := "Complete flag", "Clear flag"
		if pending {
			completeLabel = "Updating…"
		}
		return []components.Command{
			{
				ID:        "message-follow-up-complete",
				Label:     completeLabel,
				Icon:      icons.Flag,
				Secondary: true,
				Disabled:  disabled,
				OnClick:   func() { v.updateSelectedFollowUpFlag(pane, domainmail.FollowUpComplete) },
			},
			{
				ID:        "message-follow-up-clear",
				Label:     clearLabel,
				Icon:      icons.Flag,
				Secondary: true,
				Disabled:  disabled,
				OnClick:   func() { v.updateSelectedFollowUpFlag(pane, domainmail.FollowUpNotFlagged) },
			},
		}
	case domainmail.FollowUpComplete:
		return []components.Command{
			{
				ID:        "message-follow-up-flag",
				Label:     "Flag",
				Icon:      icons.Flag,
				Secondary: true,
				Disabled:  disabled,
				OnClick:   func() { v.updateSelectedFollowUpFlag(pane, domainmail.FollowUpFlagged) },
			},
			{
				ID:        "message-follow-up-clear",
				Label:     "Clear flag",
				Icon:      icons.Flag,
				Secondary: true,
				Disabled:  disabled,
				OnClick:   func() { v.updateSelectedFollowUpFlag(pane, domainmail.FollowUpNotFlagged) },
			},
		}
	default:
		label := "Flag"
		if pending {
			label = "Updating…"
		}
		return []components.Command{
			{
				ID:        "message-follow-up-flag",
				Label:     label,
				Icon:      icons.Flag,
				Secondary: true,
				Disabled:  disabled,
				OnClick:   func() { v.updateSelectedFollowUpFlag(pane, domainmail.FollowUpFlagged) },
			},
		}
	}
}

func (v *View) junkStatusCommand(pane *readerPane, msgID domainshared.MessageID, status domainmail.JunkStatus) components.Command {
	label := "Mark as junk"
	pendingLabel := "Moving to Junk Email…"
	if status == domainmail.JunkStatusNotJunk {
		label = "Not junk"
		pendingLabel = "Moving to Inbox…"
	}
	if v.junkFeedback.kind == writePending && v.junkFeedback.messageID == msgID {
		label = pendingLabel
	}
	disabled := v.selectedFolder == nil || !v.canUpdateMessageIn(*v.selectedFolder, domainaccount.MailActionSetJunkStatus)
	return components.Command{
		ID:        "message-junk-status",
		Label:     label,
		Icon:      icons.ShieldWarning,
		Tooltip:   junkStatusExplanation(v.account.ProviderKind, status),
		Secondary: true,
		Disabled:  disabled,
		OnClick:   func() { v.updateSelectedJunkStatus(pane, status) },
	}
}

func (v *View) openMessage(id domainshared.MessageID) {
	if v.inlineComposerOpen() {
		return
	}
	if v.messageUpdateInProgress() || v.workflow == nil || v.selectedFolder == nil {
		return
	}
	hit, serverOnly := v.uncachedSearchHit(id)
	if !v.selectedMessageIsCached(id) && !serverOnly {
		return
	}
	folder := *v.selectedFolder
	v.openMessageGen++
	gen := v.openMessageGen
	v.mainReader.reset(messageDetailState{kind: detailLoading, messageID: id})

	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		var opened appmail.OpenedMessage
		var err error
		if serverOnly {
			opened, err = workflow.OpenSearchHit(ctx, hit)
		} else {
			opened, err = workflow.OpenMessage(ctx, folder, id)
		}
		v.postUI(func() {
			if gen != v.openMessageGen {
				return
			}
			if curID, ok := v.mainReader.selectedMessageID(); !ok || curID != id {
				return
			}
			if err != nil {
				v.mainReader.reset(messageDetailState{kind: detailFailed, messageID: id, err: err})
				return
			}
			state := messageDetailState{kind: detailOpened, messageID: id, opened: opened}
			if serverOnly {
				state.serverHit = &hit
			}
			v.mainReader.reset(state)
			v.loadOpenedMessageAttachments(v.mainReader)
		})
	}()
}

func appearanceForDark(dark bool) appmail.RichHTMLAppearance {
	if dark {
		return appmail.RichHTMLDark
	}
	return appmail.RichHTMLLight
}

// loadOpenedMessageHTML loads off the UI thread. A result for a message that is
// no longer shown, or that arrives after Show text, is released.
func (v *View) loadOpenedMessageHTML(pane *readerPane, dark bool) {
	if pane.detail.kind != detailOpened || v.selectedFolder == nil || v.workflow == nil ||
		!pane.canLoadHTML() || pane.detail.htmlState == htmlViewLoading {
		return
	}
	folder := v.readerFolder(pane)
	msgID := pane.detail.opened.Message().ID()
	serverHit := pane.detail.serverHit
	workflow := v.workflow
	renderer := pane.renderer
	ctx := v.rootCtx
	pane.openHTMLGen++
	gen := pane.openHTMLGen
	pane.detail.htmlState = htmlViewLoading
	pane.detail.htmlErr = ""

	isCurrent := func() bool {
		return !v.isClosed() && gen == pane.openHTMLGen && pane.detail.kind == detailOpened &&
			pane.detail.opened.Message().ID() == msgID
	}
	fail := func(message string) {
		v.postFor(pane, func() {
			if !isCurrent() {
				return
			}
			pane.detail.htmlState = htmlViewFailed
			pane.detail.htmlErr = message
		})
	}
	go func() {
		var res appmail.MessageHTMLForDisplay
		var err error
		if serverHit != nil {
			res, err = workflow.LoadSearchHitHTML(ctx, *serverHit)
		} else {
			res, err = workflow.LoadMessageHTML(ctx, folder, msgID)
		}
		if err != nil {
			fail("Could not load the HTML view.")
			return
		}
		if res.Kind() == appmail.RichHTMLTooLarge {
			fail("This HTML message is too large to render safely.")
			return
		}
		rich, ok := res.HTML()
		if !ok {
			fail("This message has no HTML view.")
			return
		}
		if err := renderer.LoadHTML(rich.Document(appearanceForDark(dark)), dark); err != nil {
			fail("HTML rendering failed on this system.")
			return
		}
		v.postFor(pane, func() {
			if !isCurrent() {
				pane.releaseStaleHTML()
				return
			}
			pane.detail.htmlState = htmlViewLoaded
			pane.detail.richHTML = &rich
			pane.detail.htmlDark = dark
			pane.detail.htmlErr = ""
			// The links of the text go with it, but the Links menu stays.
			pane.previewedLinks = nil
		})
	}()
}

func (v *View) syncOpenedHTMLTheme(pane *readerPane, dark bool) {
	pane.detail.htmlDark = dark
	doc := pane.detail.richHTML.Document(appearanceForDark(dark))
	renderer := pane.renderer
	pane.openHTMLGen++
	gen := pane.openHTMLGen
	go func() {
		err := renderer.LoadHTML(doc, dark)
		v.postFor(pane, func() {
			if v.isClosed() || gen != pane.openHTMLGen {
				pane.releaseStaleHTML()
				return
			}
			if err != nil {
				pane.showText()
				pane.detail.htmlState = htmlViewFailed
				pane.detail.htmlErr = "HTML rendering failed on this system."
			}
		})
	}()
}

func (v *View) toggleSelectedReadState(pane *readerPane) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetReadState) {
		return
	}
	msgID, ok := pane.selectedMessageID()
	if !ok {
		return
	}
	current, found := v.cachedReadState(msgID)
	if !found {
		return
	}
	requested := domainmail.ReadStateRead
	progressMsg := "Marking the message as read…"
	if current == domainmail.ReadStateRead {
		requested = domainmail.ReadStateUnread
		progressMsg = "Marking the message as unread…"
	}

	v.messageUpdateActive = true
	v.readStateFeedback = messageWriteStatus{
		kind:      writePending,
		messageID: msgID,
		message:   progressMsg,
	}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.SetMessageReadState(ctx, folder, msgID, requested)
		writeReq, reqErr := workflow.FolderWriteSyncRequired(ctx, folder)
		if reqErr != nil {
			writeReq = true
		}
		folders, _ := workflow.ListCachedFolders(ctx)
		v.postUI(func() {
			v.messageUpdateActive = false
			if folders != nil {
				v.folders = folders
			}
			if v.selectedFolder == nil || *v.selectedFolder != folder {
				v.readStateFeedback = messageWriteStatus{}
				return
			}
			v.folderWriteSyncReq = writeReq
			if err != nil {
				v.readStateFeedback = messageWriteStatus{
					kind:      writeFailed,
					messageID: msgID,
					message:   readStateFailureMessage(requested, err),
					isAlert:   true,
					allowPerm: errors.Is(err, appshared.ErrAccessDenied),
					persist:   persistentFailure(err),
				}
				keepWriteInWindow(&v.readStateFeedback, pane)
				return
			}
			v.patchCachedReadState(msgID, outcome.State)
			if outcome.CacheErr != nil {
				msg := "The mail server marked this message read. Sync mail to update the list."
				if outcome.State == domainmail.ReadStateUnread {
					msg = "The mail server marked this message unread. Sync mail to update the list."
				}
				v.readStateFeedback = messageWriteStatus{kind: writeConfirmedNeedsSync, messageID: msgID, message: msg}
				return
			}
			msg := "Marked read"
			if outcome.State == domainmail.ReadStateUnread {
				msg = "Marked unread"
			}
			v.readStateFeedback = messageWriteStatus{kind: writeConfirmed, messageID: msgID, message: msg}
		})
	}()
}

func (v *View) updateSelectedFollowUpFlag(pane *readerPane, requested domainmail.FollowUpFlagStatus) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetFollowUpFlagStatus) {
		return
	}
	msgID, ok := pane.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) {
		return
	}
	progress := "Flagging the message for follow-up…"
	switch requested {
	case domainmail.FollowUpNotFlagged:
		progress = "Clearing the follow-up flag…"
	case domainmail.FollowUpComplete:
		progress = "Marking follow-up complete…"
	}

	v.messageUpdateActive = true
	v.flagFeedback = messageWriteStatus{kind: writePending, messageID: msgID, message: progress}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.SetMessageFollowUpFlagStatus(ctx, folder, msgID, requested)
		writeReq, reqErr := workflow.FolderWriteSyncRequired(ctx, folder)
		if reqErr != nil {
			writeReq = true
		}
		v.postUI(func() {
			v.messageUpdateActive = false
			if v.selectedFolder == nil || *v.selectedFolder != folder {
				v.flagFeedback = messageWriteStatus{}
				return
			}
			v.folderWriteSyncReq = writeReq
			if err != nil {
				v.flagFeedback = messageWriteStatus{
					kind:      writeFailed,
					messageID: msgID,
					message:   followUpFlagFailureMessage(requested, err),
					isAlert:   true,
					allowPerm: errors.Is(err, appshared.ErrAccessDenied),
					persist:   persistentFailure(err),
				}
				keepWriteInWindow(&v.flagFeedback, pane)
				return
			}
			v.patchCachedFollowUpFlag(msgID, outcome.Status)
			confirmedMsg, cacheSyncMsg := followUpFlagOutcomeMessages(outcome.Status)
			if outcome.CacheErr != nil {
				v.flagFeedback = messageWriteStatus{kind: writeConfirmedNeedsSync, messageID: msgID, message: cacheSyncMsg}
				return
			}
			v.flagFeedback = messageWriteStatus{kind: writeConfirmed, messageID: msgID, message: confirmedMsg}
		})
	}()
}

func followUpFlagOutcomeMessages(status domainmail.FollowUpFlagStatus) (string, string) {
	switch status {
	case domainmail.FollowUpNotFlagged:
		return "Follow-up flag cleared", "The mail server cleared the follow-up flag. Sync this folder to update the list."
	case domainmail.FollowUpComplete:
		return "Follow-up marked complete", "The mail server marked follow-up complete. Sync this folder to update the list."
	default:
		return "Flagged for follow-up", "The mail server flagged this message. Sync this folder to update the list."
	}
}

func (v *View) updateSelectedJunkStatus(pane *readerPane, requested domainmail.JunkStatus) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetJunkStatus) {
		return
	}
	msgID, ok := pane.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) {
		return
	}
	progress := "Moving message to Junk Email…"
	destLabel := "Junk Email"
	if requested == domainmail.JunkStatusNotJunk {
		progress = "Moving message to Inbox…"
		destLabel = "Inbox"
	}

	v.messageUpdateActive = true
	v.junkFeedback = messageWriteStatus{kind: writePending, messageID: msgID, message: progress}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.SetJunkStatus(ctx, folder, msgID, requested)
		folders, _ := workflow.ListCachedFolders(ctx)
		v.postUI(func() {
			v.messageUpdateActive = false
			if folders != nil {
				v.folders = folders
			}
			if v.selectedFolder == nil || *v.selectedFolder != folder {
				v.junkFeedback = messageWriteStatus{}
				return
			}
			if err != nil {
				if errors.Is(err, appmail.ErrMoveOutcomeUnknown) {
					v.clearDetailOf(msgID)
					v.junkFeedback = messageWriteStatus{}
					v.writeRecovery = recoveryMoveOutcomeUnknown
					return
				}
				v.junkFeedback = messageWriteStatus{
					kind:      writeFailed,
					messageID: msgID,
					message:   junkStatusFailureMessage(requested, err),
					isAlert:   true,
					allowPerm: errors.Is(err, appshared.ErrAccessDenied),
					persist:   persistentFailure(err),
				}
				keepWriteInWindow(&v.junkFeedback, pane)
				return
			}
			if outcome.Cache == appmail.ConfirmedNeedsSync {
				v.requireMoveRecovery(msgID, recoveryMoveCacheNeedsSync)
				return
			}
			v.removeMessageFromList(msgID)
			v.junkFeedback = messageWriteStatus{}
			v.clearDetailOf(msgID)
			v.notifyMoved(destLabel, outcome.Destination)
		})
	}()
}

func (v *View) startWellKnownMove(pane *readerPane, kind domainmail.FolderKind) {
	if v.selectedFolder == nil || v.workflow == nil {
		return
	}
	if kind == domainmail.FolderKindArchive && !v.hasVisibleFolderKind(domainmail.FolderKindArchive) {
		return
	}
	action := domainaccount.MailActionForMoveTo(domainshared.Some(kind))
	if !v.mailWriteAllowed(action) {
		return
	}
	msgID, ok := pane.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) {
		return
	}
	folder := *v.selectedFolder
	actionKind, progress := "move", "Moving message…"
	if kind == domainmail.FolderKindArchive {
		actionKind, progress = "archive", "Moving message to Archive…"
	} else if kind == domainmail.FolderKindDeletedItems {
		actionKind, progress = "delete", "Moving message to Deleted Items…"
	}

	v.messageUpdateActive = true
	v.wellKnownFeedback = messageWriteStatus{
		kind:       writePending,
		messageID:  msgID,
		message:    progress,
		actionKind: actionKind,
	}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.MoveMessageToWellKnownFolder(ctx, folder, msgID, kind)
		folders, _ := workflow.ListCachedFolders(ctx)
		v.postUI(func() {
			v.messageUpdateActive = false
			if folders != nil {
				v.folders = folders
			}
			if err != nil {
				if errors.Is(err, appmail.ErrMoveOutcomeUnknown) {
					v.wellKnownFeedback = messageWriteStatus{}
					v.writeRecovery = recoveryMoveOutcomeUnknown
					return
				}
				v.wellKnownFeedback = messageWriteStatus{
					kind:       writeFailed,
					messageID:  msgID,
					message:    mailErrorMessage(err),
					isAlert:    true,
					allowPerm:  errors.Is(err, appshared.ErrAccessDenied),
					persist:    persistentFailure(err),
					actionKind: actionKind,
				}
				keepWriteInWindow(&v.wellKnownFeedback, pane)
				return
			}
			if outcome.Cache == appmail.ConfirmedNeedsSync {
				v.requireMoveRecovery(msgID, recoveryMoveCacheNeedsSync)
				return
			}
			v.removeMessageFromList(msgID)
			v.wellKnownFeedback = messageWriteStatus{}
			v.clearDetailOf(msgID)
			switch kind {
			case domainmail.FolderKindDeletedItems:
				v.notify(components.StatusToastSpec{Kind: components.StatusSuccess, Message: "Moved to Deleted Items."})
			case domainmail.FolderKindArchive:
				v.notifyMoved("Archive", outcome.Destination)
			default:
				v.notifyMoved("that folder", outcome.Destination)
			}
		})
	}()
}

func (v *View) openMessagePicker(pane *readerPane, isCopy bool) {
	if v.messageDialogOpen() {
		return
	}
	if v.selectedFolder == nil {
		return
	}
	msgID, ok := pane.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) {
		return
	}
	if isCopy && !v.mailWriteAllowed(domainaccount.MailActionCopy) {
		return
	}
	if !isCopy && !v.mailWriteAllowed(domainaccount.MailActionMove) {
		return
	}
	v.messagePicker = messagePickerDialogState{
		open:        true,
		isCopy:      isCopy,
		messageID:   msgID,
		source:      *v.selectedFolder,
		selectedIdx: 0,
	}
	v.dialogPane = pane
}

func (v *View) messagePickerDestinations() []folderDestination {
	if v.messagePicker.isCopy {
		return v.copyDestinations()
	}
	return v.moveDestinations()
}

func (v *View) submitMessagePicker(pane *readerPane) {
	dests, picker := v.messagePickerDestinations(), v.messagePicker
	if !picker.open || picker.selectedIdx < 0 || picker.selectedIdx >= len(dests) {
		return
	}
	v.messagePicker.open = false
	chosen := dests[picker.selectedIdx]
	if picker.isCopy {
		v.executeMessageCopy(pane, picker.source, picker.messageID, chosen)
	} else {
		v.executeMessageMove(pane, picker.source, picker.messageID, chosen)
	}
}

func (v *View) buildMessagePickerModal(pane *readerPane) {
	closePicker := func() { v.messagePicker.open = false }
	v.dialog("mail-message-picker-modal", func() bool { return v.messagePicker.open && v.dialogPane == pane }, closePicker, func() {
		title, actionLabel := "Move message to", "Move"
		if v.messagePicker.isCopy {
			title, actionLabel = "Copy message to", "Copy"
		}
		components.DialogHeading(title)
		v.show(func() bool { return len(v.messagePickerDestinations()) == 0 }, func() {
			components.InfoBar(components.Fixed(components.InfoBarSpec{
				ID:      "mail-message-picker-empty",
				Tone:    theme.ToneWarning,
				Message: "No destination folders available.",
			}))
		}, func() {
			v.buildDestinationList(destinationList{
				id:       "mail-message-picker-list",
				label:    title,
				options:  v.messagePickerDestinations,
				selected: func() int { return v.messagePicker.selectedIdx },
				choose:   func(i int) { v.messagePicker.selectedIdx = i },
				focus:    func() *components.FocusGroup[domainshared.FolderID] { return &v.messagePicker.focus },
			})
		})
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("mail-message-picker-cancel").OnClick(v.act(closePicker))
			components.DialogPrimaryButton(actionLabel).Key("mail-message-picker-submit").
				Disabled(live(v, func() bool {
					i := v.messagePicker.selectedIdx
					return i < 0 || i >= len(v.messagePickerDestinations())
				})).
				OnClick(v.act(func() { v.submitMessagePicker(pane) }))
		})
	})
}

func (v *View) executeMessageMove(
	pane *readerPane,
	source domainmail.FolderReference,
	msgID domainshared.MessageID,
	dest folderDestination,
) {
	if v.workflow == nil || v.selectedFolder == nil || *v.selectedFolder != source || source == dest.ref {
		return
	}
	if !v.mailWriteAllowed(v.moveDestinationAction(dest.ref)) {
		return
	}
	v.messageUpdateActive = true
	v.moveFeedback = messageWriteStatus{
		kind:      writePending,
		messageID: msgID,
		message:   "Moving to " + dest.label + "…",
	}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.MoveMessage(ctx, source, msgID, dest.ref)
		folders, _ := workflow.ListCachedFolders(ctx)
		v.postUI(func() {
			v.messageUpdateActive = false
			if folders != nil {
				v.folders = folders
			}
			if err != nil {
				if errors.Is(err, appmail.ErrMoveOutcomeUnknown) {
					v.moveFeedback = messageWriteStatus{}
					v.writeRecovery = recoveryMoveOutcomeUnknown
					return
				}
				v.moveFeedback = messageWriteStatus{
					kind:      writeFailed,
					messageID: msgID,
					message:   mailErrorMessage(err),
					isAlert:   true,
					allowPerm: errors.Is(err, appshared.ErrAccessDenied),
					persist:   persistentFailure(err),
				}
				keepWriteInWindow(&v.moveFeedback, pane)
				return
			}
			if outcome == appmail.ConfirmedNeedsSync {
				v.requireMoveRecovery(msgID, recoveryMoveCacheNeedsSync)
				return
			}
			v.removeMessageFromList(msgID)
			v.moveFeedback = messageWriteStatus{}
			v.clearDetailOf(msgID)
			v.notifyMoved(dest.label, dest.ref)
		})
	}()
}

func (v *View) executeMessageCopy(
	pane *readerPane,
	source domainmail.FolderReference,
	msgID domainshared.MessageID,
	dest folderDestination,
) {
	if v.workflow == nil || v.selectedFolder == nil || *v.selectedFolder != source || source == dest.ref {
		return
	}
	if !v.mailWriteAllowed(domainaccount.MailActionCopy) {
		return
	}
	v.messageUpdateActive = true
	v.copyFeedback = messageWriteStatus{
		kind:      writePending,
		messageID: msgID,
		message:   "Copying to " + dest.label + "…",
	}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.CopyMessage(ctx, source, msgID, dest.ref)
		v.postUI(func() {
			v.messageUpdateActive = false
			if err != nil {
				if errors.Is(err, appmail.ErrCopyOutcomeUnknown) {
					v.copyFeedback = messageWriteStatus{}
					v.writeRecovery = recoveryCopyOutcomeUnknown
					return
				}
				v.copyFeedback = messageWriteStatus{
					kind:      writeFailed,
					messageID: msgID,
					message:   mailErrorMessage(err),
					isAlert:   true,
					allowPerm: errors.Is(err, appshared.ErrAccessDenied),
					persist:   persistentFailure(err),
				}
				keepWriteInWindow(&v.copyFeedback, pane)
				return
			}
			if outcome == appmail.ConfirmedNeedsSync {
				v.copyFeedback = messageWriteStatus{}
				v.writeRecovery = recoveryCopyCacheNeedsSync
				return
			}
			v.copyFeedback = messageWriteStatus{
				kind:      writeConfirmed,
				messageID: msgID,
				message:   "Copied to " + dest.label + ".",
			}
		})
	}()
}

func (v *View) buildMarkFolderReadAlert() {
	v.confirm(confirmSpec{
		open:      func() bool { return v.confirmFolderRead && v.selectedFolder != nil },
		dismissed: func() { v.confirmFolderRead = false },
		title:     func() string { return fmt.Sprintf("Mark all as read in “%s”?", v.selectedFolderName()) },
		message:   components.Fixed("All currently unread messages in this folder will be marked as read."),
		cancel:    "Cancel",
		action: confirmAction{label: "Mark all as read", onClick: v.act(func() {
			if !v.confirmFolderRead || v.selectedFolder == nil {
				return
			}
			v.confirmFolderRead = false
			v.startMarkFolderRead(*v.selectedFolder)
		})},
	})
}

func (v *View) startMarkFolderRead(folder domainmail.FolderReference) {
	if v.workflow == nil || v.selectedFolder == nil || *v.selectedFolder != folder {
		return
	}
	if !v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead) {
		return
	}
	v.messageUpdateActive = true
	v.folderRead = folderReadState{
		kind:    writePending,
		folder:  folder,
		message: fmt.Sprintf("Marking all currently unread messages in %s as read…", v.folderName(folder)),
	}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		outcome, err := workflow.MarkFolderRead(ctx, folder)
		writeReq, reqErr := workflow.FolderWriteSyncRequired(ctx, folder)
		if reqErr != nil {
			writeReq = true
		}
		v.postUI(func() {
			v.messageUpdateActive = false
			if v.selectedFolder != nil && *v.selectedFolder == folder {
				v.folderWriteSyncReq = writeReq
			}
			if err != nil {
				v.folderRead = folderReadState{
					kind:    writeFailed,
					folder:  folder,
					message: folderReadErrorFeedback(v.account.ProviderKind, v.folderName(folder), err),
					isAlert: true,
					err:     err,
				}
				return
			}
			msg, isAlert := folderReadOutcomeFeedback(v.account.ProviderKind, v.folderName(folder), outcome)
			v.folderRead = folderReadState{
				kind:    writeConfirmed,
				folder:  folder,
				message: msg,
				isAlert: isAlert,
				syncGen: v.syncGen,
			}
		})
	}()
}

type folderDestination struct {
	ref   domainmail.FolderReference
	label string
}

func (v *View) filterDestinations(include func(domainmail.Folder) bool) []folderDestination {
	if v.selectedFolder == nil {
		return nil
	}
	var out []folderDestination
	for _, f := range v.folders {
		if f.Reference() == *v.selectedFolder || f.Reference().AccountID() != v.selectedFolder.AccountID() {
			continue
		}
		if include != nil && !include(f) {
			continue
		}
		out = append(out, folderDestination{ref: f.Reference(), label: v.folderMenuLabel(f)})
	}
	return out
}

func (v *View) moveDestinations() []folderDestination {
	caps := v.mailCaps()
	return v.filterDestinations(func(f domainmail.Folder) bool {
		return caps.Supports(domainaccount.MailActionForMoveTo(f.Kind()))
	})
}

func (v *View) copyDestinations() []folderDestination {
	return v.filterDestinations(nil)
}

func (v *View) folderMenuLabel(folder domainmail.Folder) string {
	parts := []string{folder.DisplayName()}
	parent := folder.Parent()
	for remaining := len(v.folders); remaining > 0; remaining-- {
		pRef, hasParent := parent.Get()
		if !hasParent {
			break
		}
		var parentFolder *domainmail.Folder
		for i := range v.folders {
			if v.folders[i].Reference() == pRef {
				parentFolder = &v.folders[i]
				break
			}
		}
		if parentFolder == nil {
			break
		}
		parts = append(parts, parentFolder.DisplayName())
		parent = parentFolder.Parent()
	}
	result := parts[len(parts)-1]
	for i := len(parts) - 2; i >= 0; i-- {
		result += " / " + parts[i]
	}
	return result
}

func (v *View) hasVisibleFolderKind(kind domainmail.FolderKind) bool {
	for _, f := range v.folders {
		if k, ok := f.Kind().Get(); ok && k == kind {
			return true
		}
	}
	return false
}

func (v *View) moveDestinationAction(dest domainmail.FolderReference) domainaccount.MailAction {
	for _, f := range v.folders {
		if f.Reference() == dest {
			return domainaccount.MailActionForMoveTo(f.Kind())
		}
	}
	return domainaccount.MailActionMove
}

func (v *View) selectedJunkStatus(pane *readerPane) (domainmail.JunkStatus, bool) {
	if pane.detail.kind != detailOpened || v.selectedFolder == nil {
		return 0, false
	}
	if pane.detail.opened.Message().Folder() != *v.selectedFolder {
		return 0, false
	}
	for _, f := range v.folders {
		if f.Reference() == *v.selectedFolder {
			k, ok := f.Kind().Get()
			if !ok {
				return 0, false
			}
			switch k {
			case domainmail.FolderKindInbox, domainmail.FolderKindArchive, domainmail.FolderKindDeletedItems:
				return domainmail.JunkStatusJunk, true
			case domainmail.FolderKindJunkEmail:
				return domainmail.JunkStatusNotJunk, true
			default:
				return 0, false
			}
		}
	}
	return 0, false
}

func (v *View) cachedReadState(id domainshared.MessageID) (domainmail.ReadState, bool) {
	for _, m := range v.messages {
		if m.ID() == id {
			return m.Metadata().ReadState(), true
		}
	}
	return 0, false
}

func (v *View) cachedFollowUpFlag(id domainshared.MessageID) (domainmail.FollowUpFlagStatus, bool) {
	for _, m := range v.messages {
		if m.ID() == id {
			return m.Metadata().FollowUpFlagStatus().Get()
		}
	}
	return 0, false
}

func (v *View) patchCachedMessage(id domainshared.MessageID, patch domainmail.MessageMetadataPatch) {
	for i := range v.messages {
		if v.messages[i].ID() == id {
			v.messages[i].ApplyPatch(patch)
			break
		}
	}
	v.search.patch(id, patch)
}

func (v *View) patchCachedReadState(id domainshared.MessageID, state domainmail.ReadState) {
	var patch domainmail.MessageMetadataPatch
	patch.SetReadState(state)
	v.patchCachedMessage(id, patch)
}

func (v *View) patchCachedFollowUpFlag(id domainshared.MessageID, status domainmail.FollowUpFlagStatus) {
	var patch domainmail.MessageMetadataPatch
	patch.SetFollowUpFlagStatus(domainshared.Some(status))
	v.patchCachedMessage(id, patch)
}

func (v *View) removeMessageFromList(id domainshared.MessageID) {
	kept := v.messages[:0]
	for _, m := range v.messages {
		if m.ID() != id {
			kept = append(kept, m)
		}
	}
	v.messages = kept
	v.search.drop(id)
	if v.poppedReaderMatches(id) {
		// The server confirmed the message left the folder, so its window has
		// nothing left to show.
		v.closePoppedReader()
	}
	if v.search.phase == searchRunningLocal {
		// The cache read in flight may predate this write.
		v.runSearch()
	}
}

// requireMoveRecovery blocks writes until a sync, for a move the server
// confirmed but the cache could not follow. Only a pane that shows msgID is
// emptied.
func (v *View) requireMoveRecovery(msgID domainshared.MessageID, reason writeRecoveryReason) {
	v.clearDetailOf(msgID)
	if v.poppedReaderMatches(msgID) {
		v.closePoppedReader()
	}
	v.moveFeedback = messageWriteStatus{}
	v.wellKnownFeedback = messageWriteStatus{}
	v.junkFeedback = messageWriteStatus{}
	v.writeRecovery = reason
}
