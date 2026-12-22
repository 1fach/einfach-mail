package mail

import (
	"errors"
	"fmt"
	"time"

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

// BuildContent renders the Mail pane header, responsive message list/reader
// panes, action feedback banners, and active modal dialogs/composer.
func (v *View) BuildContent(c *ui.Context, mode components.NavigationMode) {
	v.captureServices(c)
	v.flushUpdates()

	p := theme.Of(c)
	clock := v.frameClock(c)
	windowWidth, _ := c.Size()
	contentWidth := windowWidth - mode.Width(c)
	wide := contentWidth >= v.listWidth+messageReaderMinWidth+splitHandleReserve

	ui.Column(c.Key("mail-content")).Fill().MinWidth(0).MinHeight(0).Children(func() {
		v.buildHeader(c, clock)
		v.buildTopFeedbackBanners(c, clock)
		ui.Column(c.Key("mail-panes-host")).Grow(1).MinWidth(0).MinHeight(0).Children(func() {
			if wide {
				ui.Split(c.Key("mail-split"), &v.listWidth, func() {
					v.buildMessageListPane(c, clock, p)
				}, func() {
					v.buildMessageReaderPane(c, clock, false, p)
				}).SplitLimits(ui.SplitLimits{
					FirstMin:  messageListMinWidth,
					FirstMax:  messageListMaxWidth,
					SecondMin: messageReaderMinWidth,
				}).SplitReset(messageListDefaultWidth).Fill()
				return
			}
			v.buildCompactPanes(c, clock, p)
		})
	})

	v.buildMarkFolderReadAlert(c)
	v.buildMessagePickerModal(c)
	v.buildCategoryPickerModal(c)
	v.buildPermanentDeleteDialog(c)
	v.buildEmptyDeletedDialog(c)
	v.buildOpenAttachmentConfirmDialog(c)
	v.buildFolderDialogs(c)
	v.buildComposerModal(c)
}

func (v *View) buildHeader(c *ui.Context, clock components.LocalClock) {
	tag := ""
	if v.mailCaps().IsReadOnly() {
		tag = "Read-only"
	}
	var lastSync time.Time
	if v.syncState != nil {
		if ts, ok := v.syncState.LastSynchronizedAt().Get(); ok {
			lastSync = ts
		}
	}

	components.PaneHeader(c, components.PaneHeaderSpec{
		ID:        "mail-folder-title",
		Title:     v.selectedFolderName(),
		Tag:       tag,
		TagStatus: tag,
		Status:    v.syncStatusText(clock.Now()),
		Actions: func() {
			components.ScheduleSyncAge(c, lastSync)
			syncLabel := "Sync"
			if v.syncStatus.isActive() {
				syncLabel = "Syncing…"
			}
			ui.Button(c.Key("sync-mail"), "").
				Label("Sync").
				Tooltip("Sync").
				Disabled(v.syncStatus.isActive() || v.messageUpdateInProgress()).
				OnClick(v.Refresh).
				Gap(theme.SpaceXS).
				Children(func() {
					ui.Icon(c, icons.Sync).FontSize(theme.Body(c))
					ui.Text(c, syncLabel).SingleLine()
				})
			v.buildMarkFolderReadButton(c)
			v.buildEmptyDeletedButton(c)
		},
	})
}

func (v *View) buildMarkFolderReadButton(c *ui.Context) {
	if v.selectedFolder == nil || !v.mailCaps().Supports(domainaccount.MailActionMarkFolderRead) {
		return
	}
	pending := v.folderRead.kind == writePending && v.folderRead.folder == *v.selectedFolder
	allowed := v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead)
	label := "Mark all as read"
	if pending {
		label = "Marking read…"
	}
	btn := ui.Button(c.Key("mail-folder-read"), label).
		Disabled(pending || !allowed).
		OnClick(func() {
			if v.selectedFolder != nil && v.mailWriteAllowed(domainaccount.MailActionMarkFolderRead) {
				v.confirmFolderRead = true
			}
		})
	if !pending && !allowed {
		btn.Tooltip(v.folderReadUnavailableReason())
	}
}

func (v *View) folderReadUnavailableReason() string {
	if v.folderWriteSyncReq {
		return "Sync this folder before marking its messages as read."
	}
	if v.messageUpdateInProgress() {
		return "Wait for the current mail change to finish."
	}
	return "Complete a successful mail sync before marking messages as read."
}

func (v *View) buildTopFeedbackBanners(c *ui.Context, clock components.LocalClock) {
	hasBanner := v.syncStatus == syncFailed
	if v.pendingSend != nil || v.pendingDraft != nil || v.draftNotice.visible() {
		hasBanner = true
	}
	if v.folderRead.kind != writeIdle && v.selectedFolder != nil && v.folderRead.folder == *v.selectedFolder {
		hasBanner = true
	}
	if v.emptyDeletedNoticeVisible() || v.emptyFolderNoticeVisible() || v.categoriesNoticeVisible() {
		hasBanner = true
	}
	if v.folderFeedbackMsg != "" && !v.folderCreate.open && !v.folderRename.open && !v.folderMove.open {
		hasBanner = true
	}
	if !hasBanner {
		return
	}
	ui.Column(c.Key("mail-top-feedback")).Padding(theme.SpaceS, theme.SpaceL, 0, theme.SpaceL).Gap(theme.SpaceXS).Children(func() {
		if v.syncStatus == syncFailed {
			v.buildSyncFailureNotice(c, clock.Now())
		}
		if v.pendingSend != nil {
			spec := components.InfoBarSpec{
				ID:              "mail-pending-send-banner",
				Tone:            theme.ToneWarning,
				Message:         "A previous mail send needs review before sending another message.",
				Alert:           true,
				AccessibleLabel: "A previous mail send needs review before sending another message.",
			}
			if v.mailCaps().Supports(domainaccount.MailActionSend) {
				spec.ActionLabel = "Resolve send…"
				spec.OnAction = v.openNewComposer
			}
			components.InfoBar(c, spec)
		}
		v.buildPendingDraftBanner(c, "mail-pending-draft-banner")
		v.buildDraftNotice(c)
		if v.folderRead.kind != writeIdle && v.selectedFolder != nil && v.folderRead.folder == *v.selectedFolder {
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
			if v.folderRead.err != nil && errors.Is(v.folderRead.err, appshared.ErrAccessDenied) && v.canReviewMailWritePermission() {
				spec.ActionLabel = "Review permissions…"
				spec.OnAction = v.requestMailWritePermission
			}
			components.InfoBar(c, spec)
		}
		v.buildEmptyDeletedNotice(c)
		v.buildEmptyFolderNotice(c)
		v.buildCategoriesNotice(c)
		if v.folderFeedbackMsg != "" && !v.folderCreate.open && !v.folderRename.open && !v.folderMove.open {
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
				spec.ActionLabel = "Review permissions…"
				spec.OnAction = v.requestMailWritePermission
			}
			components.InfoBar(c, spec)
		}
	})
}

func (v *View) buildCompactPanes(c *ui.Context, clock components.LocalClock, p theme.Palette) {
	if v.compactPane == compactPaneList {
		v.buildMessageListPane(c, clock, p)
		return
	}
	readerCol := ui.Column(c.Key("mail-compact-reader")).Fill().MinWidth(0).MinHeight(0)
	readerCol.OnShortcut(0, ui.KeyEscape, v.returnToMessageList)
	readerCol.Children(func() {
		ui.Row(c.Key("mail-compact-reader-toolbar")).
			Padding(theme.SpaceXS, theme.SpaceS).
			Gap(theme.SpaceS).
			AlignItems(ui.Center).
			BorderWidth(0, 0, 1, 0).
			BorderColor(p.Divider).
			Children(func() {
				ui.Button(c.Key("mail-reader-back"), "Back").
					Bind(&v.backFocus).
					Label("Back to messages").
					Tooltip("Back to messages").
					OnClick(v.returnToMessageList).
					Gap(theme.SpaceXS).
					Children(func() {
						ui.Icon(c, icons.ChevronLeft).FontSize(theme.Body(c))
						ui.Text(c, "Back").SingleLine()
					})
				v.buildMessageCommandBar(c)
			})
		v.buildMessageReaderPane(c, clock, true, p)
	})
}

func (v *View) returnToMessageList() {
	v.compactPane = compactPaneList
	if id, ok := v.selectedMessageID(); ok {
		v.messageFocus.Focus(id)
		return
	}
	v.listFocus.Focus()
}

func (v *View) buildMessageReaderPane(
	c *ui.Context,
	clock components.LocalClock,
	compact bool,
	p theme.Palette,
) {
	ui.Column(c.Key("mail-reader")).
		Role(ui.RoleGroup).
		Label("Message reader").
		Fill().
		MinWidth(0).
		MinHeight(0).
		Children(func() {
			switch v.detail.kind {
			case detailEmpty:
				v.buildEmptyReader(c, p)
			case detailLoading:
				ui.Column(c.Key("mail-reader-loading")).Fill().Center().Children(func() {
					ui.Row(c).Gap(theme.SpaceS).AlignItems(ui.Center).Role(ui.RoleStatus).Label("Loading message…").Children(func() {
						ui.Spinner(c).Label("Loading message…")
						ui.Text(c, "Loading message…").TextColor(p.TextMuted)
					})
				})
			case detailFailed:
				msg := mailErrorMessage(v.detail.err)
				ui.Column(c.Key("mail-reader-failed")).Padding(theme.SpaceL).Gap(theme.SpaceM).Children(func() {
					components.InfoBar(c, components.InfoBarSpec{
						ID:              "mail-message-error",
						Tone:            theme.ToneError,
						Message:         msg,
						Alert:           true,
						AccessibleLabel: msg,
					})
					v.buildWriteRecoveryBanner(c)
				})
			case detailMoveCompleted:
				ui.Column(c.Key("message-move-completed")).Fill().Center().Gap(theme.SpaceM).Role(ui.RoleStatus).Children(func() {
					ui.Text(c, fmt.Sprintf("Moved to %s.", v.detail.destinationLabel))
					dest := v.detail.destination
					ui.Button(c.Key("open-moved-message-folder"), v.detail.openActionLabel).
						OnClick(func() { v.selectFolder(dest) })
				})
			case detailClassificationCompleted:
				v.buildClassificationCompleted(c, p)
			case detailDeleteCompleted:
				ui.Column(c.Key("message-delete-completed")).Fill().Center().Role(ui.RoleStatus).Children(func() {
					ui.Text(c, "Moved to Deleted Items.")
				})
			case detailPermanentDeleteCompleted:
				ui.Column(c.Key("message-permanent-delete-completed")).Fill().Center().Role(ui.RoleStatus).Children(func() {
					ui.Text(c, "Message deleted permanently.")
				})
			case detailOpened:
				if !compact {
					v.buildWideCommandBarRow(c, p)
				}
				v.buildNotOnDeviceNotice(c)
				v.buildOpenedMessageHeader(c, v.detail.opened, clock, p)
				v.buildMessageAttachmentsStrip(c, p)
				v.buildMessageBody(c, p)
			}
		})
}

func (v *View) buildEmptyReader(c *ui.Context, p theme.Palette) {
	ui.Column(c.Key("mail-reader-empty")).Fill().Center().Padding(theme.SpaceL).Gap(theme.SpaceM).Children(func() {
		if v.writeRecoveryNoticeVisible() {
			v.buildWriteRecoveryBanner(c)
			return
		}
		v.buildPermanentDeleteNotice(c)
		copyText := "No message selected"
		if v.listState == listReady && v.selectedFolder != nil && len(v.messages) > 0 {
			copyText = "Select a message to read it"
		}
		ui.Text(c, copyText).TextColor(p.TextMuted)
	})
}

func (v *View) buildWideCommandBarRow(c *ui.Context, p theme.Palette) {
	if v.mailCaps().IsReadOnly() || v.detail.kind != detailOpened {
		return
	}
	ui.Row(c.Key("mail-reader-command-row")).
		Padding(theme.SpaceXS, theme.SpaceS).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Divider).
		Children(func() {
			v.buildMessageCommandBar(c)
		})
}

// buildNotOnDeviceNotice says why a search result the cache lacks has every
// action disabled.
func (v *View) buildNotOnDeviceNotice(c *ui.Context) {
	if v.selectedMessageIsCached(v.detail.opened.Message().ID()) {
		return
	}
	components.InfoBar(c, components.InfoBarSpec{
		ID:              "mail-not-on-device",
		Tone:            theme.ToneInfo,
		Message:         notOnDeviceReason,
		AccessibleLabel: notOnDeviceReason,
	})
}

func (v *View) buildOpenedMessageHeader(
	c *ui.Context,
	opened appmail.OpenedMessage,
	clock components.LocalClock,
	p theme.Palette,
) {
	msg := opened.Message()
	meta := msg.Metadata()
	msgID := msg.ID()
	subject := "(No subject)"
	if s, ok := meta.Subject().Get(); ok && s != "" {
		subject = s
	}

	ui.Column(c.Key("mail-opened-header")).
		Padding(theme.SpaceM, theme.SpaceL).
		Gap(theme.SpaceXS).
		BorderWidth(0, 0, 1, 0).
		BorderColor(p.Divider).
		Children(func() {
			ui.Text(c, subject).FontSize(theme.Subtitle(c)).Bold().Role(ui.RoleHeading).Level(3)
			ui.Text(c, "From: "+messageSenderFull(msg)).FontSize(theme.Caption(c)).TextColor(p.TextMuted)
			if sender, hasSender := meta.Origin().Sender().Get(); hasSender {
				from, hasFrom := meta.Origin().From().Get()
				if !hasFrom || sender.Address() != from.Address() {
					ui.Text(c, "Sender: "+sender.Address()).FontSize(theme.Caption(c)).TextColor(p.TextMuted)
				}
			}
			ui.Row(c).Gap(theme.SpaceM).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "Received: "+clock.FormatInstant(meta.ReceivedAt())).
					FontSize(theme.Caption(c)).
					TextColor(p.TextMuted)
				ui.Text(c, "Folder: "+v.folderName(msg.Folder())).
					FontSize(theme.Caption(c)).
					TextColor(p.TextMuted)
				if importance, _ := meta.Importance().Get(); importance == domainmail.ImportanceHigh {
					ui.Row(c).Gap(theme.SpaceXXS).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, icons.Exclamation).FontSize(theme.Caption(c)).TextColor(p.Danger.Base)
						ui.Text(c, highImportanceLabel).FontSize(theme.Caption(c)).TextColor(p.Danger.Base)
					})
				}
				v.buildInferenceClassificationBadge(c, p, msgID)
				readState := meta.ReadState()
				if rs, ok := v.cachedReadState(msgID); ok {
					readState = rs
				}
				if readState == domainmail.ReadStateUnread {
					ui.Badge(c, "Unread").Background(p.Primary).TextColor(p.OnPrimary)
				}
				if isDraft, _ := meta.IsDraft().Get(); isDraft {
					ui.Badge(c, draftBadgeLabel).TextColor(p.TextMuted)
				}
				flagStatus, hasFlag := v.cachedFollowUpFlag(msgID)
				if !hasFlag {
					flagStatus, hasFlag = meta.FollowUpFlagStatus().Get()
				}
				if hasFlag {
					switch flagStatus {
					case domainmail.FollowUpFlagged:
						ui.Badge(c, "Flagged").Background(p.Warning.Base).TextColor(p.Warning.OnBase)
					case domainmail.FollowUpComplete:
						ui.Badge(c, "Flag complete").Background(p.Success.Base).TextColor(p.Success.OnBase)
					}
				}
			})

			v.buildWriteStatusBar(c, "message-read-state-feedback", v.readStateFeedback, msgID)
			v.buildWriteStatusBar(c, "message-follow-up-flag-feedback", v.flagFeedback, msgID)
			v.buildReaderCategories(c, p, msgID)
			v.buildWriteStatusBar(c, "message-classification-feedback", v.classificationFeedback, msgID)
			v.buildWriteStatusBar(c, "message-categories-feedback", v.categoryFeedback, msgID)
			v.buildWriteStatusBar(c, "message-junk-status-feedback", v.junkFeedback, msgID)
			v.buildWriteStatusBar(c, "message-copy-feedback", v.copyFeedback, msgID)
			v.buildWriteStatusBar(c, "message-move-feedback", v.moveFeedback, msgID)
			v.buildWriteStatusBar(c, "message-well-known-feedback", v.wellKnownFeedback, msgID)
			v.buildWriteStatusBar(c, "message-permanent-delete-feedback", v.permanentFeedback, msgID)
			v.buildWriteRecoveryBanner(c)
			v.buildPermanentDeleteNotice(c)
			v.buildFolderReconciliationNotice(c)
		})
}

func (v *View) buildWriteStatusBar(
	c *ui.Context,
	id string,
	st messageWriteStatus,
	msgID domainshared.MessageID,
) {
	if st.kind == writeIdle || st.messageID != msgID || st.message == "" {
		return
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
		spec.ActionLabel = "Review mail permissions…"
		spec.OnAction = v.requestMailWritePermission
	}
	components.InfoBar(c, spec)
}

// writeRecoveryNoticeVisible reports whether a write recovery notice shows. The
// first-sync requirement stays hidden while a sync runs or has failed, because
// the sync state already says it and offers the retry.
func (v *View) writeRecoveryNoticeVisible() bool {
	if v.writeRecovery == recoveryNone {
		return false
	}
	return v.writeRecovery != recoveryInitialSyncRequired || (!v.syncStatus.isActive() && v.syncStatus != syncFailed)
}

func (v *View) buildWriteRecoveryBanner(c *ui.Context) {
	if !v.writeRecoveryNoticeVisible() {
		return
	}
	msg := writeRecoveryMessage(v.writeRecovery)
	if msg == "" {
		return
	}
	components.InfoBar(c, components.InfoBarSpec{
		ID:              "mail-write-recovery",
		Tone:            theme.ToneWarning,
		Message:         msg,
		Alert:           true,
		AccessibleLabel: msg,
		ActionLabel:     "Sync mail",
		OnAction:        v.Refresh,
	})
}

// buildFolderReconciliationNotice explains why message changes are blocked
// until a sync reconciles the folder. A failed sync has its own notice above
// the panes, so this one stays out of its way.
func (v *View) buildFolderReconciliationNotice(c *ui.Context) {
	if v.selectedFolder == nil || !v.folderWriteSyncReq || v.syncStatus == syncFailed {
		return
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
	components.InfoBar(c, spec)
}

func (v *View) buildMessageCommandBar(c *ui.Context) {
	if v.detail.kind != detailOpened {
		return
	}
	caps := v.mailCaps()
	if caps.IsReadOnly() {
		return
	}
	msg := v.detail.opened.Message()
	msgID := msg.ID()
	var cmds []components.Command
	cmds = append(cmds, v.replyCommands(caps)...)
	cmds = append(cmds, v.folderTransferCommands(msgID, caps)...)
	if caps.Supports(domainaccount.MailActionSetReadState) {
		cmds = append(cmds, v.readStateCommand(msgID))
	}
	if caps.Supports(domainaccount.MailActionSetFollowUpFlagStatus) {
		cmds = append(cmds, v.followUpFlagCommands(msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetInferenceClassification) {
		cmds = append(cmds, v.classificationCommands(msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetCategories) {
		cmds = append(cmds, v.categoriesCommands(msgID)...)
	}
	if caps.Supports(domainaccount.MailActionSetJunkStatus) {
		if status, ok := v.selectedJunkStatus(); ok {
			cmds = append(cmds, v.junkStatusCommand(msgID, status))
		}
	}

	if len(cmds) == 0 {
		return
	}
	if !v.selectedMessageIsCached(msgID) {
		cmds = disabledNotOnDevice(cmds)
	}
	components.CommandBar(c, components.CommandBarSpec{
		ID:       "message-actions",
		Label:    "Message actions",
		Commands: cmds,
	})
}

// disabledNotOnDevice shows every command of a message the cache lacks as
// disabled, with the reason. Each action is cache-backed, and writing around
// the cache is what read-only search results exist to avoid.
func disabledNotOnDevice(cmds []components.Command) []components.Command {
	for i := range cmds {
		cmds[i].Disabled = true
		cmds[i].Tooltip = notOnDeviceReason
	}
	return cmds
}

func (v *View) replyCommands(caps domainaccount.MailCapabilities) []components.Command {
	if v.selectedMessageIsDraft() {
		return v.draftCommands(caps)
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
		{domainaccount.MailActionReply, "message-reply", "Reply", icons.Reply, v.openReplyComposer},
		{domainaccount.MailActionReplyAll, "message-reply-all", "Reply all", icons.ReplyAll, v.openReplyAllComposer},
		{domainaccount.MailActionForward, "message-forward", "Forward", icons.Forward, v.openForwardComposer},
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
			OnClick:  func() { v.openMessagePicker(true) },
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
				OnClick:  func() { v.startWellKnownMove(domainmail.FolderKindArchive) },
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
			Icon:     icons.Move,
			Disabled: !v.mailWriteAllowed(domainaccount.MailActionMove) || len(moveDests) == 0,
			OnClick:  func() { v.openMessagePicker(false) },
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
			OnClick:  func() { v.startWellKnownMove(domainmail.FolderKindDeletedItems) },
		})
	}
	cmds = append(cmds, v.permanentDeleteCommands(msgID)...)
	return cmds
}

func (v *View) readStateCommand(msgID domainshared.MessageID) components.Command {
	current, ok := v.cachedReadState(msgID)
	label := "Mark read"
	icon := icons.EnvelopeOpen
	if ok && current == domainmail.ReadStateRead {
		label = "Mark unread"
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
		OnClick:   v.toggleSelectedReadState,
	}
}

func (v *View) followUpFlagCommands(msgID domainshared.MessageID) []components.Command {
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
				OnClick:   func() { v.updateSelectedFollowUpFlag(domainmail.FollowUpComplete) },
			},
			{
				ID:        "message-follow-up-clear",
				Label:     clearLabel,
				Icon:      icons.Flag,
				Secondary: true,
				Disabled:  disabled,
				OnClick:   func() { v.updateSelectedFollowUpFlag(domainmail.FollowUpNotFlagged) },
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
				OnClick:   func() { v.updateSelectedFollowUpFlag(domainmail.FollowUpFlagged) },
			},
			{
				ID:        "message-follow-up-clear",
				Label:     "Clear flag",
				Icon:      icons.Flag,
				Secondary: true,
				Disabled:  disabled,
				OnClick:   func() { v.updateSelectedFollowUpFlag(domainmail.FollowUpNotFlagged) },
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
				OnClick:   func() { v.updateSelectedFollowUpFlag(domainmail.FollowUpFlagged) },
			},
		}
	}
}

func (v *View) junkStatusCommand(msgID domainshared.MessageID, status domainmail.JunkStatus) components.Command {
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
		OnClick:   func() { v.updateSelectedJunkStatus(status) },
	}
}

func (v *View) openMessage(id domainshared.MessageID) {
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
	v.resetDetail(messageDetailState{kind: detailLoading, messageID: id})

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
			if curID, ok := v.selectedMessageID(); !ok || curID != id {
				return
			}
			if err != nil {
				v.resetDetail(messageDetailState{kind: detailFailed, messageID: id, err: err})
				return
			}
			state := messageDetailState{kind: detailOpened, messageID: id, opened: opened}
			if serverOnly {
				state.serverHit = &hit
			}
			v.resetDetail(state)
			v.loadOpenedMessageAttachments()
		})
	}()
}

func (v *View) canLoadHTML() bool {
	return v.opts.HTMLRenderer != nil && v.opts.HTMLRenderer.Available()
}

func appearanceForDark(dark bool) appmail.RichHTMLAppearance {
	if dark {
		return appmail.RichHTMLDark
	}
	return appmail.RichHTMLLight
}

// loadOpenedMessageHTML sanitizes the opened message for the rich view and
// loads it into the renderer off the UI thread. A result for a message
// that is no longer shown, or after Show text, is released instead.
func (v *View) loadOpenedMessageHTML(dark bool) {
	if v.detail.kind != detailOpened || v.selectedFolder == nil || v.workflow == nil ||
		!v.canLoadHTML() || v.detail.htmlState == htmlViewLoading {
		return
	}
	folder := *v.selectedFolder
	msgID := v.detail.opened.Message().ID()
	serverHit := v.detail.serverHit
	workflow := v.workflow
	renderer := v.opts.HTMLRenderer
	ctx := v.rootCtx
	v.openHTMLGen++
	gen := v.openHTMLGen
	v.detail.htmlState = htmlViewLoading
	v.detail.htmlErr = ""

	isCurrent := func() bool {
		return !v.isClosed() && gen == v.openHTMLGen && v.detail.kind == detailOpened &&
			v.detail.opened.Message().ID() == msgID
	}
	fail := func(message string) {
		v.postUI(func() {
			if !isCurrent() {
				return
			}
			v.detail.htmlState = htmlViewFailed
			v.detail.htmlErr = message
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
		v.postUI(func() {
			if !isCurrent() {
				v.releaseStaleHTML()
				return
			}
			v.detail.htmlState = htmlViewLoaded
			v.detail.richHTML = &rich
			v.detail.htmlDark = dark
			v.detail.htmlErr = ""
		})
	}()
}

// syncOpenedHTMLTheme reloads the rendered message for a new appearance.
func (v *View) syncOpenedHTMLTheme(dark bool) {
	v.detail.htmlDark = dark
	doc := v.detail.richHTML.Document(appearanceForDark(dark))
	renderer := v.opts.HTMLRenderer
	v.openHTMLGen++
	gen := v.openHTMLGen
	go func() {
		err := renderer.LoadHTML(doc, dark)
		v.postUI(func() {
			if v.isClosed() || gen != v.openHTMLGen {
				v.releaseStaleHTML()
				return
			}
			if err != nil {
				v.showOpenedMessageText()
				v.detail.htmlState = htmlViewFailed
				v.detail.htmlErr = "HTML rendering failed on this system."
			}
		})
	}()
}

// releaseStaleHTML clears a document a superseded load left behind, unless
// a newer load or the rendered view now owns the renderer.
func (v *View) releaseStaleHTML() {
	if v.detail.htmlState != htmlViewLoading && v.detail.htmlState != htmlViewLoaded {
		v.clearHTMLRenderer()
	}
}

func (v *View) showOpenedMessageText() {
	v.openHTMLGen++
	v.clearHTMLRenderer()
	v.detail.htmlState = htmlViewText
	v.detail.richHTML = nil
	v.detail.htmlErr = ""
}

func (v *View) toggleSelectedReadState() {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetReadState) {
		return
	}
	msgID, ok := v.selectedMessageID()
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
				}
				return
			}
			v.patchCachedReadState(msgID, outcome.State)
			if outcome.CacheErr != nil {
				msg := "The mail server marked this message read. Sync mail to update the encrypted cache."
				if outcome.State == domainmail.ReadStateUnread {
					msg = "The mail server marked this message unread. Sync mail to update the encrypted cache."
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

func (v *View) updateSelectedFollowUpFlag(requested domainmail.FollowUpFlagStatus) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetFollowUpFlagStatus) {
		return
	}
	msgID, ok := v.selectedMessageID()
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
				}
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
		return "Follow-up flag cleared", "The mail server cleared the follow-up flag. Sync this folder to update the encrypted cache."
	case domainmail.FollowUpComplete:
		return "Follow-up marked complete", "The mail server marked follow-up complete. Sync this folder to update the encrypted cache."
	default:
		return "Flagged for follow-up", "The mail server flagged this message. Sync this folder to update the encrypted cache."
	}
}

func (v *View) updateSelectedJunkStatus(requested domainmail.JunkStatus) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetJunkStatus) {
		return
	}
	msgID, ok := v.selectedMessageID()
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
					v.resetDetail(messageDetailState{kind: detailEmpty})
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
				}
				return
			}
			if outcome.Cache == appmail.ConfirmedNeedsSync {
				v.requireMoveRecovery(recoveryMoveCacheNeedsSync)
				return
			}
			v.removeMessageFromList(msgID)
			v.junkFeedback = messageWriteStatus{}
			v.resetDetail(messageDetailState{
				kind:             detailMoveCompleted,
				destination:      outcome.Destination,
				destinationLabel: destLabel,
				openActionLabel:  "Open folder",
			})
		})
	}()
}

func (v *View) startWellKnownMove(kind domainmail.FolderKind) {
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
	msgID, ok := v.selectedMessageID()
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
					actionKind: actionKind,
				}
				return
			}
			if outcome.Cache == appmail.ConfirmedNeedsSync {
				v.requireMoveRecovery(recoveryMoveCacheNeedsSync)
				return
			}
			v.removeMessageFromList(msgID)
			v.wellKnownFeedback = messageWriteStatus{}
			if kind == domainmail.FolderKindDeletedItems {
				v.resetDetail(messageDetailState{kind: detailDeleteCompleted})
				return
			}
			destLabel, openLabel := "that folder", "Open folder"
			if kind == domainmail.FolderKindArchive {
				destLabel, openLabel = "Archive", "Open Archive"
			}
			v.resetDetail(messageDetailState{
				kind:             detailMoveCompleted,
				destination:      outcome.Destination,
				destinationLabel: destLabel,
				openActionLabel:  openLabel,
			})
		})
	}()
}

func (v *View) openMessagePicker(isCopy bool) {
	if v.selectedFolder == nil {
		return
	}
	msgID, ok := v.selectedMessageID()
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
}

func (v *View) buildMessagePickerModal(c *ui.Context) {
	if !v.messagePicker.open {
		return
	}
	var dests []folderDestination
	if v.messagePicker.isCopy {
		dests = v.copyDestinations()
	} else {
		dests = v.moveDestinations()
	}
	title := "Move message to"
	actionLabel := "Move"
	if v.messagePicker.isCopy {
		title = "Copy message to"
		actionLabel = "Copy"
	}

	ui.Modal(c.Key("mail-message-picker-modal"), &v.messagePicker.open, func() {
		ui.Text(c, title).FontSize(theme.Subtitle(c)).Bold().Role(ui.RoleHeading).Level(2)
		if len(dests) == 0 {
			components.InfoBar(c, components.InfoBarSpec{
				ID:      "mail-message-picker-empty",
				Tone:    theme.ToneWarning,
				Message: "No destination folders available.",
			})
		} else {
			ui.Scroll(c.Key("mail-message-picker-scroll")).MaxHeight(240).Children(func() {
				components.ListBox(c, components.ListBoxSpec{
					ID:    "mail-message-picker-list",
					Label: title,
					OnNavigate: func(move components.ListNavigation) {
						if target, ok := move.Target(v.messagePicker.selectedIdx, len(dests)); ok {
							v.messagePicker.selectedIdx = target
							v.messagePicker.focus.Focus(dests[target].ref.FolderID())
						}
					},
				}, func() {
					for i, dest := range dests {
						idx := i
						fID := dest.ref.FolderID()
						components.ListOption(c, components.ListOptionSpec{
							ID:       fID.Value(),
							Label:    dest.label,
							Index:    idx,
							Count:    len(dests),
							Selected: idx == v.messagePicker.selectedIdx,
							TabStop:  idx == v.messagePicker.selectedIdx,
							Focus:    v.messagePicker.focus.Handle(fID),
							OnActivate: func() {
								v.messagePicker.selectedIdx = idx
							},
						}, func() {
							ui.Text(c, dest.label).SingleLine()
						})
					}
				})
			})
		}
		ui.Row(c).Gap(theme.SpaceS).Justify(ui.End).Children(func() {
			ui.Button(c.Key("mail-message-picker-cancel"), "Cancel").
				OnClick(func() { v.messagePicker.open = false })
			canSubmit := v.messagePicker.selectedIdx >= 0 && v.messagePicker.selectedIdx < len(dests)
			ui.PrimaryButton(c.Key("mail-message-picker-submit"), actionLabel).
				Disabled(!canSubmit).
				OnClick(func() {
					if !canSubmit {
						return
					}
					chosen := dests[v.messagePicker.selectedIdx]
					isCopy := v.messagePicker.isCopy
					msgID := v.messagePicker.messageID
					source := v.messagePicker.source
					v.messagePicker.open = false
					if isCopy {
						v.executeMessageCopy(source, msgID, chosen)
					} else {
						v.executeMessageMove(source, msgID, chosen)
					}
				})
		})
	})
}

func (v *View) executeMessageMove(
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
				}
				return
			}
			if outcome == appmail.ConfirmedNeedsSync {
				v.requireMoveRecovery(recoveryMoveCacheNeedsSync)
				return
			}
			v.removeMessageFromList(msgID)
			v.moveFeedback = messageWriteStatus{}
			v.resetDetail(messageDetailState{
				kind:             detailMoveCompleted,
				destination:      dest.ref,
				destinationLabel: dest.label,
				openActionLabel:  "Open folder",
			})
		})
	}()
}

func (v *View) executeMessageCopy(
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
				}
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

func (v *View) buildMarkFolderReadAlert(c *ui.Context) {
	if !v.confirmFolderRead || v.selectedFolder == nil {
		return
	}
	title := fmt.Sprintf("Mark all as read in “%s”?", v.selectedFolderName())
	choice := ui.AlertDialogWith(
		c,
		&v.confirmFolderRead,
		title,
		"All currently unread messages in this folder will be marked as read.",
		ui.AlertButton{Label: "Cancel"},
		ui.AlertButton{Label: "Mark all as read"},
	)
	if choice == 1 {
		v.startMarkFolderRead(*v.selectedFolder)
	}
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

func (v *View) selectedJunkStatus() (domainmail.JunkStatus, bool) {
	if v.detail.kind != detailOpened || v.selectedFolder == nil {
		return 0, false
	}
	if v.detail.opened.Message().Folder() != *v.selectedFolder {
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
	if v.search.phase == searchRunningLocal {
		// The cache read in flight may predate this write.
		v.runSearch()
	}
}

func (v *View) requireMoveRecovery(reason writeRecoveryReason) {
	v.resetDetail(messageDetailState{kind: detailEmpty})
	v.moveFeedback = messageWriteStatus{}
	v.wellKnownFeedback = messageWriteStatus{}
	v.junkFeedback = messageWriteStatus{}
	v.writeRecovery = reason
}
