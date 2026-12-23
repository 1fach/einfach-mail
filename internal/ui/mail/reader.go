package mail

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo/style"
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
func (v *View) BuildContent(mode components.NavigationMode) {
	c := ui.Current()
	v.captureServices()
	v.flushUpdates()
	v.flushToast()

	p := theme.Of()
	clock := v.frameClock()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	windowWidth, _ := c.Size()
	contentWidth := windowWidth - mode.Width()
	wide := contentWidth >= v.listWidth+messageReaderMinWidth+splitHandleReserve

	ui.Column().Key("mail-content").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).Children(func() {
		v.buildTopFeedbackBanners(clock)
		ui.Column().Key("mail-panes-host").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if wide {
				// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep v.listWidth in a *ui.Signal and pass it
				// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
				// TODO(mygo 1.0): SplitLimits is a split's .Limits in 1.0, called before Style
				ui.Split(&v.listWidth, func() {
					v.buildMessageListPane(clock, p)
				}, func() {
					v.buildReadingSlot(clock, false, p)
				}).Key("mail-split").
					SplitLimits(ui.SplitLimits{
						FirstMin:  messageListMinWidth,
						FirstMax:  messageListMaxWidth,
						SecondMin: messageReaderMinWidth,
					}).SplitReset(messageListDefaultWidth).Style(style.Width(style.Fill), style.Height(style.Fill))
				return
			}
			v.buildCompactPanes(clock, p)
		})
	})

	v.buildMarkFolderReadAlert()
	if v.dialogSurface == nil {
		// A dialog a pop-out reader opened shows in that window, not here.
		v.buildMessagePickerModal()
		v.buildCategoryPickerModal()
		v.buildPermanentDeleteDialog()
	}
	v.buildEmptyDeletedDialog()
	v.buildOpenAttachmentConfirmDialog()
	v.buildFolderDialogs()
	if v.composerWindow == nil {
		// A popped-out composer shows its dialogs in its own window.
		v.buildComposerDialogs()
	}
	v.refreshPopouts(false)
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

func (v *View) buildTopFeedbackBanners(clock components.LocalClock) {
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
	ui.Column().Key("mail-top-feedback").Style(style.Padding(theme.SpaceS, theme.SpaceL, 0, theme.SpaceL), style.Gap(theme.SpaceXS)).Children(func() {
		if v.syncStatus == syncFailed {
			v.buildSyncFailureNotice(clock.Now())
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
			components.InfoBar(spec)
		}
		v.buildPendingDraftBanner("mail-pending-draft-banner")
		v.buildDraftNotice()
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
			components.InfoBar(spec)
		}
		v.buildEmptyDeletedNotice()
		v.buildEmptyFolderNotice()
		v.buildCategoriesNotice()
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
			components.InfoBar(spec)
		}
	})
}

func (v *View) buildCompactPanes(clock components.LocalClock, p theme.Palette) {
	if v.inlineComposerOpen() {
		// The composer takes the whole pane, with the sidebar toggle in its strip.
		v.buildComposerPane(true)
		return
	}
	if v.compactPane == compactPaneList {
		v.buildMessageListPane(clock, p)
		return
	}
	readerCol := ui.Column().Key("mail-compact-reader").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	readerCol.OnShortcut(0, ui.KeyEscape, v.returnToMessageList)
	readerCol.Children(func() {
		v.buildReaderStrip(p, func() {
			if v.opts.BuildSidebarToggle != nil {
				v.opts.BuildSidebarToggle()
			}
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			ui.Button("Back").Key("mail-reader-back").
				Bind(&v.backFocus).
				Label("Back to messages").
				Tooltip("Back to messages").
				OnClick(v.returnToMessageList).
				Style(style.Gap(theme.SpaceXS)).
				Children(func() {
					ui.Icon(icons.ChevronLeft).Style(style.FontSize(theme.Body()))
					ui.Text("Back").Style(style.SingleLine(true))
				})
		})
		v.buildReadingSlot(clock, true, p)
	})
}

// buildReadingSlot builds what the reading pane's slot holds: the inline
// composer, a placeholder that says the draft or the open message is in its own
// window, or the reader.
func (v *View) buildReadingSlot(clock components.LocalClock, compact bool, p theme.Palette) {
	switch {
	case v.inlineComposerOpen():
		v.buildComposerPane(compact)
	case v.readerPoppedOut():
		v.buildReadingPlaceholder(p, readerPoppedPlaceholder)
	case v.composerPoppedOut():
		v.buildReadingPlaceholder(p, composerPoppedPlaceholder)
	default:
		v.buildMessageReaderPane(clock, compact, p)
	}
}

// Placeholders the reading pane shows while a window holds its content.
const (
	readerPoppedPlaceholder   = "Open in its own window"
	composerPoppedPlaceholder = "Draft open in its own window"
)

// buildReadingPlaceholder lays out the reading pane like the empty reader, with
// one line that says where its content went.
func (v *View) buildReadingPlaceholder(p theme.Palette, text string) {
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("mail-reader-placeholder").
		Role(ui.RoleGroup).
		Label("Message reader").
		Style(style.Background(p.Card), style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).
		Children(func() {
			// A write whose outcome is unknown blocks the folder, whichever window
			// started it, so its notices stay where the message was.
			v.buildWriteRecoveryBanner()
			v.buildFolderReconciliationNotice()
			ui.Column().Key("mail-reader-placeholder-text").Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.MinWidth(0), style.MinHeight(0), style.Padding(theme.SpaceL)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(text).Style(style.TextColor(p.TextMuted))
			})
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

	clock components.LocalClock,
	compact bool,
	p theme.Palette,
) {
	v.hoveredLink = ""
	v.linksButtonBuilt = false
	// TODO(mygo 1.0): .Background(p.Card) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("mail-reader").
		Role(ui.RoleGroup).
		Label("Message reader").
		Style(style.Background(p.Card), style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0)).
		Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch v.detail.kind {
			case detailEmpty:
				v.buildEmptyReader(p)
			case detailLoading:
				ui.Column().Key("mail-reader-loading").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Row().Style(style.Gap(theme.SpaceS), style.Align(style.Center)).Role(ui.RoleStatus).Label("Loading message…").Children(func() {
						ui.Spinner().Label("Loading message…")
						// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text("Loading message…").Style(style.TextColor(p.TextMuted))
					})
				})
			case detailFailed:
				msg := mailErrorMessage(v.detail.err)
				ui.Column().Key("mail-reader-failed").Style(style.Padding(theme.SpaceL), style.Gap(theme.SpaceM)).Children(func() {
					components.InfoBar(components.InfoBarSpec{
						ID:              "mail-message-error",
						Tone:            theme.ToneError,
						Message:         msg,
						Alert:           true,
						AccessibleLabel: msg,
					})
					v.buildWriteRecoveryBanner()
				})
			case detailClassificationCompleted:
				v.buildClassificationCompleted(p)
			case detailOpened:
				if !compact {
					v.buildReaderStrip(p, nil)
				}
				v.buildNotOnDeviceNotice()
				v.buildOpenedMessageHeader(v.detail.opened, clock, p)
				v.buildMessageAttachmentsStrip(p)
				v.buildMessageBody(p)
			}
			v.buildLinkStatusPill()
		})
	if !v.linksButtonBuilt {
		// No Links button, so no menu of it can be open.
		v.linksOpen = false
	}
}

// buildLinkStatusPill shows where the hovered or focused body link goes, at the
// reading pane's bottom left. It never shows while the Links menu is open,
// whose rows already name each destination, nor while a status toast is up,
// which would fight it for the corner.
func (v *View) buildLinkStatusPill() {
	if v.hoveredLink == "" || v.linkPillSuppressed() {
		return
	}
	if preview, ok := components.FormatLinkPreview(v.hoveredLink); ok {
		components.LinkStatusPill("mail-link-status", preview)
	}
}

// linkPillSuppressed reports whether the corner belongs to something else: the
// open Links menu or a status toast.
func (v *View) linkPillSuppressed() bool {
	return v.linksOpen || v.toastShowing
}

func (v *View) buildEmptyReader(p theme.Palette) {
	ui.Column().Key("mail-reader-empty").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(theme.SpaceL), style.Gap(theme.SpaceM)).Children(func() {
		if v.writeRecoveryNoticeVisible() {
			v.buildWriteRecoveryBanner()
			return
		}
		v.buildPermanentDeleteNotice()
		copyText := "No message selected"
		if v.listState == listReady && v.selectedFolder != nil && len(v.messages) > 0 {
			copyText = "Select a message to read it"
		}
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Text(copyText).Style(style.TextColor(p.TextMuted))
	})
}

// buildNotOnDeviceNotice says why a search result the cache lacks has every
// action disabled.
func (v *View) buildNotOnDeviceNotice() {
	if v.selectedMessageIsCached(v.detail.opened.Message().ID()) {
		return
	}
	components.InfoBar(components.InfoBarSpec{
		ID:              "mail-not-on-device",
		Tone:            theme.ToneInfo,
		Message:         notOnDeviceReason,
		AccessibleLabel: notOnDeviceReason,
	})
}

func (v *View) buildOpenedMessageHeader(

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

	// TODO(mygo 1.0): .BorderColor(p.Divider) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key("mail-opened-header").
		Style(style.Padding(theme.SpaceM, theme.SpaceL), style.Gap(theme.SpaceXS), style.BorderColor(p.Divider), style.BorderWidth(0, 0, 1, 0)).
		Children(func() {
			ui.Text(subject).Style(style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold)).Role(ui.RoleHeading).Level(3)
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("From: "+messageSenderFull(msg)).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
			if sender, hasSender := meta.Origin().Sender().Get(); hasSender {
				from, hasFrom := meta.Origin().From().Get()
				if !hasFrom || sender.Address() != from.Address() {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text("Sender: "+sender.Address()).Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				}
			}
			ui.Row().Style(style.Gap(theme.SpaceM), style.Align(style.Center), style.Wrap(true)).Children(func() {
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Received: "+clock.FormatInstant(meta.ReceivedAt())).
					Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text("Folder: "+v.folderName(msg.Folder())).
					Style(style.FontSize(theme.Caption()), style.TextColor(p.TextMuted))
				if importance, _ := meta.Importance().Get(); importance == domainmail.ImportanceHigh {
					ui.Row().Style(style.Gap(theme.SpaceXXS), style.Align(style.Center)).Children(func() {
						// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Icon(icons.Exclamation).Style(style.FontSize(theme.Caption()), style.TextColor(p.Danger.Base))
						// TODO(mygo 1.0): .TextColor(p.Danger.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Text(highImportanceLabel).Style(style.FontSize(theme.Caption()), style.TextColor(p.Danger.Base))
					})
				}
				v.buildInferenceClassificationBadge(p, msgID)
				readState := meta.ReadState()
				if rs, ok := v.cachedReadState(msgID); ok {
					readState = rs
				}
				if readState == domainmail.ReadStateUnread {
					// TODO(mygo 1.0): .Background(p.Primary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					// TODO(mygo 1.0): .TextColor(p.OnPrimary) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Badge("Unread").Style(style.Background(p.Primary), style.TextColor(p.OnPrimary))
				}
				if isDraft, _ := meta.IsDraft().Get(); isDraft {
					// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Badge(draftBadgeLabel).Style(style.TextColor(p.TextMuted))
				}
				flagStatus, hasFlag := v.cachedFollowUpFlag(msgID)
				if !hasFlag {
					flagStatus, hasFlag = meta.FollowUpFlagStatus().Get()
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if hasFlag {
					switch flagStatus {
					case domainmail.FollowUpFlagged:
						// TODO(mygo 1.0): .Background(p.Warning.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.Warning.OnBase) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Badge("Flagged").Style(style.Background(p.Warning.Base), style.TextColor(p.Warning.OnBase))
					case domainmail.FollowUpComplete:
						// TODO(mygo 1.0): .Background(p.Success.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						// TODO(mygo 1.0): .TextColor(p.Success.OnBase) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Badge("Flag complete").Style(style.Background(p.Success.Base), style.TextColor(p.Success.OnBase))
					}
				}
			})

			v.buildWriteStatusBar("message-read-state-feedback", v.readStateFeedback, msgID)
			v.buildWriteStatusBar("message-follow-up-flag-feedback", v.flagFeedback, msgID)
			v.buildReaderCategories(p, msgID)
			v.buildWriteStatusBar("message-classification-feedback", v.classificationFeedback, msgID)
			v.buildWriteStatusBar("message-categories-feedback", v.categoryFeedback, msgID)
			v.buildWriteStatusBar("message-junk-status-feedback", v.junkFeedback, msgID)
			v.buildWriteStatusBar("message-copy-feedback", v.copyFeedback, msgID)
			v.buildWriteStatusBar("message-move-feedback", v.moveFeedback, msgID)
			v.buildWriteStatusBar("message-well-known-feedback", v.wellKnownFeedback, msgID)
			v.buildWriteStatusBar("message-permanent-delete-feedback", v.permanentFeedback, msgID)
			v.buildWriteRecoveryBanner()
			v.buildPermanentDeleteNotice()
			v.buildFolderReconciliationNotice()
		})
}

func (v *View) buildWriteStatusBar(

	id string,
	st messageWriteStatus,
	msgID domainshared.MessageID,
) {
	if st.kind == writeIdle || st.announced || st.messageID != msgID || st.message == "" {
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
	components.InfoBar(spec)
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

func (v *View) buildWriteRecoveryBanner() {
	if !v.writeRecoveryNoticeVisible() {
		return
	}
	msg := writeRecoveryMessage(v.writeRecovery)
	if msg == "" {
		return
	}
	components.InfoBar(components.InfoBarSpec{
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
func (v *View) buildFolderReconciliationNotice() {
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
	components.InfoBar(spec)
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
			Icon:     icons.FolderMove,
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
	post := v.surfacePoster()
	if v.detail.kind != detailOpened || v.selectedFolder == nil || v.workflow == nil ||
		!v.canLoadHTML() || v.detail.htmlState == htmlViewLoading {
		return
	}
	folder := v.readerFolder()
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
		post(func() {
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
		post(func() {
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
	post := v.surfacePoster()
	v.detail.htmlDark = dark
	doc := v.detail.richHTML.Document(appearanceForDark(dark))
	renderer := v.opts.HTMLRenderer
	v.openHTMLGen++
	gen := v.openHTMLGen
	go func() {
		err := renderer.LoadHTML(doc, dark)
		post(func() {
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
					persist:   persistentFailure(err),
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
					persist:   persistentFailure(err),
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
					persist:    persistentFailure(err),
					actionKind: actionKind,
				}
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

func (v *View) buildMessagePickerModal() {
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

	// TODO(mygo 1.0): ui.Modal takes a signal in 1.0, not a pointer: keep v.messagePicker.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.Modal is gone: use ui.Dialog(open, func(panel ui.Element) { … })
	ui.Modal(&v.messagePicker.open, func() {
		ui.Text(title).Style(style.FontSize(theme.Subtitle()), style.FontWeight(style.Bold)).Role(ui.RoleHeading).Level(2)
		if len(dests) == 0 {
			components.InfoBar(components.InfoBarSpec{
				ID:      "mail-message-picker-empty",
				Tone:    theme.ToneWarning,
				Message: "No destination folders available.",
			})
		} else {
			ui.ScrollView().Key("mail-message-picker-scroll").Style(style.MaxHeight(240)).Children(func() {
				components.ListBox(components.ListBoxSpec{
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
						components.ListOption(components.ListOptionSpec{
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
							ui.Text(dest.label).Style(style.SingleLine(true))
						})
					}
				})
			})
		}
		ui.Row().Style(style.Gap(theme.SpaceS), style.Justify(style.End)).Children(func() {
			ui.Button("Cancel").Key("mail-message-picker-cancel").
				OnClick(func() { v.messagePicker.open = false })
			canSubmit := v.messagePicker.selectedIdx >= 0 && v.messagePicker.selectedIdx < len(dests)
			ui.PrimaryButton(actionLabel).Key("mail-message-picker-submit").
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
	}).Key("mail-message-picker-modal")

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
					persist:   persistentFailure(err),
				}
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
	if !v.confirmFolderRead || v.selectedFolder == nil {
		return
	}
	title := fmt.Sprintf("Mark all as read in “%s”?", v.selectedFolderName())
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep v.confirmFolderRead in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	choice := ui.AlertDialogWith(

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

// requireMoveRecovery blocks writes until a sync after the server confirmed that
// msgID left the folder but the cache could not follow. Only the pane that shows
// that message is emptied, and its window has nothing left to show.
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
