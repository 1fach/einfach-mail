package mail

import (
	domainaccount "einfach-mail/internal/domain/account"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	appaccount "einfach-mail/internal/application/account"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestComposerValidationSendAndCanNavigateAwayWhileInFlight(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	var mu sync.Mutex
	var sendCalls int
	h.provider.SendFn = func() error {
		mu.Lock()
		sendCalls++
		mu.Unlock()
		select {
		case started <- struct{}{}:
		default:
		}
		<-gate
		return nil
	}

	tt := ui.NewTester(h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}

	// Empty To validation.
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("submit empty To: %v", err)
	}
	if !tt.HasText("Enter one valid email address.") {
		t.Fatalf("expected invalid recipient error; texts=%q", tt.Texts())
	}

	// Non-empty Cc validation.
	if err := tt.Click("To"); err != nil {
		t.Fatalf("focus To: %v", err)
	}
	tt.Type("to@example.test")
	if err := tt.Click("Cc"); err != nil {
		t.Fatalf("focus Cc: %v", err)
	}
	tt.Type("cc@example.test")
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("submit with Cc: %v", err)
	}
	if !tt.HasText("Cc recipients are not supported for single-recipient send yet.") {
		t.Fatalf("expected Cc validation notice; texts=%q", tt.Texts())
	}
	h.view.composer.cc = ""
	tt.Frame()

	// Empty Subject validation.
	if err := tt.Click("Send"); err != nil {
		t.Fatalf("submit empty subject: %v", err)
	}
	if !tt.HasText("Enter a subject.") {
		t.Fatalf("expected empty subject error; texts=%q", tt.Texts())
	}

	if err := tt.Click("Subject"); err != nil {
		t.Fatalf("focus Subject: %v", err)
	}
	tt.Type("Hello world")
	if err := tt.Click("Plain-text message"); err != nil {
		t.Fatalf("focus Body: %v", err)
	}
	tt.Type("Plain-text body")

	if err := tt.Click("Send"); err != nil {
		t.Fatalf("submit valid send: %v", err)
	}
	<-started

	// While send is in flight, CanNavigateAway must be false.
	if h.view.CanNavigateAway() {
		t.Fatal("CanNavigateAway must be false while send is in flight")
	}
	tt.Frame()
	if !tt.HasText("Sending message…") {
		t.Fatalf("expected Sending message… status; texts=%q", tt.Texts())
	}

	close(gate)
	waitMailUntil(t, tt, func() bool {
		return h.view.CanNavigateAway() && tt.HasText("The mail service accepted the message for processing.")
	}, "send accepted")

	mu.Lock()
	gotCalls := sendCalls
	mu.Unlock()
	if gotCalls != 1 {
		t.Fatalf("sendCalls = %d, want 1", gotCalls)
	}
}

func TestComposerReplyReplyAllForwardAndPendingSendRecovery(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))

	// 1. Reply All with SendOutcomeUnknown -> persists pending send -> ResolvePendingSend.
	h.provider.SendDraftFn = func() error {
		return appmail.ErrSendOutcomeUnknown
	}

	tt := ui.NewTester(h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reply all") }, "reader ready")

	if err := tt.Click("Reply all"); err != nil {
		t.Fatalf("open Reply all composer: %v", err)
	}
	if !tt.HasText("Original subject: Original Topic") {
		t.Fatalf("expected Original subject context; texts=%q", tt.Texts())
	}
	waitMailUntil(t, tt, func() bool { return h.view.canComposerSend() }, "reply all recipients loaded")
	if err := tt.Click("Send reply all"); err != nil {
		t.Fatalf("submit Reply all: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.pendingSend != nil && tt.HasText("I checked Drafts and Sent Items")
	}, "pending send recovery banner for draft op")

	if err := tt.Click("I checked Drafts and Sent Items"); err != nil {
		t.Fatalf("resolve pending draft send: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return h.view.pendingSend == nil && tt.HasText("The unresolved operation was cleared after manual review.")
	}, "pending send resolved")

	if err := tt.Click("Discard"); err != nil {
		t.Fatalf("close composer after resolution: %v", err)
	}

	// 2. Forward succeeds when SendDraftFn returns nil.
	h.provider.SendDraftFn = nil
	if err := tt.Click("Forward"); err != nil {
		t.Fatalf("open Forward composer: %v", err)
	}
	if err := tt.Click("Forward to"); err != nil {
		t.Fatalf("focus Forward to: %v", err)
	}
	tt.Type("fwd@example.test")
	if err := tt.Click("Plain-text forward note"); err != nil {
		t.Fatalf("focus Note: %v", err)
	}
	tt.Type("FYI")
	if err := tt.Click("Send forward"); err != nil {
		t.Fatalf("submit Forward: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("The mail service accepted the message for processing.")
	}, "forward accepted")
	if err := tt.Click("Discard"); err != nil {
		t.Fatalf("close forward composer: %v", err)
	}

	// 3. Reply permission denied -> Review Microsoft send permission... -> PermissionSendMail.
	h.provider.SendFn = func() error {
		return appmail.ErrSendPermissionRequired
	}
	if err := tt.Click("Reply"); err != nil {
		t.Fatalf("open Reply composer: %v", err)
	}
	if err := tt.Click("Send reply"); err != nil {
		t.Fatalf("focus/click Reply submit: %v", err)
	}
	waitMailUntil(t, tt, func() bool {
		return tt.HasText("Review Microsoft send permission…")
	}, "send permission review prompt")

	if err := tt.Click("Review Microsoft send permission…"); err != nil {
		t.Fatalf("click Review Microsoft send permission: %v", err)
	}
	reqs := h.permissionRequests()
	if len(reqs) != 1 || reqs[0] != appaccount.PermissionSendMail {
		t.Fatalf("permission requests = %v, want [PermissionSendMail]", reqs)
	}
}

func TestSendDeniedOffersPermissionReviewOnlyWhenAccountCanReview(t *testing.T) {
	for _, tc := range []struct {
		name       string
		caps       domainaccount.Capabilities
		wantReview bool
	}{
		{"graph", allMailCapabilities(), true},
		{"ews", domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.FullCalendarCapabilities()), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newMailTestHarness(t, tc.caps)
			msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-time.Hour), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
			h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
			h.provider.SendFn = func() error { return appmail.ErrSendPermissionRequired }

			tt := ui.NewTester(h.renderShell, 1280, 800)
			defer h.view.Close()
			h.waitSynced(t, tt)
			if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
				t.Fatalf("select message: %v", err)
			}
			waitMailUntil(t, tt, func() bool { return tt.HasText("Reply") }, "reader ready")
			if err := tt.Click("Reply"); err != nil {
				t.Fatalf("open Reply composer: %v", err)
			}
			if err := tt.Click("Send reply"); err != nil {
				t.Fatalf("submit reply: %v", err)
			}
			waitMailUntil(t, tt, func() bool { return tt.HasText("The mail service denied send permission.") }, "send denied message")

			if got := tt.HasText("Review Microsoft send permission…"); got != tc.wantReview {
				t.Fatalf("review action shown = %v, want %v", got, tc.wantReview)
			}
			for _, text := range tt.Texts() {
				if !tc.wantReview && (strings.Contains(text, "Microsoft") || strings.Contains(text, "Mail.Send")) {
					t.Fatalf("send denial copy %q is not provider-neutral", text)
				}
			}
		})
	}
}
