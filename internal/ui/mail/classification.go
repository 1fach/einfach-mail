package mail

import (
	"errors"
	"fmt"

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

type inboxTab int

const (
	inboxTabFocused inboxTab = iota
	inboxTabOther
)

func (t inboxTab) label() string {
	if t == inboxTabOther {
		return "Other"
	}
	return "Focused"
}

func (t inboxTab) classification() domainmail.InferenceClassification {
	if t == inboxTabOther {
		return domainmail.InferenceClassificationOther
	}
	return domainmail.InferenceClassificationFocused
}

func (t inboxTab) opposite() inboxTab {
	if t == inboxTabOther {
		return inboxTabFocused
	}
	return inboxTabOther
}

// holds counts an unclassified message as Focused, so it is never hidden.
func (t inboxTab) holds(classification domainshared.Option[domainmail.InferenceClassification]) bool {
	c, known := classification.Get()
	if !known {
		return t == inboxTabFocused
	}
	return c == t.classification()
}

const (
	senderRuleNotSaved = "the rule for future messages was not saved"
	senderRuleUnsure   = "the rule for future messages may not have been saved"
)

func (v *View) selectedFolderIsInbox() bool {
	if v.selectedFolder == nil {
		return false
	}
	for _, f := range v.folders {
		if f.Reference() == *v.selectedFolder {
			kind, ok := f.Kind().Get()
			return ok && kind == domainmail.FolderKindInbox
		}
	}
	return false
}

// showingInboxTabs needs a classified message, because Graph has no switch that
// says Focused Inbox is on. Search results are never split.
func (v *View) showingInboxTabs() bool {
	if v.search.shown || !v.mailCaps().Supports(domainaccount.MailActionSetInferenceClassification) || !v.selectedFolderIsInbox() {
		return false
	}
	return v.inboxHasClassification()
}

func (v *View) inboxHasClassification() bool {
	for _, m := range v.messages {
		if m.Metadata().InferenceClassification().IsSome() {
			return true
		}
	}
	return false
}

func (v *View) inboxTabMessages(tab inboxTab) []domainmail.Message {
	var out []domainmail.Message
	for _, m := range v.messages {
		if tab.holds(m.Metadata().InferenceClassification()) {
			out = append(out, m)
		}
	}
	return out
}

func (v *View) selectInboxTab(tab inboxTab) {
	if v.messageUpdateInProgress() {
		return
	}
	// A compact window shows the list or the reader, and the user chose a list.
	v.compactPane = compactPaneList
	if v.inboxTab == tab {
		return
	}
	v.inboxTab = tab
	v.openMessageGen++
	v.mainReader.reset(messageDetailState{kind: detailEmpty})
	v.classificationFeedback = messageWriteStatus{}
}

func countUnread(messages []domainmail.Message) int {
	n := 0
	for _, m := range messages {
		if m.Metadata().ReadState() == domainmail.ReadStateUnread {
			n++
		}
	}
	return n
}

func pluralMessages(n int) string {
	if n == 1 {
		return "1 message"
	}
	return fmt.Sprintf("%d messages", n)
}

// inboxTabsGap is the space the list's column puts between its header, the
// tabs and the first day heading.
const inboxTabsGap float32 = 2

func (v *View) buildInboxTabs() {
	v.show(v.showingInboxTabs, func() {
		// The row sits in the list's inset, so the tabs start further in than
		// the row's own padding, and the hairline runs under them.
		ui.Column().Key("mail-inbox-tabs-slot").Style(s.Padding(inboxTabsGap, theme.SpaceS), s.NoShrink(true)).Children(func() {
			ui.Row().Key("mail-inbox-tabs").Style(
				s.Padding(0, theme.SpaceM), s.Height(theme.Length(theme.ControlHeight)),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(theme.Of().Divider),
			).Children(func() {
				components.UnderlineTabs(components.UnderlineTabsSpec{
					ID:       "mail-inbox-view",
					Label:    "Inbox view",
					Selected: v.inboxTabIndex,
					Tabs:     live(v, v.inboxTabSpecs),
				}).OnChange(v.act(func() { v.selectInboxTab(inboxTab(v.inboxTabIndex.Peek())) }))
			})
		})
	})
}

func (v *View) inboxTabSpecs() []components.UnderlineTab {
	tabs := []inboxTab{inboxTabFocused, inboxTabOther}
	specs := make([]components.UnderlineTab, 0, len(tabs))
	for _, tab := range tabs {
		messages := v.inboxTabMessages(tab)
		unread := countUnread(messages)
		specs = append(specs, components.UnderlineTab{
			Label:       tab.label(),
			HasUnread:   tab != v.inboxTab && unread > 0,
			Description: fmt.Sprintf("%s, %d unread", pluralMessages(len(messages)), unread),
		})
	}
	return specs
}

// buildEmptyInboxTab offers the other tab, which always holds the mail, since
// the tabs show only when mail is classified.
func (v *View) buildEmptyInboxTab(tab inboxTab) {
	other := tab.opposite()
	ui.Column().Key("mail-list-empty").Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceS)).Children(func() {
		ui.Text("No " + tab.label() + " messages.").Style(s.TextColor(theme.Of().TextMuted))
		ui.Button("Show " + other.label()).Key("mail-show-" + other.label()).
			OnClick(v.act(func() { v.selectInboxTab(other) }))
	})
}

func (v *View) cachedInferenceClassification(id domainshared.MessageID) (domainmail.InferenceClassification, bool) {
	for _, m := range v.messages {
		if m.ID() == id {
			return m.Metadata().InferenceClassification().Get()
		}
	}
	return 0, false
}

func (v *View) patchCachedInferenceClassification(id domainshared.MessageID, classification domainmail.InferenceClassification) {
	var patch domainmail.MessageMetadataPatch
	patch.SetInferenceClassification(domainshared.Some(classification))
	v.patchCachedMessage(id, patch)
}

func (v *View) inferenceClassificationOf(id domainshared.MessageID) domainmail.InferenceClassification {
	if c, ok := v.cachedInferenceClassification(id); ok {
		return c
	}
	return domainmail.InferenceClassificationFocused
}

// buildInferenceClassificationBadge names the view a message is in only where
// the tabs do not, as in search results or after a move to the other view.
func (v *View) buildInferenceClassificationBadge(id domainshared.MessageID) {
	p := theme.Of()
	v.show(func() bool {
		classification, known := v.cachedInferenceClassification(id)
		if !known || !v.showsClassificationFor(id) {
			return false
		}
		return !v.showingInboxTabs() || v.inboxTab.classification() != classification
	}, func() {
		ui.Badge(live(v, func() string { return "In " + v.inferenceClassificationOf(id).String() })).
			Style(s.Background(p.Muted), s.TextColor(p.Text))
	})
}

func (v *View) showsClassificationFor(id domainshared.MessageID) bool {
	return v.mailCaps().Supports(domainaccount.MailActionSetInferenceClassification) &&
		v.selectedFolderIsInbox() && v.selectedMessageIsCached(id)
}

func (v *View) classificationCommands(pane *readerPane, msgID domainshared.MessageID) []components.Command {
	if !v.showsClassificationFor(msgID) {
		return nil
	}
	if _, known := v.cachedInferenceClassification(msgID); !known && !v.inboxHasClassification() {
		return nil
	}
	target, _ := v.inferenceClassificationOf(msgID).Opposite()
	name := target.String()
	pending := v.classificationFeedback.kind == writePending && v.classificationFeedback.messageID == msgID
	moveLabel, alwaysLabel := "Move to "+name, "Always move to "+name
	if pending {
		moveLabel, alwaysLabel = "Moving to "+name+"…", "Updating rule…"
	}
	disabled := v.selectedFolder == nil || !v.canUpdateMessageIn(*v.selectedFolder, domainaccount.MailActionSetInferenceClassification)
	alwaysDisabled, alwaysTip := disabled, ""
	if !pane.senderCanBeReclassified() {
		alwaysDisabled, alwaysTip = true, "This message has no sender address to build a rule from."
	}
	return []components.Command{
		{
			ID:        "message-move-to-" + name,
			Label:     moveLabel,
			Icon:      icons.Inbox,
			Secondary: true,
			Disabled:  disabled,
			OnClick:   func() { v.updateSelectedInferenceClassification(pane, target, false) },
		},
		{
			ID:        "message-always-" + name,
			Label:     alwaysLabel,
			Icon:      icons.Inbox,
			Tooltip:   alwaysTip,
			Secondary: true,
			Disabled:  alwaysDisabled,
			OnClick:   func() { v.updateSelectedInferenceClassification(pane, target, true) },
		},
	}
}

func (p *readerPane) senderCanBeReclassified() bool {
	if p.detail.kind != detailOpened {
		return false
	}
	mailbox, ok := p.detail.opened.Message().Metadata().Origin().ClassificationSender()
	if !ok {
		return false
	}
	_, err := domainmail.ParseRecipient(mailbox.Address())
	return err == nil
}

// updateSelectedInferenceClassification sends each request once. With
// senderRule it also saves a rule for the sender.
func (v *View) updateSelectedInferenceClassification(pane *readerPane, target domainmail.InferenceClassification, senderRule bool) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetInferenceClassification) || !v.selectedFolderIsInbox() {
		return
	}
	msgID, ok := pane.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) || (senderRule && !pane.senderCanBeReclassified()) {
		return
	}

	progress := "Moving the message to " + target.String() + "…"
	if senderRule {
		progress = "Moving the message and saving the rule…"
	}
	v.messageUpdateActive = true
	v.classificationFeedback = messageWriteStatus{kind: writePending, messageID: msgID, message: progress}
	workflow := v.workflow
	ctx := v.rootCtx
	go func() {
		var result classificationResult
		if senderRule {
			outcome, err := workflow.ReclassifySender(ctx, folder, msgID, target)
			result = classificationResult{err: err, moved: outcome.MessageUpdated, cacheErr: outcome.MessageCacheErr, ruleSaved: outcome.OverrideSaved}
		} else {
			outcome, err := workflow.SetMessageInferenceClassification(ctx, folder, msgID, target)
			result = classificationResult{err: err, moved: err == nil, cacheErr: outcome.CacheErr}
		}
		writeReq, reqErr := workflow.FolderWriteSyncRequired(ctx, folder)
		if reqErr != nil {
			writeReq = true
		}
		v.postUI(func() { v.finishInferenceClassification(folder, msgID, target, senderRule, pane, writeReq, result) })
	}()
}

// classificationResult's moved is true once the provider confirmed the message
// write.
type classificationResult struct {
	err       error
	moved     bool
	cacheErr  error
	ruleSaved bool
}

func (v *View) finishInferenceClassification(
	folder domainmail.FolderReference,
	msgID domainshared.MessageID,
	target domainmail.InferenceClassification,
	senderRule bool,
	pane *readerPane,
	writeReq bool,
	r classificationResult,
) {
	v.messageUpdateActive = false
	if v.selectedFolder == nil || *v.selectedFolder != folder {
		v.classificationFeedback = messageWriteStatus{}
		return
	}
	v.folderWriteSyncReq = writeReq
	name := target.String()
	if r.moved {
		v.patchCachedInferenceClassification(msgID, target)
	}
	if !r.moved {
		v.classificationFeedback = messageWriteStatus{
			kind:      writeFailed,
			messageID: msgID,
			message:   classificationFailureMessage(name, r.err),
			isAlert:   true,
			allowPerm: errors.Is(r.err, appshared.ErrAccessDenied),
			persist:   persistentFailure(r.err),
		}
		v.keepClassificationInWindow(pane)
		return
	}

	text := "Moved to " + name + "."
	alert := false
	switch {
	case senderRule && r.ruleSaved:
		text += " Future messages from this sender go to " + name + "."
	case senderRule && appshared.OutcomeUnknown(r.err, appmail.ErrSenderClassificationOutcomeUnknown):
		text = "Moved to " + name + ", but " + senderRuleUnsure + "."
		alert = true
	case senderRule:
		text = "Moved to " + name + ", but " + senderRuleNotSaved + "."
		alert = true
	}
	if r.cacheErr != nil {
		text += " Sync this folder to update the list."
	}
	allowPerm := senderRule && errors.Is(r.err, appshared.ErrAccessDenied)

	if v.showingInboxTabs() && !v.inboxTab.holds(domainshared.Some(target)) && !alert && !allowPerm && r.cacheErr == nil {
		v.classificationFeedback = messageWriteStatus{}
		v.clearDetailOf(msgID)
		v.notify(components.StatusToastSpec{
			Kind:        components.StatusSuccess,
			Message:     text,
			ActionLabel: "Show " + name,
			OnAction:    func() { v.selectInboxTab(tabFor(target)) },
		})
		return
	}
	// The completion card is the main reader's. A move that started in a window,
	// or a result that comes while Mail is hidden, shows in the inline notice of
	// the window that asked.
	cardHere := !pane.isPopout && !v.hidden
	if v.showingInboxTabs() && !v.inboxTab.holds(domainshared.Some(target)) && cardHere {
		v.classificationFeedback = messageWriteStatus{}
		if id, ok := v.mainReader.selectedMessageID(); !ok || id != msgID {
			// A completion card must not replace a different message.
			kind := components.StatusSuccess
			if alert || allowPerm {
				kind = components.StatusError
			}
			v.notify(components.StatusToastSpec{Kind: kind, Message: text})
			return
		}
		v.mainReader.reset(messageDetailState{
			kind:             detailClassificationCompleted,
			destinationLabel: name,
			completionText:   text,
			completionAlert:  alert,
			completionPerm:   allowPerm,
		})
		return
	}
	kind := writeConfirmed
	switch {
	case alert:
		kind = writeFailed
	case r.cacheErr != nil:
		kind = writeConfirmedNeedsSync
	}
	v.classificationFeedback = messageWriteStatus{kind: kind, messageID: msgID, message: text, isAlert: alert, allowPerm: allowPerm, persist: alert}
	if kind != writeConfirmed {
		v.keepClassificationInWindow(pane)
	}
}

func (v *View) keepClassificationInWindow(pane *readerPane) {
	if pane.closed {
		v.classificationFeedback = messageWriteStatus{}
	} else if pane.isPopout {
		v.classificationFeedback.reader = pane
	}
}

func classificationFailureMessage(name string, err error) string {
	switch {
	case errors.Is(err, appshared.ErrAccessDenied):
		return "The mail server denied the change. Review mail permissions or your organization's access policies."
	case errors.Is(err, appshared.ErrSignInRequired):
		return "Your account sign-in needs attention. Open Accounts in Settings and reconnect."
	case errors.Is(err, appshared.ErrRateLimited):
		return "The mail server asked Einfach Mail to wait before retrying. Try again later."
	case errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown):
		return "This message may have moved to " + name + ". Sync this folder before trying again."
	case errors.Is(err, appmail.ErrSenderNotReclassifiable):
		return "This message has no sender address to build a rule from."
	case errors.Is(err, appmail.ErrFolderSyncRequired):
		return "Sync this folder before changing message state again."
	case errors.Is(err, appmail.ErrAccountSyncRequired):
		return accountSyncRequiredMessage
	case errors.Is(err, appshared.ErrServiceUnavailable):
		return "Couldn't move the message to " + name + ". Check your connection and try again."
	default:
		return "Couldn't move the message to " + name + ". Sync mail and try again."
	}
}

func (v *View) buildClassificationCompleted(pane *readerPane) {
	done := pane.detail
	ui.Column().Key("message-classification-completed").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceM), s.Padding(theme.SpaceL)).Role(ui.RoleStatus).Children(func() {
		text := ui.Text(done.completionText)
		if done.completionAlert {
			text.Style(s.TextColor(theme.Of().Warning.Base))
		}
		label := done.destinationLabel
		ui.Button("Show " + label).Key("show-moved-inbox-tab").OnClick(v.act(func() {
			if label == inboxTabOther.label() {
				v.selectInboxTab(inboxTabOther)
			} else {
				v.selectInboxTab(inboxTabFocused)
			}
			pane.reset(messageDetailState{kind: detailEmpty})
		}))
		if done.completionPerm && v.canReviewMailWritePermission() {
			ui.Button("Review mail permissions…").Key("review-classification-permission").OnClick(v.act(v.requestMailWritePermission))
		}
	})
}
