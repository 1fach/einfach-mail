package mail

import (
	"context"
	"errors"
	"fmt"
	"slices"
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
		return "This draft can't be edited here because it has inline images, attached messages or formatting the app would lose. Open it in another mail app."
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

// canSaveDraft is false while a draft that may exist has an unresolved creation
// marker.
func (v *View) canSaveDraft() bool {
	cs := v.composer
	if cs == nil || cs.mode != composerNewMessage ||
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
	// files is what a failed save tried to change in the draft's files.
	files *draftFileAttempt
	// found is the draft read back after a save that stopped early.
	found *foundDraft
}

// foundDraft is a server draft read after a save that stopped, with the marker
// error of that read.
type foundDraft struct {
	loaded    loadedDraft
	markerErr error
}

// draftFileAttempt is what a save had in flight for the draft's files, so that
// a later read of the draft can show which of the picked files already landed.
type draftFileAttempt struct {
	before    []domainmail.Attachment
	additions []domainmail.OutgoingAttachment
	paths     []string
}

// readDraftAdditions reads the picked files off the UI thread. A message is not
// empty when the files cannot be read, and nothing is written then.
func readDraftAdditions(ctx context.Context, files AttachmentFiles, picked []SelectedLocalFile) ([]domainmail.OutgoingAttachment, string) {
	if len(picked) == 0 {
		return nil, ""
	}
	if files == nil {
		return nil, "Attachment file access is unavailable. Nothing was saved."
	}
	additions := make([]domainmail.OutgoingAttachment, 0, len(picked))
	for _, f := range picked {
		att, err := files.ReadAttachment(ctx, f.Path, domainmail.MaxOutgoingAttachmentBytes)
		if err != nil {
			return nil, localAttachmentReadMessage(err)
		}
		additions = append(additions, att)
	}
	return additions, ""
}

// saveDraft sends one request chain and never repeats a step: an uncertain
// create or a stopped save leaves a marker that is settled by reading the
// draft, and an uncertain update leaves the folder marked for the next sync.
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
	bound, source := cs.bound, cs.draft
	picked, removals := slices.Clone(cs.attachments), slices.Clone(cs.removed)
	var update *domainmail.DraftUpdate
	if bound && len(picked) == 0 && len(removals) == 0 {
		u, err := domainmail.NewDraftUpdate(source, content)
		if errors.Is(err, domainmail.ErrDraftUnchanged) {
			v.finishUnchangedDraft(cs)
			return
		}
		if err != nil {
			cs.status, cs.statusErr = composerDraftFailed, err
			return
		}
		update = &u
	}
	cs.inFlight, cs.status, cs.validationErr = true, composerDraftSaving, ""
	workflow, ctx, files := v.workflow, v.rootCtx, v.opts.AttachmentFiles
	go func() {
		additions, invalid := readDraftAdditions(ctx, files, picked)
		if invalid != "" {
			v.postUI(func() { v.refuseDraftSave(cs, invalid) })
			return
		}
		attempt := newDraftFileAttempt(source, picked, additions)
		var res draftWrite
		switch {
		case bound:
			if update == nil {
				u, err := domainmail.NewDraftFilesUpdate(source, content, additions, removals)
				if err != nil {
					v.postUI(func() { v.refuseDraftSave(cs, draftFilesMessage(err)) })
					return
				}
				update = &u
			}
			out, err := workflow.UpdateServerDraft(ctx, *update)
			res = draftWrite{draft: out.Draft, ok: err == nil, cacheErr: out.CacheErr, err: err}
		default:
			out, err := workflow.SaveNewDraft(ctx, content, additions, time.Now())
			res = draftWrite{draft: out.Draft, ok: err == nil, cacheErr: out.MarkerErr, err: err}
		}
		if !res.ok {
			res.files = attempt
		}
		v.settleDraftWrite(ctx, workflow, cs, bound, res)
	}()
}

func newDraftFileAttempt(source domainmail.VersionedServerDraft, picked []SelectedLocalFile, additions []domainmail.OutgoingAttachment) *draftFileAttempt {
	paths := make([]string, len(picked))
	for i, f := range picked {
		paths[i] = f.Path
	}
	return &draftFileAttempt{before: source.Attachments(), additions: additions, paths: paths}
}

// refuseDraftSave stops a save before anything was written.
func (v *View) refuseDraftSave(cs *composerState, msg string) {
	cs.inFlight = false
	if v.composer == cs {
		cs.status, cs.validationErr = composerInvalidDraft, msg
	}
}

// draftFilesMessage words why a set of file changes is not a valid save.
func draftFilesMessage(err error) string {
	switch {
	case errors.Is(err, domainmail.ErrDraftAttachmentUnknown):
		return "A file you removed is no longer on the draft. Reload the draft to continue."
	default:
		return localAttachmentReadMessage(err)
	}
}

// settleDraftWrite runs on the write's goroutine. A save that stopped early
// leaves a marker that names the draft, and the draft is read once so that the
// composer shows what the server holds. The read writes nothing.
func (v *View) settleDraftWrite(ctx context.Context, workflow *appmail.MailWorkflow, cs *composerState, bound bool, res draftWrite) {
	pending, pendingErr := loadPendingDraft(ctx, workflow)
	if res.err != nil && pending != nil && stoppedEarly(res.err) {
		if !bound {
			res.attempt = domainshared.Some(pending.OperationID())
		}
		if _, named := pending.DraftID().Get(); named {
			recovery, err := workflow.RecoverPendingDraftSave(ctx, pending.OperationID())
			if err == nil && recovery.Kind == appmail.DraftRecoveryFound {
				res.found = &foundDraft{loaded: newLoadedDraft(recovery.Draft), markerErr: recovery.MarkerErr}
			}
			pending, pendingErr = loadPendingDraft(ctx, workflow)
		}
	}
	v.postUI(func() {
		v.applyPendingDraft(pending, pendingErr)
		v.finishDraftWrite(cs, res)
	})
}

// stoppedEarly is true for a save that may have written part of what it set out
// to write.
func stoppedEarly(err error) bool {
	return errors.Is(err, appmail.ErrDraftSaveIncomplete) || errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown)
}

// pendingNames reports whether the unresolved save marker is of this draft.
func (v *View) pendingNames(draft domainmail.VersionedServerDraft) bool {
	if v.pendingDraft == nil {
		return false
	}
	id, ok := v.pendingDraft.DraftID().Get()
	return ok && id == draft.MessageID()
}

// finishUnchangedDraft is for a form that holds what the server holds. With a
// stopped save's marker on the draft, the server's draft is what the user
// accepts, so the marker is released once a read confirms it.
func (v *View) finishUnchangedDraft(cs *composerState) {
	if !v.pendingNames(cs.draft) {
		cs.status = composerDraftUnchanged
		return
	}
	held := cs.draft
	cs.inFlight, cs.status, cs.validationErr = true, composerDraftSaving, ""
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		err := workflow.FinishDraftSave(ctx, held)
		pending, pendingErr := loadPendingDraft(ctx, workflow)
		v.postUI(func() {
			v.applyPendingDraft(pending, pendingErr)
			v.finishDraftWrite(cs, draftWrite{draft: held, ok: err == nil, err: err})
		})
	}()
}

func (v *View) finishDraftWrite(cs *composerState, res draftWrite) {
	cs.inFlight = false
	cs.statusErr, cs.statusCacheErr = nil, nil
	if res.ok {
		cs.rebindDraft(res.draft)
		cs.attachments, cs.removed = nil, nil
		cs.serverDirty = true
		cs.status, cs.statusCacheErr = composerDraftSaved, res.cacheErr
		return
	}
	cs.statusErr = res.err
	cs.fileAttempt = res.files
	if found := res.found; found != nil {
		cs.rebindDraft(found.loaded.draft)
		cs.createAttempt = domainshared.None[domainmail.DraftOperationID]()
		cs.serverDirty = true
		cs.status, cs.statusCacheErr = composerDraftIncomplete, found.markerErr
		return
	}
	cs.status = draftFailureStatus(res.err)
	cs.createAttempt = res.attempt
}

// rebindDraft makes draft what the composer saves against. The files of a save
// that stopped, which draft now holds, leave the picked files, and a removal of
// a file the draft no longer holds is done.
func (cs *composerState) rebindDraft(draft domainmail.VersionedServerDraft) {
	files := draft.Attachments()
	if attempt := cs.fileAttempt; attempt != nil {
		landed := domainmail.LandedAdditions(attempt.before, files, attempt.additions)
		cs.attachments = slices.DeleteFunc(slices.Clone(cs.attachments), func(f SelectedLocalFile) bool {
			i := slices.Index(attempt.paths, f.Path)
			return i >= 0 && landed[i]
		})
	}
	cs.fileAttempt = nil
	cs.removed = slices.DeleteFunc(slices.Clone(cs.removed), func(id domainmail.AttachmentID) bool {
		return !slices.ContainsFunc(files, func(a domainmail.Attachment) bool { return a.ID() == id })
	})
	cs.bindDraft(draft)
}

func draftFailureStatus(err error) composerStatus {
	switch {
	case errors.Is(err, appmail.ErrDraftChanged):
		return composerDraftConflict
	case errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown), errors.Is(err, appmail.ErrDraftSaveIncomplete),
		errors.Is(err, appmail.ErrDraftDiscardOutcomeUnknown):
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
	source := cs.draft
	picked, removals := slices.Clone(cs.attachments), slices.Clone(cs.removed)
	var update *domainmail.DraftUpdate
	if len(picked) == 0 && len(removals) == 0 {
		switch u, err := domainmail.NewDraftUpdate(source, content); {
		case err == nil:
			update = &u
		case !errors.Is(err, domainmail.ErrDraftUnchanged):
			cs.status, cs.statusErr = composerDraftFailed, err
			return
		}
	}
	finishFirst := v.pendingNames(source)
	cs.inFlight, cs.status, cs.validationErr = true, composerSending, ""
	workflow, ctx, files := v.workflow, v.rootCtx, v.opts.AttachmentFiles
	go func() {
		draft := source
		saved := draftWrite{draft: source, ok: true}
		additions, invalid := readDraftAdditions(ctx, files, picked)
		if invalid != "" {
			v.postUI(func() { v.refuseDraftSave(cs, invalid) })
			return
		}
		if len(picked) > 0 || len(removals) > 0 {
			u, err := domainmail.NewDraftFilesUpdate(source, content, additions, removals)
			if err != nil {
				v.postUI(func() { v.refuseDraftSave(cs, draftFilesMessage(err)) })
				return
			}
			update = &u
		}
		switch {
		case update != nil:
			out, err := workflow.UpdateServerDraft(ctx, *update)
			saved = draftWrite{draft: out.Draft, ok: err == nil, cacheErr: out.CacheErr, err: err}
			if err != nil {
				saved.files = newDraftFileAttempt(source, picked, additions)
				v.settleDraftWrite(ctx, workflow, cs, true, saved)
				return
			}
			draft = out.Draft
		case finishFirst:
			if err := workflow.FinishDraftSave(ctx, source); err != nil {
				v.settleDraftWrite(ctx, workflow, cs, true, draftWrite{draft: source, err: err})
				return
			}
		}
		outcome, sendErr := workflow.SendSavedDraft(ctx, draft, time.Now())
		pending, found, pendingErr := workflow.LoadPendingSend(ctx)
		v.postUI(func() {
			if saved.ok && v.composer == cs {
				cs.rebindDraft(saved.draft)
				cs.attachments, cs.removed = nil, nil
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
		pending, pendingErr := loadPendingDraft(ctx, workflow)
		v.postUI(func() {
			v.applyPendingDraft(pending, pendingErr)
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
			cs.attachments, cs.removed, cs.fileAttempt = nil, nil, nil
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

func loadPendingDraft(ctx context.Context, workflow *appmail.MailWorkflow) (*domainmail.PendingDraftSave, error) {
	pending, found, err := workflow.LoadPendingDraftSave(ctx)
	if err != nil || !found {
		return nil, err
	}
	return &pending, nil
}

// applyPendingDraft keeps the last known marker for the banner on a failed
// read. The error keeps the recovery offer from saying nothing was sent or saved.
func (v *View) applyPendingDraft(pending *domainmail.PendingDraftSave, err error) {
	v.pendingDraftErr = err
	if err == nil {
		v.pendingDraft = pending
	}
}

// pendingDraftBannerText words the marker for what it knows: a create that may
// have made a draft, or a draft that a save may have left without all its files.
func pendingDraftBannerText(pending *domainmail.PendingDraftSave) string {
	if pending != nil && pending.DraftID().IsSome() {
		return "A draft may be missing files or changes. Check the draft before sending it."
	}
	return "This draft may already be saved. Check Drafts before saving it again."
}

func (v *View) buildPendingDraftBanner(id string) {
	msg := live(v, func() string { return pendingDraftBannerText(v.pendingDraft) })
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
					ui.Button(live(v, func() string { return pendingCheckLabel(v.pendingDraft) })).Key(id + "-check").
						Disabled(live(v, func() bool { return busy() || !v.draftWritesSupported() })).
						OnClick(v.act(v.recoverPendingDraft))
					ui.Button(live(v, func() string { return pendingDismissLabel(v.pendingDraft) })).Key(id + "-dismiss").
						Disabled(live(v, busy)).
						OnClick(v.act(v.dismissPendingDraft))
				})
			})
	})
}

func pendingCheckLabel(pending *domainmail.PendingDraftSave) string {
	if pending != nil && pending.DraftID().IsSome() {
		return "Check draft"
	}
	return "Check Drafts"
}

func pendingDismissLabel(pending *domainmail.PendingDraftSave) string {
	if pending != nil && pending.DraftID().IsSome() {
		return "Keep as is"
	}
	return "Dismiss notice"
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
		recovery, err := workflow.RecoverPendingDraftSave(ctx, operationID)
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
	made := cs != nil && (cs.madeCreate(operationID) || (cs.bound && cs.draft.MessageID() == recovery.Draft.MessageID()))
	foundStatus := composerDraftSaved
	if recovery.StillPending {
		foundStatus = composerDraftIncomplete
	}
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
		v.composer.status, v.composer.statusCacheErr = foundStatus, recovery.MarkerErr
		v.showComposerWhereSeen(v.mainReader)
	case recovery.Kind == appmail.DraftRecoveryFound && made:
		cs.rebindDraft(loaded.draft)
		cs.createAttempt = domainshared.None[domainmail.DraftOperationID]()
		cs.serverDirty = true
		cs.status, cs.statusCacheErr = foundStatus, recovery.MarkerErr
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
		err := workflow.DismissPendingDraftSave(ctx, operationID)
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
			if cs := v.composer; cs != nil && cs.status == composerDraftOutcomeUnknown {
				// The server's draft is taken as it is. A bound composer
				// reloads it, since it may not match what the form shows.
				cs.status = composerDraftNotCreated
				if cs.bound {
					cs.status = composerDraftConflict
				}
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
	case composerDraftIncomplete:
		if cs.statusCacheErr != nil {
			return "The draft is saved without all your changes. Sync mail, then save again to finish.", theme.ToneWarning, true, "", true
		}
		return "The draft is saved without all your changes. Sync mail, then save again to finish.", theme.ToneWarning, true, "", true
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
	case errors.Is(cs.statusErr, appmail.ErrDraftSaveIncomplete):
		return "Some of your changes may not have been saved. Use Check draft to see what the draft holds."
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
	case errors.As(err, &pendingDraft), errors.Is(err, appmail.ErrDraftSaveAlreadyPending):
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
