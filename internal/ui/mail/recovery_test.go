package mail

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// recoveryClock stands in for the pause after the last edit, so that a test
// decides when it ends.
type recoveryClock struct {
	mu      sync.Mutex
	next    int
	pending map[int]func()
}

func (c *recoveryClock) after(_ time.Duration, f func()) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.pending == nil {
		c.pending = make(map[int]func())
	}
	c.next++
	id := c.next
	c.pending[id] = f
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.pending, id)
	}
}

func (c *recoveryClock) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.pending)
}

// rest ends every pause that waits.
func (c *recoveryClock) rest() {
	c.mu.Lock()
	fire := make([]func(), 0, len(c.pending))
	for id, f := range c.pending {
		fire = append(fire, f)
		delete(c.pending, id)
	}
	c.mu.Unlock()
	for _, f := range fire {
		f()
	}
}

func recoveryCapabilities() domainaccount.Capabilities {
	var actions []domainaccount.MailAction
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionEmptyFolder; a++ {
		actions = append(actions, a)
	}
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

type recoveryRig struct {
	*mailTestHarness
	tt    *ui.Tester
	clock *recoveryClock
	files *fakeUIAttachmentFiles
}

// newRecoveryRig is a synced account with the composer closed and the pause
// under the test's control. seed is the kept message of an earlier session.
func newRecoveryRig(t *testing.T, seed *domainmail.ComposerRecovery, aliases ...string) *recoveryRig {
	t.Helper()
	return newRecoveryRigWith(t, seed, nil, aliases...)
}

// newRecoveryRigWith lets a test prepare the cache before the first sync reads it.
func newRecoveryRigWith(t *testing.T, seed *domainmail.ComposerRecovery, prepare func(*mailTestHarness), aliases ...string) *recoveryRig {
	t.Helper()
	h := newMailTestHarness(t, recoveryCapabilities(), aliases...)
	if prepare != nil {
		prepare(h)
	}
	if seed != nil {
		h.cache.SeedComposerRecovery(*seed)
	}
	clock := &recoveryClock{}
	files := newFakeUIAttachmentFiles()
	h.view.opts.AttachmentFiles = files
	h.view.recovery.after = clock.after
	// The offer is read when the view is made, before the clock is set.
	if seed != nil {
		h.view.loadRecoveryOffer()
	}
	tt := startDraftTester(t, h)
	waitMailUntil(t, tt, func() bool { return h.view.recovery.ready && (seed == nil || h.view.recovery.offer != nil) }, "the cache to be asked for an earlier message")
	return &recoveryRig{mailTestHarness: h, tt: tt, clock: clock, files: files}
}

// settle waits until the cache holds want, as read off the main thread.
func (r *recoveryRig) settle(t *testing.T, want bool, desc string) {
	t.Helper()
	waitMailUntil(t, r.tt, func() bool {
		_, found := r.cache.ComposerRecovery()
		return found == want
	}, desc)
}

func (r *recoveryRig) openComposer(t *testing.T) *composerState {
	t.Helper()
	r.view.commit(r.view.openNewComposer)
	r.tt.Frame()
	if r.view.composer == nil {
		t.Fatal("the composer did not open")
	}
	return r.view.composer
}

func (r *recoveryRig) kept(t *testing.T) domainmail.ComposerRecoveryInput {
	t.Helper()
	recovery, found := r.cache.ComposerRecovery()
	if !found {
		t.Fatal("the cache holds no kept message")
	}
	return recovery.Input()
}

func syntheticSnapshot(t *testing.T, mutate func(*domainmail.ComposerRecoveryInput)) domainmail.ComposerRecovery {
	t.Helper()
	body, err := json.Marshal(richtext.NewText("Synthetic kept body"))
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	input := domainmail.ComposerRecoveryInput{
		Kind:    domainmail.RecoveryNewMessage,
		To:      "bob@example.test",
		Subject: "Synthetic kept subject",
		Body:    string(body),
	}
	if mutate != nil {
		mutate(&input)
	}
	return applicationtest.Must(domainmail.NewComposerRecovery(input))
}

func TestRecoveryKeepsTheMessageAfterTheEditsRest(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	cs := r.openComposer(t)

	r.view.commit(func() {
		cs.to.Set("bob@example.test, cy@example.test")
		cs.subject.Set("Synthetic plan")
		cs.setBodyText("Synthetic body")
	})
	r.tt.Frame()
	if _, found := r.cache.ComposerRecovery(); found {
		t.Fatal("the message was kept before the edits rested")
	}
	if r.clock.waiting() != 1 {
		t.Fatalf("pauses waiting = %d, want one that every edit restarted", r.clock.waiting())
	}

	r.clock.rest()
	r.settle(t, true, "the message to be kept")
	got := r.kept(t)
	if got.To != "bob@example.test, cy@example.test" || got.Subject != "Synthetic plan" || got.Kind != domainmail.RecoveryNewMessage {
		t.Fatalf("kept message = %+v, want the recipients and subject typed", got)
	}
	var body richtext.Text
	if err := json.Unmarshal([]byte(got.Body), &body); err != nil || body.PlainText() != "Synthetic body" {
		t.Fatalf("kept body = (%q, %v), want the text typed", body.PlainText(), err)
	}
	if len(r.provider.Calls()) > 0 && slices.ContainsFunc(r.provider.Calls(), func(call string) bool {
		return strings.Contains(call, "Draft") || strings.Contains(call, "Send")
	}) {
		t.Fatalf("keeping the message called the provider: %v", r.provider.Calls())
	}
}

func TestRecoveryKeepsNothingForAnEmptyComposer(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	r.openComposer(t)
	r.clock.rest()
	r.tt.Frame()
	if _, found := r.cache.ComposerRecovery(); found {
		t.Fatal("an empty message was kept")
	}
	if calls := r.cache.Calls(); slices.Contains(calls, "SaveComposerRecovery") || slices.Contains(calls, "ClearComposerRecovery") {
		t.Fatalf("an empty composer touched the kept message: %v", calls)
	}
}

func TestRecoveryKeepsFormattingFromAndFilePathsButNoFileContent(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil, "alias@example.test")
	cs := r.openComposer(t)
	formatted := richtext.TextOf(
		richtext.Paragraph{Style: richtext.ParagraphStyle{Heading: 1}, Runs: []richtext.Run{{Text: "Plan"}}},
		richtext.Paragraph{Runs: []richtext.Run{
			{Text: "Bold", Attributes: richtext.Attributes{Weight: 700}},
			{Text: " and "},
			{Text: "linked", Attributes: richtext.Attributes{Link: "https://example.test/a"}},
		}},
		richtext.Paragraph{Style: richtext.ParagraphStyle{List: richtext.Bullets}, Runs: []richtext.Run{{Text: "Item"}}},
	)
	const secret = "SYNTHETIC_FILE_CONTENT_9d2e"
	path := "/tmp/synthetic-recovery/report.txt"
	r.files.mu.Lock()
	r.files.picked = []SelectedLocalFile{{Path: path, Name: "report.txt", ContentType: "text/plain", Size: int64(len(secret))}}
	r.files.readFiles[path] = applicationtest.Must(domainmail.NewOutgoingAttachment("report.txt", "text/plain", []byte(secret)))
	r.files.mu.Unlock()
	r.view.commit(func() {
		cs.to.Set("bob@example.test")
		cs.doc.SetText(formatted)
		cs.fromChoice.Set("alias@example.test")
	})
	r.view.commit(r.view.pickComposerAttachments)
	waitMailUntil(t, r.tt, func() bool { return len(cs.attachments) == 1 }, "the file to be picked")

	r.clock.rest()
	r.settle(t, true, "the message to be kept")
	got := r.kept(t)
	if got.From != "alias@example.test" || !slices.Equal(got.Files, []string{path}) {
		t.Fatalf("kept From and files = (%q, %v), want the alias and the path", got.From, got.Files)
	}
	if strings.Contains(got.Body, secret) || strings.Contains(got.To+got.Subject+got.From, secret) {
		t.Fatal("the content of an attached file reached the snapshot")
	}
	var body richtext.Text
	if err := json.Unmarshal([]byte(got.Body), &body); err != nil || body.HTML() != formatted.HTML() {
		t.Fatalf("kept formatting = %q (%v), want %q", body.HTML(), err, formatted.HTML())
	}
}

func TestRecoveryFlushesOnQuitWithoutWaitingForTheEditsToRest(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	cs := r.openComposer(t)
	r.view.commit(func() { cs.to.Set("bob@example.test") })
	r.tt.Frame()
	if _, found := r.cache.ComposerRecovery(); found {
		t.Fatal("the message was kept before the edits rested")
	}

	r.view.Close()
	if r.kept(t).To != "bob@example.test" {
		t.Fatal("a quit did not keep the message that was still waiting for its pause")
	}
	if got := r.clock.waiting(); got != 0 {
		t.Fatalf("pauses waiting after the quit = %d, want none", got)
	}
}

func TestRecoveryQuitWithNothingWrittenWritesNothing(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	r.openComposer(t)
	r.view.Close()
	if calls := r.cache.Calls(); slices.Contains(calls, "SaveComposerRecovery") || slices.Contains(calls, "ClearComposerRecovery") {
		t.Fatalf("a quit with an empty composer touched the kept message: %v", calls)
	}
}

func TestRecoveryForgetOnSignOutRemovesTheMessageAndKeepsNothingAfter(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	cs := r.openComposer(t)
	r.view.commit(func() { cs.to.Set("bob@example.test") })
	r.clock.rest()
	r.settle(t, true, "the message to be kept")

	r.view.ForgetComposerRecovery()
	if _, found := r.cache.ComposerRecovery(); found {
		t.Fatal("a sign-out left the kept message")
	}
	// Edits and a quit that follow the sign-out keep nothing.
	r.view.commit(func() { cs.subject.Set("Synthetic late edit") })
	r.clock.rest()
	r.view.Close()
	if _, found := r.cache.ComposerRecovery(); found {
		t.Fatal("a write after the sign-out brought the message back")
	}
}

func TestRecoveryIsClearedWhenTheComposerLeaves(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		leave func(r *recoveryRig, cs *composerState)
	}{
		{"discard", func(r *recoveryRig, _ *composerState) { r.view.commit(r.view.closeComposer) }},
		{"send accepted", func(r *recoveryRig, cs *composerState) {
			r.view.commit(func() {
				cs.to.Set("bob@example.test")
				cs.subject.Set("Synthetic plan")
			})
			r.view.commit(r.view.submitComposer)
		}},
		{"draft saved", func(r *recoveryRig, _ *composerState) { r.view.commit(r.view.saveDraft) }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			r := newRecoveryRig(t, nil)
			cs := r.openComposer(t)
			r.view.commit(func() {
				cs.to.Set("bob@example.test")
				cs.subject.Set("Synthetic plan")
				cs.setBodyText("Synthetic body")
			})
			r.clock.rest()
			r.settle(t, true, "the message to be kept")

			tc.leave(r, cs)
			r.settle(t, false, "the kept message to be removed")
			// A pause that was still running cannot bring it back.
			r.clock.rest()
			r.tt.Frame()
			if _, found := r.cache.ComposerRecovery(); found {
				t.Fatal("a later write brought the message back")
			}
		})
	}
}

func TestRecoveryKeepsTheMessageWhenAWriteIsUncertain(t *testing.T) {
	t.Parallel()
	t.Run("send", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		r := newRecoveryRig(t, nil)
		r.provider.SendFn = func() error { return appmail.ErrSendOutcomeUnknown }
		cs := r.openComposer(t)
		r.view.commit(func() {
			cs.to.Set("bob@example.test")
			cs.subject.Set("Synthetic plan")
			cs.setBodyText("Synthetic body")
		})
		r.view.commit(r.view.submitComposer)
		waitMailUntil(t, r.tt, func() bool { return cs.status == composerOutcomeUnknown }, "the unknown outcome")
		r.clock.rest()
		r.settle(t, true, "the message to stay kept")
		if r.view.pendingSend == nil {
			t.Fatal("the unresolved send must keep its marker")
		}
	})
	t.Run("draft save", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		r := newRecoveryRig(t, nil)
		r.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
			return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
		}
		cs := r.openComposer(t)
		r.view.commit(func() {
			cs.to.Set("bob@example.test")
			cs.setBodyText("Synthetic body")
		})
		r.view.commit(r.view.saveDraft)
		waitMailUntil(t, r.tt, func() bool { return r.view.pendingDraft != nil && !cs.inFlight }, "the creation marker")
		r.clock.rest()
		r.settle(t, true, "the message to stay kept")
		if _, pending := r.cache.PendingDraft(); !pending {
			t.Fatal("the uncertain save must keep its marker")
		}
	})
}

func TestRecoveryDoesNotKeepASavedDraftsEdits(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	draft := applicationtest.ServerDraft(r.accountID, applicationtest.MessageID("server-draft"), "v1",
		draftContent(t, []string{"bob@example.test"}, "Plan", "Body"))
	r.view.commit(func() { r.view.openBoundComposer(loadedDraft{draft: draft}) })
	cs := r.view.composer
	r.view.commit(func() { cs.subject.Set("Synthetic edited subject") })
	r.clock.rest()
	r.tt.Frame()
	if !r.view.HasUnsavedComposer() {
		t.Fatal("the edit of a saved draft must still count as unsaved input")
	}
	if _, found := r.cache.ComposerRecovery(); found {
		t.Fatal("a saved draft's edits were kept apart from the draft")
	}
}

// A write that was decided before a clear and runs after it must not bring the
// message back.
func TestRecoveryClearOrdersAfterAWriteStillInFlight(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	cs := r.openComposer(t)
	r.view.commit(func() { cs.to.Set("bob@example.test") })
	release := r.cache.HoldComposerRecoverySaves()
	t.Cleanup(release)

	r.clock.rest()
	waitMailUntil(t, r.tt, func() bool { return slices.Contains(r.cache.Calls(), "SaveComposerRecoveryHeld") }, "the write to be in flight")
	r.view.commit(r.view.closeComposer)
	release()
	waitMailUntil(t, r.tt, func() bool { return slices.Contains(r.cache.Calls(), "ClearComposerRecovery") }, "the clear to run after the write")
	if _, found := r.cache.ComposerRecovery(); found {
		t.Fatal("the write in flight outlived the clear")
	}
}

func TestRecoveryOffersTheEarlierMessageAndRestoresIt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	files := []string{"/tmp/synthetic-recovery/a.txt", "/tmp/synthetic-recovery/gone.txt", "/tmp/synthetic-recovery/huge.bin"}
	seed := syntheticSnapshot(t, func(i *domainmail.ComposerRecoveryInput) {
		i.Cc, i.Files, i.From = "cy@example.test", files, "alias@example.test"
		i.PlainOnly = true
	})
	r := newRecoveryRig(t, &seed, "alias@example.test")
	r.files.mu.Lock()
	r.files.inspected = map[string]SelectedLocalFile{
		files[0]: {Path: files[0], Name: "a.txt", ContentType: "text/plain", Size: 10},
		files[2]: {Path: files[2], Name: "huge.bin", ContentType: "application/octet-stream", Size: domainmail.MaxOutgoingAttachmentBytes + 1},
	}
	r.files.mu.Unlock()
	r.tt.Frame()
	if !r.tt.HasText("Restore") || !r.tt.HasText("Discard") || r.view.composer != nil {
		t.Fatalf("the offer is not shown with no composer open; texts=%q", r.tt.Texts())
	}
	if calls := r.provider.Calls(); len(calls) > 0 && slices.ContainsFunc(calls, func(c string) bool { return strings.Contains(c, "Draft") || strings.Contains(c, "Send") }) {
		t.Fatalf("the offer called the provider: %v", calls)
	}

	r.view.commit(r.view.restoreRecovery)
	cs := r.view.composer
	if cs == nil {
		t.Fatal("restoring opened no composer")
	}
	waitMailUntil(t, r.tt, func() bool { return !cs.attachPicking }, "the files to be looked at again")
	if cs.to.Peek() != "bob@example.test" || cs.cc.Peek() != "cy@example.test" || cs.subject.Peek() != "Synthetic kept subject" ||
		cs.bodyText() != "Synthetic kept body" || !cs.plainOnly || cs.fromChoice.Peek() != "alias@example.test" {
		t.Fatalf("restored fields = (%q, %q, %q, %q, plain %v, from %q)", cs.to.Peek(), cs.cc.Peek(), cs.subject.Peek(), cs.bodyText(), cs.plainOnly, cs.fromChoice.Peek())
	}
	if len(cs.attachments) != 1 || cs.attachments[0].Path != files[0] {
		t.Fatalf("restored files = %d, want only the one that is a file within the limits", len(cs.attachments))
	}
	// The reason the limit gave is not replaced by the general line.
	if cs.attachErr != "Attachments must be 25 MiB or smaller." {
		t.Fatalf("file notice = %q, want the reason of the limit", cs.attachErr)
	}
	if r.view.recovery.offer != nil {
		t.Fatal("the offer stayed after it was taken")
	}
	// The snapshot stays until the message goes, so a crash right after the
	// restore offers it again.
	if _, found := r.cache.ComposerRecovery(); !found {
		t.Fatal("the restore removed the kept message")
	}
	r.view.commit(r.view.closeComposer)
	r.settle(t, false, "the kept message to go with the composer")
}

func TestRecoveryDiscardRemovesTheEarlierMessage(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	seed := syntheticSnapshot(t, nil)
	r := newRecoveryRig(t, &seed)
	r.view.commit(r.view.discardRecovery)
	r.settle(t, false, "the kept message to be removed")
	if r.view.recovery.offer != nil || r.view.composer != nil {
		t.Fatal("a discard opened a composer or left the offer")
	}
}

func TestRecoveryOfferHoldsTheSlotUntilTheChoice(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	seed := syntheticSnapshot(t, nil)
	r := newRecoveryRig(t, &seed)
	cs := r.openComposer(t)
	r.view.commit(func() { cs.to.Set("cy@example.test") })
	r.clock.rest()
	r.view.Close()
	if got := r.kept(t); got.Subject != "Synthetic kept subject" {
		t.Fatalf("an earlier message that nobody chose about was replaced: %+v", got)
	}
	if r.view.canRestoreRecovery() {
		t.Fatal("restoring must wait for the open message")
	}
}

func TestRecoveryRestoresAnAnswerWithItsSource(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	folder := domainmail.NewFolderReference(applicationtest.AccountID("mail-ui"), applicationtest.Must(domainshared.NewFolderID("inbox")))
	source := domainmail.NewReplySource(folder, applicationtest.MessageID("original"))
	seed := syntheticSnapshot(t, func(i *domainmail.ComposerRecoveryInput) {
		i.Kind, i.To = domainmail.RecoveryForward, "bob@example.test"
		i.Source, i.SourceSubject = domainshared.Some(source), domainshared.Some("Synthetic original")
	})
	r := newRecoveryRig(t, &seed)
	r.view.commit(r.view.restoreRecovery)
	cs := r.view.composer
	if cs == nil || cs.mode != composerForward || cs.source != source || cs.sourceSubject != "Synthetic original" || !cs.hasSourceSubj {
		t.Fatalf("restored answer = %+v, want the forward of the same message", cs)
	}
}

func TestRecoveredTextDropsInlineObjectsAndForbiddenLinks(t *testing.T) {
	t.Parallel()
	text := richtext.TextOf(richtext.Paragraph{Runs: []richtext.Run{
		{Text: "Keep "},
		{Text: "\uFFFC", Attributes: richtext.Attributes{Attachment: &richtext.Attachment{Name: "p", URL: "https://example.test/x.png"}}},
		{Text: "script", Attributes: richtext.Attributes{Link: "javascript:alert(1)"}},
	}})
	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got, ok := recoveredText(string(raw), true)
	if !ok {
		t.Fatal("the text was refused")
	}
	for _, run := range got.Runs(0, got.Len()) {
		if run.Attributes.Attachment != nil || run.Attributes.Link != "" {
			t.Fatalf("restored run %+v keeps what the message may not carry", run)
		}
	}
	if got.PlainText() != "Keep script" {
		t.Fatalf("restored text = %q, want the words kept", got.PlainText())
	}
	if plain, _ := recoveredText(string(raw), false); hasRichFormatting(plain) {
		t.Fatal("an account that cannot send HTML got formatting")
	}
	if _, ok := recoveredText("not json", true); ok {
		t.Fatal("damaged text was accepted")
	}
}

func TestRecoveryNotesAWriteThatFailed(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	r.cache.Fail("SaveComposerRecovery", appshared.ErrCacheUnavailable)
	cs := r.openComposer(t)
	r.view.commit(func() { cs.to.Set("bob@example.test") })
	r.clock.rest()
	waitMailUntil(t, r.tt, func() bool { return r.view.recovery.failed }, "the failure to be noted")
	r.tt.Frame()
	if !r.tt.HasText(recoveryFailureNote) {
		t.Fatalf("the note is missing; texts=%q", r.tt.Texts())
	}
	r.cache.Fail("SaveComposerRecovery", nil)
	r.view.commit(func() { cs.subject.Set("Synthetic later edit") })
	r.clock.rest()
	r.settle(t, true, "the next write to be kept")
	waitMailUntil(t, r.tt, func() bool { return !r.view.recovery.failed }, "the note to go")
}

// KeepsUnsavedComposer is what the window-close question asks. It is true only
// for a message the cache holds, or will hold when the app quits.
func TestRecoveryKeepsUnsavedComposerOnlyForWhatItKeeps(t *testing.T) {
	t.Parallel()
	typed := func(r *recoveryRig, cs *composerState) {
		r.view.commit(func() { cs.to.Set("bob@example.test") })
	}
	tests := []struct {
		name string
		rig  func(t *testing.T) *recoveryRig
		set  func(t *testing.T, r *recoveryRig) *composerState
		want bool
	}{
		{"an empty message", nil, func(t *testing.T, r *recoveryRig) *composerState { return r.openComposer(t) }, false},
		{"a new message", nil, func(t *testing.T, r *recoveryRig) *composerState {
			cs := r.openComposer(t)
			typed(r, cs)
			return cs
		}, true},
		{"an answer", nil, func(t *testing.T, r *recoveryRig) *composerState {
			folder := domainmail.NewFolderReference(r.accountID, applicationtest.Must(domainshared.NewFolderID("inbox")))
			seed := syntheticSnapshot(t, func(i *domainmail.ComposerRecoveryInput) {
				i.Kind = domainmail.RecoveryForward
				i.Source = domainshared.Some(domainmail.NewReplySource(folder, applicationtest.MessageID("original")))
			})
			r.view.recovery.offer = &seed
			r.view.commit(r.view.restoreRecovery)
			cs := r.view.composer
			if cs == nil || cs.mode != composerForward {
				t.Fatal("the answer did not open")
			}
			typed(r, cs)
			return cs
		}, true},
		{"edits of a saved draft", nil, func(t *testing.T, r *recoveryRig) *composerState {
			draft := applicationtest.ServerDraft(r.accountID, applicationtest.MessageID("server-draft"), "v1",
				draftContent(t, []string{"bob@example.test"}, "Plan", "Body"))
			r.view.commit(func() { r.view.openBoundComposer(loadedDraft{draft: draft}) })
			cs := r.view.composer
			r.view.commit(func() { cs.subject.Set("Synthetic edited subject") })
			return cs
		}, false},
		{"a message beside an offer that waits", func(t *testing.T) *recoveryRig {
			seed := syntheticSnapshot(t, nil)
			return newRecoveryRig(t, &seed)
		}, func(t *testing.T, r *recoveryRig) *composerState {
			cs := r.openComposer(t)
			typed(r, cs)
			return cs
		}, false},
		{"a message over the bounds before its pause is over", nil, func(t *testing.T, r *recoveryRig) *composerState {
			cs := r.openComposer(t)
			r.view.commit(func() { cs.subject.Set(strings.Repeat("a", domainmail.MaxRecoveryFieldBytes+1)) })
			return cs
		}, false},
		{"a message the cache refused", nil, func(t *testing.T, r *recoveryRig) *composerState {
			r.cache.Fail("SaveComposerRecovery", appshared.ErrCacheUnavailable)
			cs := r.openComposer(t)
			typed(r, cs)
			r.clock.rest()
			waitMailUntil(t, r.tt, func() bool { return r.view.recovery.failed }, "the failure to be noted")
			return cs
		}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			rig := tc.rig
			if rig == nil {
				rig = func(t *testing.T) *recoveryRig { return newRecoveryRig(t, nil) }
			}
			r := rig(t)
			tc.set(t, r)
			if got := r.view.KeepsUnsavedComposer(); got != tc.want {
				t.Fatalf("KeepsUnsavedComposer = %v, want %v", got, tc.want)
			}
			if tc.want && !r.view.HasUnsavedComposer() {
				t.Fatal("a kept message must also count as unsaved input")
			}
		})
	}
}

func TestRecoveryOfferSaysNothingWasSentOnlyWhileNoWriteIsUncertain(t *testing.T) {
	t.Parallel()
	pendingSend := func(h *mailTestHarness) {
		pending, err := domainmail.NewPendingSavedDraft(h.accountID, applicationtest.MessageID("earlier"),
			domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: h.now},
			[]domainmail.Recipient{applicationtest.Must(domainmail.ParseRecipient("bob@example.test"))}, domainshared.None[string]())
		if err != nil {
			t.Fatalf("pending send: %v", err)
		}
		h.cache.SeedPendingSend(pending)
	}
	pendingDraft := func(h *mailTestHarness) {
		h.cache.SeedPendingDraftSave(domainmail.NewPendingDraftSave(
			h.accountID, domainmail.NewDraftOperationID(), domainshared.Some("Plan"), h.now))
	}
	failRead := func(operation string) func(*mailTestHarness) {
		return func(h *mailTestHarness) { h.cache.Fail(operation, errors.New("synthetic")) }
	}
	tests := []struct {
		name       string
		prepare    func(*mailTestHarness)
		caption    bool
		canRestore bool
	}{
		{"no marker", nil, true, true},
		{"an uncertain send", pendingSend, false, false},
		{"an uncertain draft save", pendingDraft, false, true},
		{"a failed send marker read", failRead("LoadPendingSend"), false, false},
		{"a failed draft marker read", failRead("LoadPendingDraftSave"), false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			seed := syntheticSnapshot(t, nil)
			r := newRecoveryRigWith(t, &seed, tc.prepare)
			r.tt.Frame()
			if !r.tt.HasText("Restore") {
				t.Fatalf("the offer is not shown; texts=%q", r.tt.Texts())
			}
			if got := r.tt.HasText(nothingWrittenCaption); got != tc.caption {
				t.Fatalf("caption shown = %v, want %v; texts=%q", got, tc.caption, r.tt.Texts())
			}
			if got := r.view.canRestoreRecovery(); got != tc.canRestore {
				t.Fatalf("canRestoreRecovery = %v, want %v", got, tc.canRestore)
			}
		})
	}
}

func TestRecoveryOfferWaitsForWriteMarkers(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h := newMailTestHarness(t, recoveryCapabilities())
	h.cache.SeedComposerRecovery(syntheticSnapshot(t, nil))
	h.cache.Fail("ListFolders", errors.New("synthetic"))
	tt := newTester(t, h.renderShell, 1280, 900)
	t.Cleanup(h.view.Close)
	h.view.loadRecoveryOffer()
	h.view.commit(h.view.loadCacheAndSync)
	waitMailUntil(t, tt, func() bool {
		return h.view.recovery.ready && h.view.recovery.offer != nil && h.view.listState == listFailed
	}, "the recovery offer with a failed folder read")
	tt.Frame()
	if h.view.pendingSendLoaded {
		t.Fatal("write markers loaded despite the failed folder read")
	}
	if !tt.HasText("Restore") || tt.HasText(nothingWrittenCaption) {
		t.Fatalf("want the recovery offer without the caption; texts=%q", tt.Texts())
	}
	if h.view.canRestoreRecovery() {
		t.Fatal("restoring must wait for the send marker to load")
	}
}

func TestRecoveryRestoreWaitsWhileAMessageUpdateRuns(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	seed := syntheticSnapshot(t, nil)
	r := newRecoveryRig(t, &seed)
	if !r.view.canRestoreRecovery() {
		t.Fatal("restoring must be on with nothing running")
	}
	r.view.commit(func() { r.view.messageUpdateActive = true })
	if r.view.canRestoreRecovery() {
		t.Fatal("restoring must wait for a message update, as a reply does")
	}
}

func TestRecoveryRestoreFilesDoNotReportWhatItDidNotLose(t *testing.T) {
	t.Parallel()
	const (
		a = "/tmp/synthetic-recovery/a.txt"
		b = "/tmp/synthetic-recovery/b.txt"
	)
	file := func(path string, size int64) SelectedLocalFile {
		return SelectedLocalFile{Path: path, Name: "f.txt", ContentType: "text/plain", Size: size}
	}
	tests := []struct {
		name     string
		paths    []string
		found    map[string]SelectedLocalFile
		attached int
		wantErr  string
	}{
		{"a path twice in the row", []string{a, a}, map[string]SelectedLocalFile{a: file(a, 10)}, 1, ""},
		{"files over the total", []string{a, b}, map[string]SelectedLocalFile{
			a: file(a, 15<<20), b: file(b, 15<<20),
		}, 1, "Total attachment size cannot exceed 25 MiB."},
		{"an empty file", []string{a}, map[string]SelectedLocalFile{a: file(a, 0)}, 0, "Empty files cannot be attached."},
		{"a file that is gone", []string{a, b}, map[string]SelectedLocalFile{a: file(a, 10)}, 1, recoveryFilesLost},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			seed := syntheticSnapshot(t, func(i *domainmail.ComposerRecoveryInput) { i.Files = tc.paths })
			r := newRecoveryRig(t, &seed)
			r.files.mu.Lock()
			r.files.inspected = tc.found
			r.files.mu.Unlock()
			r.view.commit(r.view.restoreRecovery)
			cs := r.view.composer
			if cs == nil {
				t.Fatal("restoring opened no composer")
			}
			waitMailUntil(t, r.tt, func() bool { return !cs.attachPicking }, "the files to be looked at again")
			if len(cs.attachments) != tc.attached || cs.attachErr != tc.wantErr {
				t.Fatalf("attached %d files with notice %q, want %d with %q", len(cs.attachments), cs.attachErr, tc.attached, tc.wantErr)
			}
		})
	}
}

func TestRecoveryRestoreIgnoresASenderThatIsNotTheAccounts(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	seed := syntheticSnapshot(t, func(i *domainmail.ComposerRecoveryInput) { i.From = "stranger@example.test" })
	r := newRecoveryRig(t, &seed, "alias@example.test")
	r.view.commit(r.view.restoreRecovery)
	cs := r.view.composer
	if cs == nil {
		t.Fatal("restoring opened no composer")
	}
	if got := cs.fromChoice.Peek(); got != cs.verifiedSenders[0].Value() {
		t.Fatalf("From = %q, want the account's own address, not the kept one", got)
	}
}

func TestRecoveredTextStripsALinkTheMessageMayNotCarry(t *testing.T) {
	t.Parallel()
	text := richtext.TextOf(richtext.Paragraph{Runs: []richtext.Run{
		{Text: "local", Attributes: richtext.Attributes{Link: "file:///etc/passwd"}},
		{Text: " and "},
		{Text: "web", Attributes: richtext.Attributes{Link: "https://example.test/a"}},
	}})
	raw, err := json.Marshal(text)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var stored richtext.Text
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if links := linksOf(stored); !slices.Contains(links, "file:///etc/passwd") {
		t.Fatalf("the fixture's link did not survive the JSON, so the test proves nothing: %v", links)
	}
	got, ok := recoveredText(string(raw), true)
	if !ok {
		t.Fatal("the text was refused")
	}
	if links := linksOf(got); !slices.Equal(links, []string{"https://example.test/a"}) {
		t.Fatalf("restored links = %v, want only the web link", links)
	}
}

func linksOf(text richtext.Text) []string {
	var links []string
	for _, run := range text.Runs(0, text.Len()) {
		if run.Attributes.Link != "" {
			links = append(links, run.Attributes.Link)
		}
	}
	return links
}

func TestRecoveryDropsADamagedRowAndLetsMailBeUsed(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	r.cache.SeedComposerRecovery(syntheticSnapshot(t, nil))
	r.cache.Fail("LoadComposerRecovery", appshared.ErrCacheInvalidData)
	r.view.loadRecoveryOffer()
	r.settle(t, false, "the damaged row to be removed")
	r.tt.Frame()
	if r.view.recovery.offer != nil || r.tt.HasText("Restore") {
		t.Fatal("a damaged row was offered")
	}
	cs := r.openComposer(t)
	r.cache.Fail("LoadComposerRecovery", nil)
	r.view.commit(func() { cs.to.Set("bob@example.test") })
	r.clock.rest()
	r.settle(t, true, "the next message to be kept")
}

// The write of a decision must be numbered on the thread that decided it. A
// goroutine that took its number when it ran could be numbered after a clear
// that was decided later.
func TestRecoveryTakesItsTicketWhereTheWriteIsDecided(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	cs := r.openComposer(t)
	taken := func(decide func()) uint64 {
		before := r.workflow.NextComposerRecoveryTicket()
		r.view.commit(decide)
		return r.workflow.NextComposerRecoveryTicket() - before
	}
	for i := range 50 {
		if got := taken(func() {
			cs.subject.Set(fmt.Sprintf("Synthetic plan %d", i))
			r.view.settleRecovery()
		}); got != 2 {
			t.Fatalf("a kept message took %d tickets before the commit returned, want 1 besides the probe", got-1)
		}
		if got := taken(func() {
			cs.subject.Set("")
			r.view.settleRecovery()
		}); got != 2 {
			t.Fatalf("a removed message took %d tickets before the commit returned, want 1 besides the probe", got-1)
		}
	}
}

func TestRecoveryTracksAComposerInItsOwnWindow(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	host := &fakePopoutHost{t: t}
	r.view.opts.PopoutHost = host
	cs := r.openComposer(t)
	r.view.commit(r.view.popOutComposer)
	if r.view.composerWindow == nil {
		t.Fatal("the composer did not open in a window")
	}
	host.only().tester().Frame()
	// The pause that the opening started is over with nothing to keep, so that
	// only the input of the window can start the next one.
	r.clock.rest()
	r.tt.Frame()
	if r.clock.waiting() != 0 {
		t.Fatalf("pauses waiting = %d before any edit, want none", r.clock.waiting())
	}
	r.view.commit(func() { cs.to.Set("bob@example.test") })
	if r.clock.waiting() != 1 {
		t.Fatalf("pauses waiting = %d, want one for the edit made in the window", r.clock.waiting())
	}
	r.clock.rest()
	r.settle(t, true, "the message to be kept")

	r.view.commit(func() { cs.subject.Set("Synthetic late edit") })
	r.view.Close()
	if got := r.kept(t); got.Subject != "Synthetic late edit" {
		t.Fatalf("a quit kept %q, want the last edit made in the window", got.Subject)
	}
}

func TestRecoveryKeepsWhatAHiddenMailPaneHolds(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	r := newRecoveryRig(t, nil)
	host := &fakePopoutHost{t: t}
	r.view.opts.PopoutHost = host
	cs := r.openComposer(t)
	r.view.commit(r.view.popOutComposer)
	host.only().tester().Frame()
	r.clock.rest()
	r.tt.Frame()
	r.view.Hide()
	if r.clock.waiting() != 0 {
		t.Fatalf("pauses waiting = %d before any edit, want none", r.clock.waiting())
	}
	// The window of a hidden pane carries on, and so does what is written in it.
	r.view.commit(func() { cs.to.Set("bob@example.test") })
	if r.clock.waiting() != 1 {
		t.Fatalf("pauses waiting = %d, want one for the edit made while Mail is hidden", r.clock.waiting())
	}
	r.clock.rest()
	r.settle(t, true, "the message to be kept while Mail is hidden")
	r.view.commit(func() { cs.subject.Set("Synthetic late edit") })
	r.view.Close()
	if got := r.kept(t); got.To != "bob@example.test" || got.Subject != "Synthetic late edit" {
		t.Fatalf("a quit with Mail hidden kept %q and %q, want the whole message", got.To, got.Subject)
	}

	// The next start offers it.
	r.restartView(r.workflow)
	next := newTester(t, r.renderShell, 1280, 900)
	t.Cleanup(r.view.Close)
	waitMailUntil(t, next, func() bool { return r.view.recovery.offer != nil }, "the next start to offer the message")
	if got := r.view.recovery.offer.Input().To; got != "bob@example.test" {
		t.Fatalf("the next start offered %q, want the message of the hidden pane", got)
	}
}
