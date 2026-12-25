package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

const draftBadgeLabel = "Draft"

// draftNotice is the last draft outcome that has no composer to show it. It
// never names a subject, an address or a body.
type draftNotice struct {
	msg   string
	tone  theme.Tone
	icon  *ui.SVG
	alert bool
}

func (n draftNotice) visible() bool { return n.msg != "" }

func (v *View) draftNoticeBar() (components.InfoBarSpec, bool) {
	return components.InfoBarSpec{
		ID:              "mail-draft-notice",
		Tone:            v.draftNotice.tone,
		Icon:            v.draftNotice.icon,
		Message:         v.draftNotice.msg,
		Alert:           v.draftNotice.alert,
		AccessibleLabel: v.draftNotice.msg,
	}, v.draftNotice.visible()
}

func (v *View) draftWritesSupported() bool {
	return v.workflow != nil && v.mailCaps().Supports(domainaccount.MailActionSaveDraft)
}

func (v *View) draftsFolder() (domainmail.FolderReference, bool) {
	for _, f := range v.folders {
		if kind, ok := f.Kind().Get(); ok && kind == domainmail.FolderKindDrafts {
			return f.Reference(), true
		}
	}
	return domainmail.FolderReference{}, false
}

func (v *View) selectedFolderIsDrafts() bool {
	if v.selectedFolder == nil {
		return false
	}
	drafts, ok := v.draftsFolder()
	return ok && drafts == *v.selectedFolder
}

// draftCommands offers only editing, since a draft has nobody to reply to.
func (v *View) draftCommands(pane *readerPane, caps domainaccount.MailCapabilities) []components.Command {
	if !caps.Supports(domainaccount.MailActionSaveDraft) || !v.selectedFolderIsDrafts() {
		return nil
	}
	noPendingSend := v.pendingSendLoaded && v.pendingSend == nil && v.pendingSendErr == nil
	return []components.Command{{
		ID:       "message-edit-draft",
		Label:    "Edit draft",
		Icon:     icons.Compose,
		Disabled: !v.mailWriteAllowed(domainaccount.MailActionSaveDraft) || !noPendingSend || v.draftBusy,
		OnClick:  func() { v.openEditDraft(pane) },
	}}
}

// openEditDraft opens the composer only when the provider says the app can keep
// the whole draft.
func (v *View) openEditDraft(pane *readerPane) {
	if v.focusOpenComposer(pane) || v.draftBusy || !v.draftWritesSupported() || !pane.isDraft() ||
		!v.selectedFolderIsDrafts() || !v.mailWriteAllowed(domainaccount.MailActionSaveDraft) {
		return
	}
	msg := pane.detail.opened.Message()
	if !v.selectedMessageIsCached(msg.ID()) {
		return
	}
	v.draftBusy = true
	v.draftNotice = draftNotice{}
	workflow, ctx := v.workflow, v.rootCtx
	folder, id := msg.Folder(), msg.ID()
	go func() {
		draft, err := workflow.LoadServerDraft(ctx, folder, id)
		loaded := newLoadedDraft(draft)
		v.postUI(func() {
			v.draftBusy = false
			if pane.closed {
				return
			}
			if err != nil {
				if pane.isPopout {
					v.failedIn(pane, draftLoadMessage(err))
				} else {
					v.draftNotice = draftNotice{msg: draftLoadMessage(err), tone: theme.ToneError, icon: authIcon(err), alert: true}
				}
				return
			}
			// A draft asked for in the reading pane is not opened once Mail is
			// hidden: nobody is looking, and it would open a window unasked.
			if v.composer == nil && (pane.isPopout || !v.hidden) {
				v.openBoundComposer(loaded)
				v.showComposerWhereSeen(pane)
			}
		})
	}()
}

func draftLoadMessage(err error) string {
	if errors.Is(err, appmail.ErrDraftNotEditable) {
		return "This draft can't be edited here because it has attachments or formatting the app would lose. Open it in another mail app."
	}
	return draftErrorMessage(err, "The draft could not be opened. Check your connection and try again.")
}

// loadedDraft is a server draft ready for the composer. newLoadedDraft builds
// the editor's text from the paragraphs the workflow read, off the UI thread,
// so a large draft does not stall the window.
type loadedDraft struct {
	draft  domainmail.VersionedServerDraft
	rich   richtext.Text
	isRich bool
}

func newLoadedDraft(draft appmail.EditableDraft) loadedDraft {
	loaded := loadedDraft{draft: draft.VersionedServerDraft}
	if draft.Rich != nil {
		loaded.rich, loaded.isRich = draftEditorText(draft.Rich), true
	}
	return loaded
}

func (v *View) openBoundComposer(loaded loadedDraft) {
	cs := newComposerState(composerNewMessage, v.nextComposerSession())
	cs.bindDraft(loaded.draft)
	cs.fillFromDraft(loaded)
	v.openComposerState(cs)
	cs.chooseSenderOf(loaded.draft.Content())
}

// bindDraft makes a later save update the server draft and a send send it.
func (cs *composerState) bindDraft(draft domainmail.VersionedServerDraft) {
	cs.draft = draft
	cs.bound = true
}

// fillFromDraft shows the draft's text, with its formatting where it has any.
func (cs *composerState) fillFromDraft(loaded loadedDraft) {
	content := loaded.draft.Content()
	cs.to.Set(joinRecipients(content.To()))
	cs.cc.Set(joinRecipients(content.Cc()))
	cs.bcc.Set(joinRecipients(content.Bcc()))
	cs.subject.Set(content.Subject())
	if !loaded.isRich {
		cs.showDraftText(richtext.NewText(content.Body().PlainText()))
		return
	}
	cs.showDraftText(loaded.rich)
}

func (cs *composerState) chooseSenderOf(content domainmail.DraftContent) {
	from, ok := content.From().Get()
	if !ok {
		return
	}
	for _, sender := range cs.verifiedSenders {
		if strings.EqualFold(sender.Value(), from.Value()) {
			cs.fromChoice.Set(sender.Value())
		}
	}
}

// draftFrom keeps the draft's sender when there is no alias support. For the
// primary address, a draft that already carries a sender keeps one, so that
// choosing the primary address changes it only when it was an alias.
func (cs *composerState) draftFrom() domainshared.Option[domainmail.Recipient] {
	if len(cs.verifiedSenders) == 0 {
		if cs.bound {
			return cs.draft.Content().From()
		}
		return domainshared.None[domainmail.Recipient]()
	}
	if from, ok := cs.chosenSender().Get(); ok {
		return domainshared.Some(from)
	}
	if cs.bound {
		if _, has := cs.draft.Content().From().Get(); has {
			return domainshared.Some(cs.verifiedSenders[0])
		}
	}
	return domainshared.None[domainmail.Recipient]()
}

// draftContentFromForm lets a draft lack recipients, a subject and a body, but
// what is there must be valid.
func (cs *composerState) draftContentFromForm(htmlOK bool) (domainmail.DraftContent, string) {
	to, err := parseOptionalRecipients(cs.to.Peek())
	if err != nil {
		return domainmail.DraftContent{}, "Enter valid To email addresses or leave To empty."
	}
	cc, err := parseOptionalRecipients(cs.cc.Peek())
	if err != nil {
		return domainmail.DraftContent{}, "Enter valid Cc email addresses or leave Cc empty."
	}
	bcc, err := parseOptionalRecipients(cs.bcc.Peek())
	if err != nil {
		return domainmail.DraftContent{}, "Enter valid Bcc email addresses or leave Bcc empty."
	}
	body, msg := cs.draftBody(htmlOK)
	if msg != "" {
		return domainmail.DraftContent{}, msg
	}
	content, err := domainmail.NewDraftContent(to, cc, bcc, cs.subject.Peek(), body, cs.draftFrom())
	switch {
	case errors.Is(err, domainmail.ErrInvalidDraftSubject):
		return domainmail.DraftContent{}, "Keep the subject on one line."
	case errors.Is(err, domainmail.ErrTooManyDraftRecipients):
		return domainmail.DraftContent{}, fmt.Sprintf("A draft can list at most %d recipients.", domainmail.MaxDraftRecipients)
	case err != nil:
		return domainmail.DraftContent{}, "The draft is not valid."
	}
	return content, ""
}

// draftBody is the text as plain text, or as rich text where it has formatting,
// as a draft keeps it. A draft the user has not edited keeps the body the
// server has, in the format the server has it, so opening a draft never
// changes it. Text the user edited goes out as plain text once no formatting is
// left in it. It refuses formatting that a draft would not keep in full.
func (cs *composerState) draftBody(htmlOK bool) (domainmail.OutgoingBody, string) {
	if cs.untouched() {
		return cs.draft.Content().Body(), ""
	}
	text := ui.Untrack(cs.doc.Text)
	switch {
	case !hasRichFormatting(text):
		return domainmail.NewPlainOutgoingBody(cleanRichPlainText(text)), ""
	case !htmlOK:
		return domainmail.OutgoingBody{}, formattingRefused
	}
	paragraphs, ok := draftRichParagraphs(text)
	if !ok {
		return domainmail.OutgoingBody{}, "Drafts can't keep images, checklists, tables, colors or alignment. Remove them to save."
	}
	body, err := appmail.NewRichDraftBody(paragraphs)
	switch {
	case errors.Is(err, appmail.ErrRichTextLink):
		return domainmail.OutgoingBody{}, "Links must start with https:// or mailto:."
	case errors.Is(err, domainmail.ErrOutgoingBodyTooLarge):
		return domainmail.OutgoingBody{}, "This draft is too large to save with formatting. Shorten it or right-click and choose Send as plain text."
	case err != nil:
		return domainmail.OutgoingBody{}, "Drafts can't keep some of this text. Remove tabs and special characters to save."
	}
	return body, ""
}

func parseOptionalRecipients(raw string) ([]domainmail.Recipient, error) {
	if strings.TrimSpace(strings.NewReplacer(",", "", ";", "").Replace(raw)) == "" {
		return nil, nil
	}
	return parseRecipientList(raw)
}

// canSaveDraft is false with attachments, and while a draft that may exist has
// an unresolved creation marker.
func (v *View) canSaveDraft() bool {
	cs := v.composer
	if cs == nil || cs.mode != composerNewMessage || len(cs.attachments) > 0 ||
		!v.draftWritesSupported() || !v.canComposerSend() {
		return false
	}
	return cs.bound || v.pendingDraft == nil
}

func (v *View) canDiscardDraft() bool {
	return v.composer != nil && v.composer.bound && v.draftWritesSupported() && v.canComposerSend()
}

type draftWrite struct {
	draft    domainmail.VersionedServerDraft
	ok       bool
	cacheErr error
	err      error
	// attempt is the marker an unknown create left. The workflow allows one
	// marker at a time, so it is this save's own.
	attempt domainshared.Option[domainmail.DraftOperationID]
}

// saveDraft sends one request and never repeats it: an uncertain create leaves
// a marker for Check Drafts, and an uncertain update leaves the folder marked
// for the next sync.
func (v *View) saveDraft() {
	if !v.canSaveDraft() {
		return
	}
	cs := v.composer
	content, msg := cs.draftContentFromForm(v.formattingOn())
	if msg != "" {
		cs.status, cs.validationErr = composerInvalidDraft, msg
		return
	}
	var update domainmail.DraftUpdate
	if cs.bound {
		u, err := domainmail.NewDraftUpdate(cs.draft, content)
		if errors.Is(err, domainmail.ErrDraftUnchanged) {
			cs.status = composerDraftUnchanged
			return
		}
		if err != nil {
			cs.status, cs.statusErr = composerDraftFailed, err
			return
		}
		update = u
	}
	bound := cs.bound
	cs.inFlight, cs.status, cs.validationErr = true, composerDraftSaving, ""
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		var res draftWrite
		if bound {
			out, err := workflow.UpdateServerDraft(ctx, update)
			res = draftWrite{draft: out.Draft, ok: err == nil, cacheErr: out.CacheErr, err: err}
		} else {
			out, err := workflow.SaveNewDraft(ctx, content, time.Now())
			res = draftWrite{draft: out.Draft, ok: err == nil, cacheErr: out.MarkerErr, err: err}
		}
		pending, pendingErr := loadPendingDraft(ctx, workflow)
		if !bound && errors.Is(res.err, appmail.ErrDraftSaveOutcomeUnknown) && pending != nil {
			res.attempt = domainshared.Some(pending.OperationID())
		}
		v.postUI(func() {
			v.applyPendingDraft(pending, pendingErr)
			v.finishDraftWrite(cs, res)
		})
	}()
}

func (v *View) finishDraftWrite(cs *composerState, res draftWrite) {
	cs.inFlight = false
	cs.statusErr, cs.statusCacheErr = nil, nil
	if res.ok {
		cs.bindDraft(res.draft)
		cs.serverDirty = true
		cs.status, cs.statusCacheErr = composerDraftSaved, res.cacheErr
		return
	}
	cs.status, cs.statusErr = draftFailureStatus(res.err), res.err
	cs.createAttempt = res.attempt
}

func draftFailureStatus(err error) composerStatus {
	switch {
	case errors.Is(err, appmail.ErrDraftChanged):
		return composerDraftConflict
	case errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown), errors.Is(err, appmail.ErrDraftDiscardOutcomeUnknown):
		return composerDraftOutcomeUnknown
	default:
		return composerDraftFailed
	}
}

// sendBoundDraft saves unsaved edits first, and a failed save stops the send.
func (v *View) sendBoundDraft() {
	cs := v.composer
	content, msg := cs.draftContentFromForm(v.formattingOn())
	if msg == "" && !content.HasRecipients() {
		msg = "Enter at least one recipient."
	}
	if msg == "" {
		if _, err := domainmail.ParseSubject(content.Subject()); err != nil {
			msg = "Enter a subject."
		}
	}
	if msg != "" {
		cs.status, cs.validationErr = composerInvalidDraft, msg
		return
	}
	var update *domainmail.DraftUpdate
	switch u, err := domainmail.NewDraftUpdate(cs.draft, content); {
	case err == nil:
		update = &u
	case !errors.Is(err, domainmail.ErrDraftUnchanged):
		cs.status, cs.statusErr = composerDraftFailed, err
		return
	}

	draft := cs.draft
	cs.inFlight, cs.status, cs.validationErr = true, composerSending, ""
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		var saved draftWrite
		if update != nil {
			out, err := workflow.UpdateServerDraft(ctx, *update)
			saved = draftWrite{draft: out.Draft, ok: err == nil, cacheErr: out.CacheErr, err: err}
			if err != nil {
				pending, pendingErr := loadPendingDraft(ctx, workflow)
				v.postUI(func() {
					v.applyPendingDraft(pending, pendingErr)
					v.finishDraftWrite(cs, saved)
				})
				return
			}
			draft = out.Draft
		}
		outcome, sendErr := workflow.SendSavedDraft(ctx, draft, time.Now())
		pending, found, pendingErr := workflow.LoadPendingSend(ctx)
		v.postUI(func() {
			if saved.ok && v.composer == cs {
				cs.bindDraft(saved.draft)
			}
			cs.serverDirty = true
			v.finishComposerSend(cs, outcome, sendErr, pending, found, pendingErr)
		})
	}()
}

func (v *View) askDiscardDraft() {
	if v.canDiscardDraft() {
		v.composer.confirmDiscard = true
	}
}

// buildDiscardDraftDialog names no subject or address. Keep editing has the
// focus, so Enter and Escape both keep the draft.
func (v *View) buildDiscardDraftDialog() {
	v.confirm(confirmSpec{
		open:      func() bool { return v.composer != nil && v.composer.confirmDiscard },
		dismissed: func() { v.composer.confirmDiscard = false },
		title:     components.Fixed("Discard this draft?"),
		message:   components.Fixed("The draft is deleted from the server. This cannot be undone."),
		cancel:    "Keep editing",
		action: confirmAction{label: "Discard draft", destructive: true, onClick: v.act(func() {
			cs := v.composer
			if cs == nil || !cs.confirmDiscard {
				return
			}
			cs.confirmDiscard = false
			v.discardDraft(cs)
		})},
	})
}

func (v *View) discardDraft(cs *composerState) {
	if v.composer != cs || !v.canDiscardDraft() {
		return
	}
	id, version := cs.draft.MessageID(), cs.draft.Version()
	cs.inFlight, cs.status, cs.validationErr = true, composerDraftDiscarding, ""
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		out, err := workflow.DiscardServerDraft(ctx, id, version)
		v.postUI(func() {
			cs.inFlight = false
			cs.statusErr, cs.statusCacheErr = nil, nil
			if err != nil {
				cs.status, cs.statusErr = draftFailureStatus(err), err
				return
			}
			cs.serverDirty = true
			cs.status, cs.statusCacheErr = composerDraftDiscarded, out.CacheErr
		})
	}()
}

// reloadDraft is for after the server refused a write because the draft had
// changed.
func (v *View) reloadDraft() {
	cs := v.composer
	if cs == nil || !cs.bound || cs.inFlight || !v.draftWritesSupported() {
		return
	}
	id := cs.draft.MessageID()
	cs.inFlight, cs.status = true, composerDraftSaving
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		draft, err := workflow.ReloadServerDraft(ctx, id)
		loaded := newLoadedDraft(draft)
		v.postUI(func() {
			cs.inFlight = false
			cs.statusErr = nil
			if err != nil {
				cs.status, cs.statusErr = composerDraftFailed, err
				return
			}
			cs.fillFromDraft(loaded)
			cs.bindDraft(loaded.draft)
			cs.chooseSenderOf(loaded.draft.Content())
			cs.status = composerDraftReloaded
		})
	}()
}

func (v *View) closeComposer() {
	cs := v.composer
	if cs == nil || cs.inFlight || v.draftBusy {
		return
	}
	cs.open = false
	v.composer = nil
	v.closeComposerWindow()
	if cs.serverDirty {
		v.Refresh()
	}
}

func loadPendingDraft(ctx context.Context, workflow *appmail.MailWorkflow) (*domainmail.PendingDraftCreation, error) {
	pending, found, err := workflow.LoadPendingDraftCreation(ctx)
	if err != nil || !found {
		return nil, err
	}
	return &pending, nil
}

// applyPendingDraft lets a failed marker read decide nothing: the save itself
// refuses while the cache cannot say no marker is pending.
func (v *View) applyPendingDraft(pending *domainmail.PendingDraftCreation, err error) {
	if err == nil {
		v.pendingDraft = pending
	}
}

func (v *View) buildPendingDraftBanner(id string) {
	const msg = "This draft may already be saved. Check Drafts before saving it again."
	p := theme.Of()
	busy := func() bool { return v.draftBusy || (v.composer != nil && v.composer.inFlight) }
	started := func() string {
		if v.pendingDraft == nil {
			return ""
		}
		return "Started: " + v.pendingDraft.CreatedAt().Format(time.RFC3339)
	}
	v.show(func() bool { return v.pendingDraft != nil }, func() {
		ui.Column().Key(id).
			Role(ui.RoleAlert).
			Label(msg).
			Style(s.Padding(theme.SpaceM), s.Gap(theme.SpaceS), s.Background(p.Muted), s.BorderWidth(1), s.BorderColor(p.Warning.Base), s.Radius(theme.RadiusCard)).
			Children(func() {
				ui.Text(msg)
				ui.Text(live(v, started)).Style(mutedCaption)
				ui.Row().Style(s.Gap(theme.SpaceS), s.Wrap(true)).Children(func() {
					ui.Button("Check Drafts").Key(id + "-check").
						Disabled(live(v, func() bool { return busy() || !v.draftWritesSupported() })).
						OnClick(v.act(v.recoverPendingDraft))
					ui.Button("Dismiss notice").Key(id + "-dismiss").
						Disabled(live(v, busy)).
						OnClick(v.act(v.dismissPendingDraft))
				})
			})
	})
}

// recoverPendingDraft writes nothing to the server.
func (v *View) recoverPendingDraft() {
	if v.pendingDraft == nil || v.draftBusy || v.workflow == nil || (v.composer != nil && v.composer.inFlight) {
		return
	}
	operationID := v.pendingDraft.OperationID()
	v.draftBusy = true
	v.draftNotice = draftNotice{}
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		recovery, err := workflow.RecoverPendingDraftCreation(ctx, operationID)
		loaded := newLoadedDraft(recovery.Draft)
		pending, pendingErr := loadPendingDraft(ctx, workflow)
		v.postUI(func() {
			v.draftBusy = false
			v.applyPendingDraft(pending, pendingErr)
			v.finishRecovery(operationID, recovery, loaded, err)
		})
	}()
}

// finishRecovery binds a found draft to the composer that tried to create it,
// so the next save updates it in place. Another open message is left alone,
// because binding it would let its next save overwrite the found draft. With no
// message open, the found draft opens.
func (v *View) finishRecovery(operationID domainmail.DraftOperationID, recovery appmail.DraftRecovery, loaded loadedDraft, err error) {
	cs := v.composer
	made := cs != nil && cs.madeCreate(operationID)
	retryNote := ""
	if err == nil && recovery.MarkerErr != nil {
		retryNote = " It will be checked again."
	}
	switch {
	case err != nil:
		v.draftNotice = draftNotice{
			msg:   draftErrorMessage(err, "Drafts could not be checked. Try again."),
			tone:  theme.ToneError,
			icon:  authIcon(err),
			alert: true,
		}
	case recovery.Kind == appmail.DraftRecoveryFound && cs == nil:
		v.openBoundComposer(loaded)
		v.composer.serverDirty = true
		v.composer.status, v.composer.statusCacheErr = composerDraftSaved, recovery.MarkerErr
		v.showComposerWhereSeen(v.mainReader)
	case recovery.Kind == appmail.DraftRecoveryFound && made:
		cs.bindDraft(loaded.draft)
		cs.serverDirty = true
		cs.status, cs.statusCacheErr = composerDraftSaved, recovery.MarkerErr
	case recovery.Kind == appmail.DraftRecoveryFound:
		v.draftNotice = draftNotice{msg: "The draft was found in Drafts. Sync mail to list it." + retryNote, tone: theme.ToneSuccess}
	default:
		if made {
			cs.status = composerDraftNotCreated
		}
		v.draftNotice = draftNotice{msg: "No draft was created. You can save it again." + retryNote, tone: theme.ToneInfo}
	}
}

// madeCreate reports whether this message made the create of operationID.
func (cs *composerState) madeCreate(operationID domainmail.DraftOperationID) bool {
	attempt, ok := cs.createAttempt.Get()
	return ok && attempt == operationID
}

// dismissPendingDraft drops the marker on the user's word that they checked
// Drafts.
func (v *View) dismissPendingDraft() {
	if v.pendingDraft == nil || v.draftBusy || v.workflow == nil || (v.composer != nil && v.composer.inFlight) {
		return
	}
	operationID := v.pendingDraft.OperationID()
	v.draftBusy = true
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		err := workflow.DismissPendingDraftCreation(ctx, operationID)
		pending, pendingErr := loadPendingDraft(ctx, workflow)
		v.postUI(func() {
			v.draftBusy = false
			v.applyPendingDraft(pending, pendingErr)
			if err != nil {
				v.draftNotice = draftNotice{
					msg:   draftErrorMessage(err, "The notice could not be dismissed. Try again."),
					tone:  theme.ToneError,
					icon:  authIcon(err),
					alert: true,
				}
				return
			}
			if v.composer != nil && !v.composer.bound && v.composer.status == composerDraftOutcomeUnknown {
				v.composer.status = composerDraftNotCreated
			}
		})
	}()
}

func (v *View) draftStatusDetails(cs *composerState) (msg string, tone theme.Tone, alert bool, actionKind string, ok bool) {
	switch cs.status {
	case composerDraftSaving:
		return "Working on the draft…", theme.ToneInfo, false, "", true
	case composerDraftSaved:
		if cs.statusCacheErr != nil {
			return "The draft is saved on the server. Sync mail to bring Drafts up to date.", theme.ToneWarning, true, "", true
		}
		return "Draft saved on the server.", theme.ToneSuccess, false, "", true
	case composerDraftUnchanged:
		return "The draft already matches the server. There is nothing to save.", theme.ToneInfo, false, "", true
	case composerDraftNotCreated:
		return "No draft was created on the server. You can save it again.", theme.ToneInfo, false, "", true
	case composerDraftReloaded:
		return "The draft was reloaded from the server. Your earlier edits in this window were replaced.", theme.ToneInfo, false, "", true
	case composerDraftFailed:
		return draftErrorMessage(cs.statusErr, "The draft change failed. Your edits remain in this composer."),
			theme.ToneError, true, "", true
	case composerDraftConflict:
		return "This draft was changed somewhere else. Reload it to continue. Your edits here will be replaced.",
			theme.ToneWarning, true, "reload", true
	case composerDraftOutcomeUnknown:
		return draftUnknownMessage(cs), theme.ToneWarning, true, "", true
	case composerDraftDiscarding:
		return "Working on the draft…", theme.ToneInfo, false, "", true
	case composerDraftDiscarded:
		if cs.statusCacheErr != nil {
			return "The draft was discarded on the server. Sync mail to bring Drafts up to date.", theme.ToneWarning, true, "", true
		}
		return "Draft discarded.", theme.ToneSuccess, false, "", true
	}
	return "", theme.ToneInfo, false, "", false
}

func draftUnknownMessage(cs *composerState) string {
	switch {
	case errors.Is(cs.statusErr, appmail.ErrDraftDiscardOutcomeUnknown):
		return "This draft may have been discarded. Sync mail, then check Drafts."
	case cs.bound:
		return "Your changes may have been saved. Sync mail, then open the draft to check."
	default:
		return "This draft may already be saved. Use Check Drafts before saving it again."
	}
}

// draftErrorMessage includes no subject, address or body. fallback words the
// failures the user cannot act on.
func draftErrorMessage(err error, fallback string) string {
	var pendingDraft *appmail.PendingDraftResolutionRequiredError
	var rejected *appmail.RejectedDraftNeedsResolutionError
	switch {
	case errors.As(err, &rejected):
		return "The draft was not saved. Use Check Drafts before trying again."
	case errors.As(err, &pendingDraft), errors.Is(err, appmail.ErrDraftCreationAlreadyPending):
		return "An earlier draft save needs review. Use Check Drafts before saving again."
	case errors.Is(err, appmail.ErrDraftNotEditable):
		return "This draft can't be edited here because it has parts the app would lose. Open it in another mail app."
	case errors.Is(err, appmail.ErrMailboxFull):
		return mailboxFullDraftMessage
	case errors.Is(err, appmail.ErrDraftSaveRejected):
		return "The mail service rejected the draft. Nothing was changed. Check the recipients and subject."
	case errors.Is(err, appmail.ErrDraftDiscardRejected):
		return "The mail service refused to discard the draft. It is still in Drafts."
	case errors.Is(err, appmail.ErrSenderRejected), errors.Is(err, appmail.ErrSenderNotAllowed):
		return "The account cannot save a draft from that address. Choose another From address."
	case errors.Is(err, appshared.ErrAccessDenied), errors.Is(err, appshared.ErrSignInRequired),
		errors.Is(err, appshared.ErrRateLimited), errors.Is(err, appmail.ErrAccountSyncRequired),
		errors.Is(err, appmail.ErrFolderSyncRequired), errors.Is(err, appshared.ErrUnsupportedOperation),
		errors.Is(err, appmail.ErrMessageNotCached), errors.Is(err, appshared.ErrCacheUnavailable),
		errors.Is(err, appshared.ErrCacheInUse), errors.Is(err, appshared.ErrOperationInProgress):
		return mailErrorMessage(err)
	default:
		return fallback
	}
}
