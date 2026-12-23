package mail

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

const syntheticSignatureText = "Synthetic Sender\nExample Org"

// wantSignedBody is what the composer holds for a signature before the user types.
const wantSignedBody = "\n\n-- \n" + syntheticSignatureText

// restartView replaces the harness view with one built after the cache holds
// its signature, as a pane opened after the user saved one.
func (h *mailTestHarness) restartView(workflow *appmail.MailWorkflow) {
	h.view.Close()
	clock := components.ClockAt(time.UTC, h.now)
	h.view = NewView(Options{
		Account:         h.account,
		Workflow:        workflow,
		Clock:           &clock,
		SkipInitialLoad: true,
	})
}

func newSignedMailHarness(t *testing.T, signature string) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	if signature != "" {
		h.cache.SeedSignature(applicationtest.Must(domainmail.ParseSignature(signature)))
	}
	h.restartView(h.workflow)
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(func() { h.view.Close() })
	h.waitSynced(t, tt)
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded }, "signature loaded")
	if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reply all") }, "reader ready")
	return h, tt
}

// composerModes lists each way to open the composer and the button that opens it.
var composerModes = []struct {
	name   string
	open   string
	mode   composerMode
	submit string
}{
	{"new message", "New mail", composerNewMessage, "Send"},
	{"reply", "Reply", composerReply, "Send reply"},
	{"reply all", "Reply all", composerReplyAll, "Send reply all"},
	{"forward", "Forward", composerForward, "Send forward"},
}

func openComposer(t *testing.T, h *mailTestHarness, tt *ui.Tester, open string, mode composerMode) {
	t.Helper()
	if err := tt.Click(open); err != nil {
		t.Fatalf("open composer %q: %v", open, err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.composer != nil && h.view.composer.mode == mode && h.view.composer.open
	}, "composer open")
	if mode == composerReplyAll {
		waitMailUntil(t, tt, func() bool { return h.view.composer.recipients == recipientsReady }, "reply all recipients")
	}
	tt.Frame()
}

func TestComposerInsertsSignatureOnceInEveryMode(t *testing.T) {
	for _, tc := range composerModes {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := newSignedMailHarness(t, syntheticSignatureText)

			openComposer(t, h, tt, tc.open, tc.mode)
			if got := h.view.composer.body.Peek(); got != wantSignedBody {
				t.Fatalf("composer body = %q, want %q", got, wantSignedBody)
			}
			// More frames and a background reload never insert it again.
			for range 3 {
				tt.Frame()
			}
			if got := strings.Count(h.view.composer.body.Peek(), "-- \n"); got != 1 {
				t.Fatalf("delimiter count = %d, want 1; body=%q", got, h.view.composer.body.Peek())
			}

			// Closing and opening again starts a fresh composer with one signature.
			if err := tt.Click("Discard"); err != nil {
				t.Fatalf("close composer: %v", err)
			}
			if h.view.composer != nil {
				t.Fatal("composer still open after Cancel")
			}
			openComposer(t, h, tt, tc.open, tc.mode)
			if got := h.view.composer.body.Peek(); got != wantSignedBody {
				t.Fatalf("reopened composer body = %q, want %q", got, wantSignedBody)
			}
		})
	}
}

func TestComposerEmptySignatureAddsNothing(t *testing.T) {
	for _, tc := range composerModes {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := newSignedMailHarness(t, "")
			openComposer(t, h, tt, tc.open, tc.mode)
			if got := h.view.composer.body.Peek(); got != "" {
				t.Fatalf("composer body = %q, want empty for an account with no signature", got)
			}
		})
	}
}

func TestComposerSendsTheBodyAsTheUserLeftIt(t *testing.T) {
	edits := []struct {
		name string
		edit func(body string) string
		want func(sent string) bool
	}{
		{
			name: "untouched",
			edit: func(body string) string { return body },
			want: func(sent string) bool { return strings.HasPrefix(sent, wantSignedBody) },
		},
		{
			name: "text above the signature",
			edit: func(body string) string { return "Synthetic note" + body },
			want: func(sent string) bool { return strings.HasPrefix(sent, "Synthetic note"+wantSignedBody) },
		},
		{
			name: "signature edited",
			edit: func(string) string { return "Synthetic note\n\n-- \nEdited Sender" },
			want: func(sent string) bool {
				return strings.HasPrefix(sent, "Synthetic note\n\n-- \nEdited Sender") && !strings.Contains(sent, "Example Org")
			},
		},
		{
			name: "signature deleted",
			edit: func(string) string { return "Synthetic note" },
			want: func(sent string) bool {
				return strings.HasPrefix(sent, "Synthetic note") && !strings.Contains(sent, "Synthetic Sender")
			},
		},
	}
	for _, tc := range composerModes {
		for _, e := range edits {
			t.Run(tc.name+"/"+e.name, func(t *testing.T) {
				h, tt := newSignedMailHarness(t, syntheticSignatureText)
				openComposer(t, h, tt, tc.open, tc.mode)
				cs := h.view.composer
				cs.body.Set(e.edit(cs.body.Peek()))
				switch tc.mode {
				case composerNewMessage:
					cs.to.Set("to@example.test")
					cs.subject.Set("Synthetic subject")
				case composerForward:
					cs.to.Set("fwd@example.test")
				}
				tt.Frame()

				if err := tt.Click(tc.submit); err != nil {
					t.Fatalf("submit %q: %v", tc.submit, err)
				}
				waitMailUntil(t, tt, func() bool { return len(h.provider.SentBodies()) == 1 }, "send reaches the provider")
				sent := h.provider.SentBodies()[0]
				if !e.want(sent) {
					t.Fatalf("provider received body %q after edit %q", sent, e.name)
				}
			})
		}
	}
}

func TestComposerSkipsSignatureWhileASendNeedsResolution(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.cache.SeedSignature(applicationtest.Must(domainmail.ParseSignature(syntheticSignatureText)))
	h.restartView(h.workflow)

	recipient := applicationtest.Must(domainmail.ParseRecipient("to@example.test"))
	subject := applicationtest.Must(domainmail.ParseSubject("Synthetic subject"))
	pending := domainmail.NewPendingNewMessage(h.accountID, domainmail.SendAttempt{
		OperationID: domainmail.NewSendOperationID(),
		CreatedAt:   h.now,
	}, recipient, subject)
	if err := h.cache.StagePendingSend(context.Background(), pending); err != nil {
		t.Fatalf("stage pending send: %v", err)
	}

	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded && h.view.pendingSend != nil }, "pending send and signature loaded")

	h.view.commit(h.view.openNewComposer)
	if h.view.composer == nil {
		t.Fatal("composer did not open")
	}
	if got := h.view.composer.body.Peek(); got != "" {
		t.Fatalf("composer body = %q, want empty while a send needs resolution", got)
	}
}

// gatedSignatureCache holds LoadSignature until the test opens the gate.
type gatedSignatureCache struct {
	*applicationtest.MailCache
	gate chan struct{}
}

func (c *gatedSignatureCache) LoadSignature(ctx context.Context, account domainshared.AccountID) (domainmail.Signature, error) {
	select {
	case <-c.gate:
	case <-ctx.Done():
		return domainmail.Signature{}, ctx.Err()
	}
	return c.MailCache.LoadSignature(ctx, account)
}

func newGatedSignatureHarness(t *testing.T) (*mailTestHarness, *ui.Tester, chan struct{}) {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	h.cache.SeedSignature(applicationtest.Must(domainmail.ParseSignature(syntheticSignatureText)))
	gate := make(chan struct{})
	cache := &gatedSignatureCache{MailCache: h.cache, gate: gate}
	workflow := appmail.NewMailWorkflow(h.accountID, h.provider, cache, appshared.NewReservationRegistry(), appshared.NewAccountRecovery())
	h.restartView(workflow)
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(func() { h.view.Close() })
	h.waitSynced(t, tt)
	return h, tt, gate
}

func TestComposerOpenedBeforeTheSignatureLoadsGetsItOnceWhenUntouched(t *testing.T) {
	h, tt, gate := newGatedSignatureHarness(t)

	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	if got := h.view.composer.body.Peek(); got != "" {
		t.Fatalf("body before the signature loads = %q, want empty", got)
	}
	close(gate)
	waitMailUntil(t, tt, func() bool { return h.view.composer.body.Peek() != "" }, "signature applied to the open composer")
	if got := h.view.composer.body.Peek(); got != wantSignedBody {
		t.Fatalf("body after the signature loads = %q, want %q", got, wantSignedBody)
	}
	for range 3 {
		tt.Frame()
	}
	if got := h.view.composer.body.Peek(); got != wantSignedBody {
		t.Fatalf("body after more frames = %q, want it unchanged", got)
	}
}

func TestComposerSignatureLoadingLateNeverOverwritesTypedText(t *testing.T) {
	h, tt, gate := newGatedSignatureHarness(t)

	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	h.view.composer.body.Set("Synthetic note")
	close(gate)
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded }, "signature loaded")
	tt.Frame()
	if got := h.view.composer.body.Peek(); got != "Synthetic note" {
		t.Fatalf("body = %q, want the typed text kept as is", got)
	}
}

func TestComposerOpensCleanWhenTheSignatureCannotBeLoaded(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.cache.Fail("LoadSignature", errors.New("synthetic cache failure"))
	h.restartView(h.workflow)
	tt := newTester(t, h.renderShell, 1280, 800)
	defer h.view.Close()
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded }, "signature load settled")

	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	if got := h.view.composer.body.Peek(); got != "" {
		t.Fatalf("body = %q, want empty when the signature cannot be read", got)
	}
}

func TestComposerTypingLandsAboveTheSignature(t *testing.T) {
	// tabsToBody is how many Tab presses reach the body from the field that
	// has the focus when the composer opens.
	for _, tc := range []struct {
		name       string
		open       string
		mode       composerMode
		typeFirst  string
		tabsToBody int
	}{
		{"new message", "New mail", composerNewMessage, "to@example.test", 4},
		{"reply", "Reply", composerReply, "", 0},
		{"reply all", "Reply all", composerReplyAll, "", 0},
		{"forward", "Forward", composerForward, "fwd@example.test", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := newSignedMailHarness(t, syntheticSignatureText)
			openComposer(t, h, tt, tc.open, tc.mode)
			if tc.typeFirst != "" {
				tt.Type(tc.typeFirst)
			}
			for range tc.tabsToBody {
				tt.Key(0, ui.KeyTab)
			}
			tt.Type("Synthetic note")
			tt.Frame()
			want := "Synthetic note" + wantSignedBody
			if got := h.view.composer.body.Peek(); got != want {
				t.Fatalf("body = %q, want the typed text above the signature: %q", got, want)
			}
		})
	}
}
