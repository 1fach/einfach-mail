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

// inboxTab is the Inbox view the user chose: the server sorts Inbox mail into
// Focused or Other, and a message it has not classified stays in Focused.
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

// holds reports whether a message with the given classification belongs to
// the tab. An unclassified message is never hidden, so it counts as Focused.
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

// showingInboxTabs reports whether the list is split into Focused and Other.
// The tabs need the capability, the Inbox, and at least one Inbox message the
// server classified: Graph has no switch that says Focused Inbox is on, so a
// classification is the only sign. Search results are never split.
func (v *View) showingInboxTabs() bool {
	if v.search.shown || !v.mailCaps().Supports(domainaccount.MailActionSetInferenceClassification) || !v.selectedFolderIsInbox() {
		return false
	}
	return v.inboxHasClassification()
}

// inboxHasClassification reports whether the server classified any cached
// message of the folder on screen.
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
	v.resetDetail(messageDetailState{kind: detailEmpty})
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

func (v *View) buildInboxTabs(p theme.Palette) {
	if !v.showingInboxTabs() {
		return
	}
	tabs := []inboxTab{inboxTabFocused, inboxTabOther}
	specs := make([]components.UnderlineTab, 0, len(tabs))
	for _, tab := range tabs {
		messages := v.inboxTabMessages(tab)
		unread := countUnread(messages)
		specs = append(specs, components.UnderlineTab{
			Label: tab.label(),
			// A tab the user is not on says it holds mail they have not read.
			HasUnread:   tab != v.inboxTab && unread > 0,
			Description: fmt.Sprintf("%s, %d unread", pluralMessages(len(messages)), unread),
		})
	}
	selected := int(v.inboxTab)
	ui.Row().Key("mail-inbox-tabs").Style(s.Padding(0, theme.SpaceM, 0, theme.SpaceM), s.NoShrink(true)).Children(func() {
		tabList := components.UnderlineTabs(components.UnderlineTabsSpec{
			ID:       "mail-inbox-view",
			Label:    "Inbox view",
			Selected: &selected,
			Tabs:     specs,
		})
		// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
		if tabList.Changed() {
			v.selectInboxTab(tabs[selected])
		}
	})
}

// buildEmptyInboxTab says an Inbox tab is empty and offers the other one,
// which always holds the mail, since the tabs show only when mail is classified.
func (v *View) buildEmptyInboxTab(p theme.Palette) {
	other := v.inboxTab.opposite()
	ui.Column().Key("mail-list-empty").Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceS)).Children(func() {
		// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Textf("No %s messages.", v.inboxTab.label()).Style(s.TextColor(p.TextMuted))
		ui.Button("Show " + other.label()).Key("mail-show-" + other.label()).
			OnClick(func() { v.selectInboxTab(other) })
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

// inferenceClassificationOf is the Focused or Other view a message sits in.
func (v *View) inferenceClassificationOf(id domainshared.MessageID) domainmail.InferenceClassification {
	if c, ok := v.cachedInferenceClassification(id); ok {
		return c
	}
	return domainmail.InferenceClassificationFocused
}

// buildInferenceClassificationBadge names the Inbox view of the opened message.
func (v *View) buildInferenceClassificationBadge(p theme.Palette, id domainshared.MessageID) {
	classification, known := v.cachedInferenceClassification(id)
	if !known || !v.showsClassificationFor(id) {
		return
	}
	// TODO(mygo 1.0): .Background(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .TextColor(p.Text) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Badge("In "+classification.String()).Style(s.Background(p.Muted), s.TextColor(p.Text))
}

func (v *View) showsClassificationFor(id domainshared.MessageID) bool {
	return v.mailCaps().Supports(domainaccount.MailActionSetInferenceClassification) &&
		v.selectedFolderIsInbox() && v.selectedMessageIsCached(id)
}

// classificationCommands are the commands that move the opened message to the
// other Inbox view, once or for every future message from its sender.
func (v *View) classificationCommands(msgID domainshared.MessageID) []components.Command {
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
	if !v.senderCanBeReclassified() {
		alwaysDisabled, alwaysTip = true, "This message has no sender address to build a rule from."
	}
	return []components.Command{
		{
			ID:        "message-move-to-" + name,
			Label:     moveLabel,
			Icon:      icons.Inbox,
			Secondary: true,
			Disabled:  disabled,
			OnClick:   func() { v.updateSelectedInferenceClassification(target, false) },
		},
		{
			ID:        "message-always-" + name,
			Label:     alwaysLabel,
			Icon:      icons.Inbox,
			Tooltip:   alwaysTip,
			Secondary: true,
			Disabled:  alwaysDisabled,
			OnClick:   func() { v.updateSelectedInferenceClassification(target, true) },
		},
	}
}

func (v *View) senderCanBeReclassified() bool {
	if v.detail.kind != detailOpened {
		return false
	}
	mailbox, ok := v.detail.opened.Message().Metadata().Origin().ClassificationSender()
	if !ok {
		return false
	}
	_, err := domainmail.ParseRecipient(mailbox.Address())
	return err == nil
}

// updateSelectedInferenceClassification moves the opened Inbox message to
// target, and with senderRule also saves a rule for its sender. It sends each
// request once.
func (v *View) updateSelectedInferenceClassification(target domainmail.InferenceClassification, senderRule bool) {
	if v.syncStatus.isActive() || v.messageUpdateInProgress() || v.selectedFolder == nil || v.workflow == nil {
		return
	}
	folder := *v.selectedFolder
	if !v.canUpdateMessageIn(folder, domainaccount.MailActionSetInferenceClassification) || !v.selectedFolderIsInbox() {
		return
	}
	msgID, ok := v.selectedMessageID()
	if !ok || !v.selectedMessageIsCached(msgID) || (senderRule && !v.senderCanBeReclassified()) {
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
		v.postUI(func() { v.finishInferenceClassification(folder, msgID, target, senderRule, writeReq, result) })
	}()
}

// classificationResult is what a Focused or Other write reported. moved is
// true once the provider confirmed the message write.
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
		text += " Sync this folder to update the encrypted cache."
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
	if v.showingInboxTabs() && !v.inboxTab.holds(domainshared.Some(target)) {
		v.classificationFeedback = messageWriteStatus{}
		if id, ok := v.selectedMessageID(); !ok || id != msgID {
			// Another message is open here, such as when the move started from
			// the reader window, so its completion card must not replace it.
			kind := components.StatusSuccess
			if alert || allowPerm {
				kind = components.StatusError
			}
			v.notify(components.StatusToastSpec{Kind: kind, Message: text})
			return
		}
		v.resetDetail(messageDetailState{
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
		return "The mail server may have moved this message to " + name + ", but Einfach Mail could not confirm it. Sync this folder before trying again."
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

// buildClassificationCompleted replaces the reader once the opened message
// left the tab the user is on.
func (v *View) buildClassificationCompleted(p theme.Palette) {
	ui.Column().Key("message-classification-completed").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(theme.SpaceM), s.Padding(theme.SpaceL)).Role(ui.RoleStatus).Children(func() {
		text := ui.Text(v.detail.completionText)
		if v.detail.completionAlert {
			// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
			text.TextColor(p.Warning.Base)
		}
		label := v.detail.destinationLabel
		ui.Button("Show " + label).Key("show-moved-inbox-tab").OnClick(func() {
			if label == inboxTabOther.label() {
				v.selectInboxTab(inboxTabOther)
			} else {
				v.selectInboxTab(inboxTabFocused)
			}
			v.resetDetail(messageDetailState{kind: detailEmpty})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if v.detail.completionPerm && v.canReviewMailWritePermission() {
			ui.Button("Review mail permissions…").Key("review-classification-permission").OnClick(v.requestMailWritePermission)
		}
	})
}
