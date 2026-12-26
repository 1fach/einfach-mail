package mail

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

const (
	// defaultRecoveryDelay is how long the message rests before it is kept.
	defaultRecoveryDelay = 3 * time.Second
	// recoveryFlushTimeout bounds the one write that waits for the app to quit
	// or for a sign-out to begin, where nothing may be left to retry it.
	recoveryFlushTimeout = 2 * time.Second

	recoveryFilesLost = "Some files could not be attached again."
	recoveryTextLost  = "The text of the message could not be restored."
)

// recoveryState keeps the message being written in the account's encrypted
// cache, so that a logout, a shutdown or a crash does not lose it. The view's
// main thread owns every field.
//
// The snapshot is made from the composer when it is written, never kept in
// step with it: trackRecovery and the input watchers say that something may
// have changed, and settleRecovery decides what the cache should hold. The
// cache holds one snapshot per account. While one is offered and not yet
// restored or discarded it is the one in the cache, so nothing replaces it.
type recoveryState struct {
	// after starts a timer. Tests replace it.
	after func(d time.Duration, f func()) (stop func())
	stop  func()
	// timerGen tells a timer that was replaced after it fired from the current
	// one, as the search debounce does.
	timerGen uint64

	// ready is set once the cache was asked for an earlier session's snapshot.
	// Nothing is written before, so a snapshot that was not yet read is never
	// replaced by one of this session's.
	ready bool
	// offer is an earlier session's snapshot that waits for the person to
	// restore or discard it.
	offer *domainmail.ComposerRecovery
	// stored is true while the cache may hold a snapshot.
	stored bool
	// stopped is set when the message is forgotten on purpose: a sign-out ends
	// the keeping for good.
	stopped bool
	// key is the composer state the last commit saw.
	key recoveryKey
	// failed is set when the last write failed, and tooLong when the message is
	// over what a snapshot holds. resultTicket orders the answers of writes that
	// finish out of order.
	failed       bool
	tooLong      bool
	resultTicket uint64
}

// unkept is true when the message the person is writing is not in the cache.
func (r *recoveryState) unkept() bool { return r.failed || r.tooLong }

// recoveryKey is the part of the composer that decides whether a snapshot may
// exist. A change of it is acted on after the commit that made it. A change of
// what the person types is not in it: the input watchers report that.
type recoveryKey struct {
	cs     *composerState
	open   bool
	bound  bool
	status composerStatus
	files  int
}

// keeps is true for a message the cache may hold. A bound draft is on the
// server, which keeps it. A message the provider has is not kept: no
// recovery is offered for what was sent.
func (k recoveryKey) keeps() bool {
	if k.cs == nil || !k.open || k.bound {
		return false
	}
	switch k.status {
	case composerAccepted, composerAcceptedNeedsResolution, composerDraftDiscarded:
		return false
	}
	return true
}

func (v *View) recoveryKeyNow() recoveryKey {
	cs := v.composer
	if cs == nil {
		return recoveryKey{}
	}
	return recoveryKey{cs: cs, open: cs.open, bound: cs.bound, status: cs.status, files: len(cs.attachments)}
}

func (v *View) recoveryDelay() time.Duration {
	if v.opts.RecoveryDelay > 0 {
		return v.opts.RecoveryDelay
	}
	return defaultRecoveryDelay
}

func (r *recoveryState) startTimer(delay time.Duration, fire func(gen uint64)) {
	r.stopTimer()
	gen := r.timerGen
	after := r.after
	if after == nil {
		after = func(d time.Duration, f func()) func() {
			timer := time.AfterFunc(d, f)
			return func() { timer.Stop() }
		}
	}
	r.stop = after(delay, func() { fire(gen) })
}

func (r *recoveryState) stopTimer() {
	r.timerGen++
	if r.stop != nil {
		r.stop()
		r.stop = nil
	}
}

// recoveryActive is false where nothing may be written: no workflow, a message
// forgotten on purpose, a cache not yet read, a snapshot waiting for the person
// and a view that closed.
func (v *View) recoveryActive() bool {
	r := &v.recovery
	return v.workflow != nil && r.ready && !r.stopped && r.offer == nil && !v.isClosed()
}

// KeepsUnsavedComposer is true while the message being written is one the cache
// holds, or will hold when the app quits. It is false for a message that
// recovery does not keep: a saved draft's edits, a message beside an offer that
// waits for an answer, one over the bounds of a snapshot and one the cache
// refused. The snapshot is made to see the bounds before the pause is over, and
// is not written. Read it in a binding, with [View.Follow].
func (v *View) KeepsUnsavedComposer() bool {
	r := &v.recovery
	if !v.HasUnsavedComposer() || !v.recoveryActive() || !v.recoveryKeyNow().keeps() || r.unkept() {
		return false
	}
	_, keep, err := v.recoverySnapshot()
	return keep && err == nil
}

// touchRecovery is for each change of what the person types. The snapshot is
// written once typing has rested.
func (v *View) touchRecovery() {
	r := &v.recovery
	if v.workflow == nil || r.stopped || v.isClosed() {
		return
	}
	r.startTimer(v.recoveryDelay(), func(gen uint64) {
		v.postUI(func() {
			if gen == r.timerGen {
				v.settleRecovery()
			}
		})
	})
}

// trackRecovery runs after each outermost commit. A composer that closed, was
// sent or became a saved draft needs no snapshot, so the cache is cleared at
// once. A composer that appeared or changed files is kept after the pause.
func (v *View) trackRecovery() {
	r := &v.recovery
	key := v.recoveryKeyNow()
	if key == r.key {
		return
	}
	r.key = key
	if key.keeps() {
		v.touchRecovery()
		return
	}
	r.stopTimer()
	v.settleRecovery()
}

// watchComposerInput reports each edit of the message to touchRecovery. It is
// built with the composer, in whichever window shows it.
func (v *View) watchComposerInput(cs *composerState) {
	touch := func(string, string) { v.touchRecovery() }
	for _, field := range []*ui.Signal[string]{cs.to, cs.cc, cs.bcc, cs.subject, cs.fromChoice} {
		ui.Watch(field.Get, touch)
	}
	ui.Watch(cs.doc.Version, func(uint64, uint64) { v.touchRecovery() })
}

// settleRecovery makes the cache hold what the composer holds now: its
// snapshot when it holds input, and nothing otherwise.
func (v *View) settleRecovery() {
	r := &v.recovery
	if !v.recoveryActive() {
		return
	}
	recovery, keep, err := v.recoverySnapshot()
	r.tooLong = err != nil
	switch {
	case keep:
		v.keepRecovery(recovery)
	case r.stored:
		v.dropRecovery()
	}
}

// recoverySnapshot is the composer as the cache would hold it. It is false for
// no composer, a message that is not kept and one that holds nothing the person
// wrote. A message the snapshot cannot hold, for its length, is false with an
// error.
func (v *View) recoverySnapshot() (domainmail.ComposerRecovery, bool, error) {
	key := v.recoveryKeyNow()
	cs := v.composer
	if !key.keeps() || !cs.holdsUnsavedInput(v.formattingOn()) {
		return domainmail.ComposerRecovery{}, false, nil
	}
	body, err := json.Marshal(ui.Untrack(cs.doc.Text))
	if err != nil {
		return domainmail.ComposerRecovery{}, false, err
	}
	input := domainmail.ComposerRecoveryInput{
		Kind:      recoveryKindOf(cs.mode),
		To:        cs.to.Peek(),
		Cc:        cs.cc.Peek(),
		Bcc:       cs.bcc.Peek(),
		Subject:   cs.subject.Peek(),
		Body:      string(body),
		PlainOnly: cs.plainOnly,
	}
	if sender, ok := cs.chosenSender().Get(); ok {
		input.From = sender.Value()
	}
	if cs.mode != composerNewMessage {
		input.Source = domainshared.Some(cs.source)
		if cs.hasSourceSubj {
			input.SourceSubject = domainshared.Some(cs.sourceSubject)
		}
	}
	for _, file := range cs.attachments {
		input.Files = append(input.Files, file.Path)
	}
	recovery, err := domainmail.NewComposerRecovery(input)
	return recovery, err == nil, err
}

func recoveryKindOf(mode composerMode) domainmail.RecoveryKind {
	switch mode {
	case composerReply:
		return domainmail.RecoveryReply
	case composerReplyAll:
		return domainmail.RecoveryReplyAll
	case composerForward:
		return domainmail.RecoveryForward
	default:
		return domainmail.RecoveryNewMessage
	}
}

func composerModeOf(kind domainmail.RecoveryKind) composerMode {
	switch kind {
	case domainmail.RecoveryReply:
		return composerReply
	case domainmail.RecoveryReplyAll:
		return composerReplyAll
	case domainmail.RecoveryForward:
		return composerForward
	default:
		return composerNewMessage
	}
}

// keepRecovery writes off the main thread. The ticket is taken here, so the
// writes of a message land in the order they were decided whatever order their
// goroutines run in.
func (v *View) keepRecovery(recovery domainmail.ComposerRecovery) {
	workflow, ctx := v.workflow, v.rootCtx
	ticket := workflow.NextComposerRecoveryTicket()
	v.recovery.stored = true
	go func() {
		err := workflow.KeepComposerRecovery(ctx, ticket, recovery)
		v.postUI(func() { v.recoveryWritten(ticket, err) })
	}()
}

func (v *View) dropRecovery() {
	workflow, ctx := v.workflow, v.rootCtx
	ticket := workflow.NextComposerRecoveryTicket()
	v.recovery.stored = false
	go func() {
		err := workflow.DropComposerRecovery(ctx, ticket)
		v.postUI(func() { v.recoveryWritten(ticket, err) })
	}()
}

// recoveryWritten records the outcome of a write. A write that a later one
// replaced says nothing.
func (v *View) recoveryWritten(ticket uint64, err error) {
	r := &v.recovery
	if errors.Is(err, appmail.ErrComposerRecoveryStale) || ticket < r.resultTicket {
		return
	}
	r.resultTicket = ticket
	r.failed = err != nil
}

// flushRecovery is the write that waits for the app to quit, before the session
// closes. It runs on the main thread, and the timeout keeps a stuck cache from
// holding the quit. What the pause had not written yet is written now, in the
// order of the tickets, so a write still in flight loses to it.
func (v *View) flushRecovery() {
	r := &v.recovery
	r.stopTimer()
	if !v.recoveryActive() {
		return
	}
	recovery, keep, _ := v.recoverySnapshot()
	if !keep && !r.stored {
		return
	}
	v.writeRecoveryNow(func(ctx context.Context, ticket uint64) error {
		if keep {
			return v.workflow.KeepComposerRecovery(ctx, ticket, recovery)
		}
		return v.workflow.DropComposerRecovery(ctx, ticket)
	})
}

// ForgetComposerRecovery is for a sign-out, which closes the message and keeps
// nothing: the snapshot is removed, and no later write brings one back. It is
// not for a quit, which keeps the message. Call it before the pane closes.
func (v *View) ForgetComposerRecovery() {
	v.commit(func() {
		r := &v.recovery
		r.stopTimer()
		r.stopped, r.offer, r.stored = true, nil, false
		if v.workflow == nil {
			return
		}
		v.writeRecoveryNow(v.workflow.DropComposerRecovery)
	})
}

// writeRecoveryNow runs one write on the main thread with a ticket taken now.
// A failure is not shown: the message is going away, and the person has no step
// left to take.
func (v *View) writeRecoveryNow(write func(ctx context.Context, ticket uint64) error) {
	ctx, cancel := context.WithTimeout(context.Background(), recoveryFlushTimeout)
	defer cancel()
	_ = write(ctx, v.workflow.NextComposerRecoveryTicket())
}

// loadRecoveryOffer reads an earlier session's snapshot off the main thread.
func (v *View) loadRecoveryOffer() {
	workflow, ctx := v.workflow, v.rootCtx
	go func() {
		recovery, found, err := workflow.LoadComposerRecovery(ctx)
		v.postUI(func() { v.settleRecoveryOffer(recovery, found, err) })
	}()
}

func (v *View) settleRecoveryOffer(recovery domainmail.ComposerRecovery, found bool, err error) {
	r := &v.recovery
	r.ready = true
	switch {
	case errors.Is(err, appshared.ErrCacheInvalidData):
		// A row that no longer parses is of no use, and would hold the place.
		v.dropRecovery()
	case err != nil || !found:
	case r.stopped:
	default:
		r.stored = true
		r.offer = &recovery
		return
	}
	v.touchRecovery()
}

// canRestoreRecovery is false while a message is open: one message at a time.
func (v *View) canRestoreRecovery() bool {
	offer := v.recovery.offer
	if offer == nil || v.workflow == nil || v.composer != nil || v.syncStatus.isActive() || v.messageUpdateInProgress() {
		return false
	}
	if !v.pendingSendLoaded || v.pendingSend != nil || v.pendingSendErr != nil {
		return false
	}
	return v.mailCaps().Supports(sendActionOf(composerModeOf(offer.Input().Kind)))
}

// restoreRecovery opens the kept message in the composer. It reads the cache
// and the disk only: nothing is sent or saved to the server. The snapshot is
// untrusted, so each part is checked as it comes in: the text is parsed and
// stripped of inline objects, the sender must still be one of the account's,
// the files are looked at again and must pass the limits of a new message, and
// the message it answers is looked up as it is for any reply.
func (v *View) restoreRecovery() {
	if !v.canRestoreRecovery() {
		return
	}
	r := &v.recovery
	input := r.offer.Input()

	cs := newComposerState(composerModeOf(input.Kind), v.nextComposerSession())
	cs.to.Set(input.To)
	cs.cc.Set(input.Cc)
	cs.bcc.Set(input.Bcc)
	cs.subject.Set(input.Subject)
	cs.plainOnly = input.PlainOnly
	if source, ok := input.Source.Get(); ok {
		cs.source = source
		cs.sourceSubject, cs.hasSourceSubj = input.SourceSubject.Get()
	}
	text, ok := recoveredText(input.Body, v.richTextAvailable())
	if !ok {
		v.notify(components.StatusToastSpec{Kind: components.StatusError, Message: recoveryTextLost})
	}
	// The text goes in first, so the signature is not added to a message that has
	// a body.
	cs.doc.SetText(text)
	v.openComposerState(cs)
	if input.From != "" && slices.ContainsFunc(cs.verifiedSenders, func(sender domainmail.Recipient) bool {
		return sender.Value() == input.From
	}) {
		cs.fromChoice.Set(input.From)
	}
	v.showComposerWhereSeen(v.mainReader)
	if v.composer != cs {
		// The window it needed did not open. The offer stays for another try.
		return
	}
	r.offer = nil
	if cs.mode != composerNewMessage {
		v.loadReplyContext(cs)
		if cs.quotesOriginal() {
			v.loadReplyQuoteStatus(cs)
		}
	}
	v.restoreRecoveredFiles(cs, input.Files)
}

// discardRecovery removes the kept message. It touches the cache only.
func (v *View) discardRecovery() {
	r := &v.recovery
	if r.offer == nil || v.workflow == nil {
		return
	}
	r.offer = nil
	v.dropRecovery()
	v.touchRecovery()
}

// recoveredText reads the editor's text from a snapshot. Inline objects are
// dropped, because their addresses are as untrusted as the rest, and a link the
// message may not carry loses its address. An account that cannot send HTML
// gets the plain text. It is false when the text cannot be read.
func recoveredText(raw string, formatting bool) (richtext.Text, bool) {
	var parsed richtext.Text
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return richtext.NewText(""), false
	}
	paragraphs := make([]richtext.Paragraph, 0, parsed.ParagraphCount())
	for _, paragraph := range parsed.Paragraphs() {
		paragraph.Runs = slices.DeleteFunc(slices.Clone(paragraph.Runs), func(run richtext.Run) bool {
			return run.Attributes.Attachment != nil
		})
		paragraphs = append(paragraphs, paragraph)
	}
	text := withAllowedLinks(richtext.TextOf(paragraphs...))
	if !formatting {
		return richtext.NewText(cleanRichPlainText(text)), true
	}
	return text, true
}

// restoreRecoveredFiles looks at each recovered path again, off the main
// thread, and adds the files that are regular files now and fit the limits. The
// composer cannot send while it waits, so a message never goes out without files
// that are about to come back. The paths are never trusted: sending reads each
// file again. A reason that adding the files gave stays, and "some files" is
// said only when a file is missing without one.
func (v *View) restoreRecoveredFiles(cs *composerState, paths []string) {
	distinct := make([]string, 0, len(paths))
	for _, path := range paths {
		if !slices.Contains(distinct, path) {
			distinct = append(distinct, path)
		}
	}
	if len(distinct) == 0 {
		return
	}
	files := v.opts.AttachmentFiles
	if files == nil || !v.canAttachFiles(cs) {
		cs.attachErr = recoveryFilesLost
		return
	}
	cs.attachPicking = true
	ctx := v.rootCtx
	go func() {
		found := make([]SelectedLocalFile, 0, len(distinct))
		for _, path := range distinct {
			if file, err := files.InspectAttachment(ctx, path); err == nil {
				found = append(found, file)
			}
		}
		v.postUI(func() {
			if v.composer != cs {
				return
			}
			cs.attachPicking = false
			cs.addPickedAttachments(found)
			if cs.attachErr == "" && len(cs.attachments) < len(distinct) {
				cs.attachErr = recoveryFilesLost
			}
		})
	}()
}

const nothingWrittenCaption = "Nothing was sent or saved to the server."

// writesAreClean is true when no send or draft save of this account is left
// uncertain, and the markers were read. Only then can the offer say that the
// message never reached the server. A message kept through an uncertain write
// may have, and the banners of the markers say so.
func (v *View) writesAreClean() bool {
	return v.pendingSendLoaded && v.pendingSendErr == nil && v.pendingSend == nil && v.pendingDraftErr == nil && v.pendingDraft == nil
}

// buildRecoveryOffer is the question at the start: restore the message that was
// being written, or let it go. The question names nothing of the message. It
// adds that nothing reached the server only while no write is uncertain.
func (v *View) buildRecoveryOffer(id string) {
	p := theme.Of()
	const message = "A message you were writing was kept. Restore it?"
	v.show(func() bool { return v.recovery.offer != nil }, func() {
		ui.Column().Key(id).
			Role(ui.RoleAlert).
			Label(message).
			Style(s.Padding(theme.SpaceM), s.Gap(theme.SpaceS), s.Background(p.Muted), s.BorderWidth(1), s.BorderColor(p.Divider), s.Radius(theme.RadiusCard)).
			Children(func() {
				ui.Text(message)
				v.show(v.writesAreClean, func() {
					ui.Text(nothingWrittenCaption).Style(mutedCaption)
				})
				ui.Row().Style(s.Gap(theme.SpaceS), s.Wrap(true)).Children(func() {
					ui.Button("Restore").Key(id + "-restore").
						Disabled(live(v, func() bool { return !v.canRestoreRecovery() })).
						OnClick(v.act(v.restoreRecovery))
					ui.Button("Discard").Key(id + "-discard").
						OnClick(v.act(v.discardRecovery))
				})
			})
	})
}

// recoveryFailureNote is the footer's line when the cache would not take the
// message.
const recoveryFailureNote = "This message could not be kept for recovery."
