package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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

const draftBadgeLabel = "Draft"

// draftNotice is the last draft outcome that has no composer to show it. It
// never names a subject, an address or a body.
type draftNotice struct {
	msg   string
	tone  theme.Tone
	alert bool
}

func (n draftNotice) visible() bool { return n.msg != "" }

func (v *View) buildDraftNotice() {
	if !v.draftNotice.visible() {
		return
	}
	components.InfoBar(components.InfoBarSpec{
		ID:              "mail-draft-notice",
		Tone:            v.draftNotice.tone,
		Message:         v.draftNotice.msg,
		Alert:           v.draftNotice.alert,
		AccessibleLabel: v.draftNotice.msg,
	})
}

// draftWritesSupported reports whether the account can keep drafts on the
// server and the view can ask it to.
func (v *View) draftWritesSupported() bool {
	return v.workflow != nil && v.mailCaps().Supports(domainaccount.MailActionSaveDraft)
}

// selectedMessageIsDraft is true only when the server says the open message
// is an unsent draft; an unknown flag keeps the ordinary message commands.
func (v *View) selectedMessageIsDraft() bool {
	if v.detail.kind != detailOpened {
		return false
	}
	isDraft, known := v.detail.opened.Message().Metadata().IsDraft().Get()
	return known && isDraft
}

// draftsFolder is the visible Drafts folder, if the folder list has one.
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

// draftCommands are the commands of an open draft. A draft has nobody to
// reply to, so it offers editing, and only in the Drafts folder of an account
// that can save drafts.
func (v *View) draftCommands(caps domainaccount.MailCapabilities) []components.Command {
	if !caps.Supports(domainaccount.MailActionSaveDraft) || !v.selectedFolderIsDrafts() {
		return nil
	}
	noPendingSend := v.pendingSendLoaded && v.pendingSend == nil && v.pendingSendErr == nil
	return []components.Command{{
		ID:       "message-edit-draft",
		Label:    "Edit draft",
		Icon:     icons.Compose,
		Disabled: !v.mailWriteAllowed(domainaccount.MailActionSaveDraft) || !noPendingSend || v.draftBusy,
		OnClick:  v.openEditDraft,
	}}
}

// openEditDraft reads the open draft from the server. The read changes
// nothing; the composer opens only when the provider says the app can keep
// the whole draft.
func (v *View) openEditDraft() {
	if v.focusOpenComposer() || v.draftBusy || !v.draftWritesSupported() || !v.selectedMessageIsDraft() ||
		!v.selectedFolderIsDrafts() || !v.mailWriteAllowed(domainaccount.MailActionSaveDraft) {
		return
	}
	msg := v.detail.opened.Message()
	if !v.selectedMessageIsCached(msg.ID()) {
		return
	}
	v.draftBusy = true
	v.draftNotice = draftNotice{}
	workflow, ctx := v.workflow, v.rootCtx
	folder, id := msg.Folder(), msg.ID()
	go func() {
		draft, err := workflow.LoadServerDraft(ctx, folder, id)
		v.postUI(func() {
			v.draftBusy = false
			if err != nil {
				v.draftNotice = draftNotice{msg: draftLoadMessage(err), tone: theme.ToneError, alert: true}
				return
			}
			if v.composer == nil {
				v.openBoundComposer(draft)
			}
		})
	}()
}

func draftLoadMessage(err error) string {
	if errors.Is(err, appmail.ErrDraftNotEditable) {
		return "This draft can't be edited here because it has attachments, rich formatting or other parts the app would lose. Open it in another mail app."
	}
	return draftErrorMessage(err, "The draft could not be opened. Check your connection and try again.")
}

// openBoundComposer opens a composer on a draft the server holds.
func (v *View) openBoundComposer(draft domainmail.VersionedServerDraft) {
	st := composerState{open: true, mode: composerNewMessage, session: v.nextComposerSession()}
	st.bindDraft(draft)
	st.fillFromDraft(draft.Content())
	v.openComposerState(st)
	v.composer.chooseSenderOf(draft.Content())
}

// bindDraft ties the composer to a draft on the server. From now on a save
// updates that draft and a send sends it.
func (cs *composerState) bindDraft(draft domainmail.VersionedServerDraft) {
	cs.leaveRichMode()
	cs.draft = draft
	cs.bound = true
}

func (cs *composerState) fillFromDraft(content domainmail.DraftContent) {
	cs.leaveRichMode()
	cs.to = joinRecipients(content.To())
	cs.cc = joinRecipients(content.Cc())
	cs.bcc = joinRecipients(content.Bcc())
	cs.subject = content.Subject()
	cs.body = content.Body().Value()
}

// chooseSenderOf points the From picker at the sender a loaded draft has,
// when that is an address the account may send from.
func (cs *composerState) chooseSenderOf(content domainmail.DraftContent) {
	from, ok := content.From().Get()
	if !ok {
		return
	}
	for _, sender := range cs.verifiedSenders {
		if strings.EqualFold(sender.Value(), from.Value()) {
			cs.fromChoice = sender.Value()
		}
	}
}

// draftFrom is the sender the draft is saved with. With no alias support the
// draft keeps the sender it has. For the primary address a draft that already
// carries a sender keeps one, so that choosing the primary address changes it
// only when it was an alias.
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

// draftContentFromForm reads the composer's fields as a draft. A draft may
// lack recipients, a subject and a body, but what is there must be valid.
func (cs *composerState) draftContentFromForm() (domainmail.DraftContent, string) {
	to, err := parseOptionalRecipients(cs.to)
	if err != nil {
		return domainmail.DraftContent{}, "Enter valid To email addresses or leave To empty."
	}
	cc, err := parseOptionalRecipients(cs.cc)
	if err != nil {
		return domainmail.DraftContent{}, "Enter valid Cc email addresses or leave Cc empty."
	}
	bcc, err := parseOptionalRecipients(cs.bcc)
	if err != nil {
		return domainmail.DraftContent{}, "Enter valid Bcc email addresses or leave Bcc empty."
	}
	content, err := domainmail.NewDraftContent(to, cc, bcc, cs.subject, domainmail.NewPlainTextBody(cs.body), cs.draftFrom())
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

func parseOptionalRecipients(raw string) ([]domainmail.Recipient, error) {
	if strings.TrimSpace(strings.NewReplacer(",", "", ";", "").Replace(raw)) == "" {
		return nil, nil
	}
	return parseRecipientList(raw)
}

// canSaveDraft is true when Save draft can run. A server draft is plain text,
// so it is held back in Rich text mode. Another save of a draft that may exist
// is held until its creation marker is resolved.
func (v *View) canSaveDraft() bool {
	cs := v.composer
	if cs == nil || cs.mode != composerNewMessage || cs.richMode || len(cs.attachments) > 0 || !v.draftWritesSupported() || !v.canComposerSend() {
		return false
	}
	return cs.bound || v.pendingDraft == nil
}

func (v *View) canDiscardDraft() bool {
	return v.composer != nil && v.composer.bound && v.draftWritesSupported() && v.canComposerSend()
}

// draftWrite is what one draft request returned.
type draftWrite struct {
	draft    domainmail.VersionedServerDraft
	ok       bool
	cacheErr error
	err      error
}

// saveDraft creates the draft on the server, or updates the one the composer
// is bound to. It sends one request and never repeats it: an uncertain create
// leaves a marker for Check Drafts, an uncertain update leaves the folder
// marked for the next sync.
func (v *View) saveDraft() {
	if !v.canSaveDraft() {
		return
	}
	cs := v.composer
	content, msg := cs.draftContentFromForm()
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
		v.postUI(func() {
			v.applyPendingDraft(pending, pendingErr)
			v.finishDraftWrite(cs, res)
		})
	}()
}

// finishDraftWrite records the outcome of a save in cs.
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
}

// draftFailureStatus maps a failed draft request to the composer's status.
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

// sendBoundDraft sends the draft the composer is bound to. Edits not yet on
// the server are saved first, and any failure of that save stops the send.
func (v *View) sendBoundDraft() {
	cs := v.composer
	content, msg := cs.draftContentFromForm()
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

// buildDiscardDraftDialog asks before deleting a draft from the server. MyGo
// focuses the last button that is not destructive, so Enter and Escape both
// keep the draft. The title names no subject and no address.
func (v *View) buildDiscardDraftDialog() {
	cs := v.composer
	if cs == nil || !cs.confirmDiscard {
		return
	}
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep cs.confirmDiscard in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch ui.AlertDialogWith(&cs.confirmDiscard, "Discard this draft?",
		"The draft is deleted from the server. This cannot be undone.",
		ui.AlertButton{Label: "Keep editing"}, ui.AlertButton{Label: "Discard draft", Destructive: true}) {
	case 1:
		v.discardDraft(cs)
	}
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

// reloadDraft replaces the composer's content with the draft the server holds
// now, after the server refused a write because the draft had changed.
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
		v.postUI(func() {
			cs.inFlight = false
			cs.statusErr = nil
			if err != nil {
				cs.status, cs.statusErr = composerDraftFailed, err
				return
			}
			cs.bindDraft(draft)
			cs.fillFromDraft(draft.Content())
			cs.chooseSenderOf(draft.Content())
			cs.status = composerDraftReloaded
		})
	}()
}

// closeComposer closes the composer. A composer that changed the server's
// drafts asks for a sync, so the lists catch up with what it wrote.
func (v *View) closeComposer() {
	cs := v.composer
	if cs == nil || cs.inFlight {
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

// applyPendingDraft takes a marker read. A failed read decides nothing: the
// save itself refuses while the cache cannot say no marker is pending.
func (v *View) applyPendingDraft(pending *domainmail.PendingDraftCreation, err error) {
	if err == nil {
		v.pendingDraft = pending
	}
}

// buildPendingDraftBanner explains an unresolved draft creation and offers its
// two exits: check Drafts for the draft, or dismiss the notice after checking
// by hand. id keys the banner, so the composer and the page can both show it.
func (v *View) buildPendingDraftBanner(id string) {
	if v.pendingDraft == nil {
		return
	}
	p := theme.Of()
	msg := "A draft save may have created a draft on the server. Check Drafts before saving it again. The app does not retry it."
	busy := v.draftBusy || (v.composer != nil && v.composer.inFlight)
	// TODO(mygo 1.0): .Background(p.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	// TODO(mygo 1.0): .Border(p.Warning.Base) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.BorderWidth(func() … {…}), s.BorderColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Key(id).
		Role(ui.RoleAlert).
		Label(msg).
		Style(s.Padding(theme.SpaceM), s.Gap(theme.SpaceS), s.Background(p.Muted), s.BorderWidth(1), s.BorderColor(p.Warning.Base), s.Radius(theme.RadiusCard)).
		Children(func() {
			ui.Text(msg)
			// TODO(mygo 1.0): .TextColor(p.TextMuted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text("Started: "+v.pendingDraft.CreatedAt().Format(time.RFC3339)).
				Style(s.FontSize(theme.Caption()), s.TextColor(p.TextMuted))
			ui.Row().Style(s.Gap(theme.SpaceS), s.Wrap(true)).Children(func() {
				ui.Button("Check Drafts").Key(id + "-check").
					Disabled(busy || !v.draftWritesSupported()).
					OnClick(v.recoverPendingDraft)
				ui.Button("Dismiss notice").Key(id + "-dismiss").
					Disabled(busy).
					OnClick(v.dismissPendingDraft)
			})
		})
}

// recoverPendingDraft looks in Drafts for the draft the uncertain create
// tagged. Nothing is written to the server.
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
		pending, pendingErr := loadPendingDraft(ctx, workflow)
		v.postUI(func() {
			v.draftBusy = false
			v.applyPendingDraft(pending, pendingErr)
			v.finishRecovery(recovery, err)
		})
	}()
}

// finishRecovery shows what Check Drafts found. A found draft binds to the
// composer that tried to create it, so the next save updates it in place.
func (v *View) finishRecovery(recovery appmail.DraftRecovery, err error) {
	cs := v.composer
	markerNote := ""
	if err == nil && recovery.MarkerErr != nil {
		markerNote = " The local marker could not be cleared and will be checked again."
	}
	switch {
	case err != nil:
		v.draftNotice = draftNotice{
			msg:   draftErrorMessage(err, "Drafts could not be checked. The marker is kept, so you can try again."),
			tone:  theme.ToneError,
			alert: true,
		}
	case recovery.Kind == appmail.DraftRecoveryFound && cs == nil:
		v.openBoundComposer(recovery.Draft)
		v.composer.serverDirty = true
		v.composer.status, v.composer.statusCacheErr = composerDraftSaved, recovery.MarkerErr
	case recovery.Kind == appmail.DraftRecoveryFound && !cs.bound:
		cs.bindDraft(recovery.Draft)
		cs.serverDirty = true
		cs.status, cs.statusCacheErr = composerDraftSaved, recovery.MarkerErr
	case recovery.Kind == appmail.DraftRecoveryFound:
		v.draftNotice = draftNotice{msg: "The draft was found in Drafts. Sync mail to list it." + markerNote, tone: theme.ToneSuccess}
	default:
		if cs != nil && !cs.bound {
			cs.status = composerDraftNotCreated
		}
		v.draftNotice = draftNotice{msg: "No draft was created. You can save it again." + markerNote, tone: theme.ToneInfo}
	}
}

// dismissPendingDraft drops the marker after the user checked Drafts by hand.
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

// draftStatusDetails words the composer statuses that draft work adds. ok is
// false for every other status.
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
		return "This draft changed on the server since it was opened here. Nothing was changed. Reload it to continue; your edits in this window will be replaced.",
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
		return "The draft discard outcome is unknown. The app will not retry it. Sync mail, then check Drafts."
	case cs.bound:
		return "The draft change outcome is unknown. The app will not retry it. Sync mail, then open the draft from Drafts to check it."
	default:
		return "The draft save outcome is unknown. A draft may exist in Drafts. Use Check Drafts before saving it again. The app will not retry it."
	}
}

// draftErrorMessage words a draft failure without any subject, address or
// body. fallback words the failures the user cannot act on.
func draftErrorMessage(err error, fallback string) string {
	var pendingDraft *appmail.PendingDraftResolutionRequiredError
	var rejected *appmail.RejectedDraftNeedsResolutionError
	switch {
	case errors.As(err, &rejected):
		return "The mail service rejected the draft, but the local save marker could not be cleared. Use Check Drafts to clear it."
	case errors.As(err, &pendingDraft), errors.Is(err, appmail.ErrDraftCreationAlreadyPending):
		return "An earlier draft save needs review. Use Check Drafts before saving again."
	case errors.Is(err, appmail.ErrDraftNotEditable):
		return "This draft can't be edited here because it has parts the app would lose. Open it in another mail app."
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
