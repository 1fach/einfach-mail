package mail

import (
	"testing"

	"github.com/egoist/mygo/ui"

	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func mailCapabilitiesWithout(excluded ...domainaccount.MailAction) domainaccount.Capabilities {
	var actions []domainaccount.MailAction
next:
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		for _, e := range excluded {
			if a == e {
				continue next
			}
		}
		actions = append(actions, a)
	}
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

func openSeededMessage(t *testing.T, caps domainaccount.Capabilities, aliases ...string) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, caps, aliases...)
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
	tt := newTester(t, h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reply") }, "reader ready")
	return h, tt
}

func TestReplyAllAndForwardActionsFollowCapabilities(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		caps                 domainaccount.Capabilities
		wantReplyAll, wantFw bool
	}{
		{"both advertised", allMailCapabilities(), true, true},
		{"neither advertised", mailCapabilitiesWithout(domainaccount.MailActionReplyAll, domainaccount.MailActionForward), false, false},
		{"only reply all", mailCapabilitiesWithout(domainaccount.MailActionForward), true, false},
		{"only forward", mailCapabilitiesWithout(domainaccount.MailActionReplyAll), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, tt := openSeededMessage(t, tc.caps)
			if !tt.HasText("Reply") {
				t.Fatalf("Reply must stay available; texts=%q", tt.Texts())
			}
			if got := tt.HasText("Reply all"); got != tc.wantReplyAll {
				t.Errorf("Reply all shown = %v, want %v", got, tc.wantReplyAll)
			}
			if got := tt.HasText("Forward"); got != tc.wantFw {
				t.Errorf("Forward shown = %v, want %v", got, tc.wantFw)
			}
		})
	}
}

func TestComposerOpensReplyAllAndForwardWithSourceContext(t *testing.T) {
	h, tt := openSeededMessage(t, allMailCapabilities())

	if err := tt.Click("Reply all"); err != nil {
		t.Fatalf("open Reply all composer: %v", err)
	}
	for _, want := range []string{"Reply to all", "Original subject: Original Topic", "Send reply all"} {
		if !tt.HasText(want) {
			t.Errorf("reply-all composer missing %q; texts=%q", want, tt.Texts())
		}
	}
	if tt.HasText("Forward to") {
		t.Errorf("reply-all composer must not ask for recipients; the provider expands them")
	}
	if err := tt.Click("Discard"); err != nil {
		t.Fatalf("close composer: %v", err)
	}

	if err := tt.Click("Forward"); err != nil {
		t.Fatalf("open Forward composer: %v", err)
	}
	for _, want := range []string{"Forward message", "Forward to", "Original subject: Original Topic", "Send forward"} {
		if !tt.HasText(want) {
			t.Errorf("forward composer missing %q; texts=%q", want, tt.Texts())
		}
	}
	if h.view.composer == nil || h.view.composer.to.Peek() != "" {
		t.Errorf("forward recipient must start empty")
	}
}

func TestForwardWithoutValidRecipientNeverReachesTheProvider(t *testing.T) {
	for _, to := range []string{"", " ; , ", "not-an-address", "ok@example.test, broken"} {
		t.Run(to, func(t *testing.T) {
			h, tt := openSeededMessage(t, allMailCapabilities())
			if err := tt.Click("Forward"); err != nil {
				t.Fatalf("open Forward composer: %v", err)
			}
			if to != "" {
				if err := tt.Click("Forward to"); err != nil {
					t.Fatalf("focus Forward to: %v", err)
				}
				tt.Type(to)
			}
			if err := tt.Click("Send forward"); err != nil {
				t.Fatalf("submit Forward: %v", err)
			}
			if !tt.HasText("Enter one or more valid email addresses.") {
				t.Errorf("missing recipient validation message; texts=%q", tt.Texts())
			}
			for _, call := range []string{"ReadForwardSourceText", "CreateForwardDraft", "SendDraft"} {
				if n := h.provider.Count(call); n != 0 {
					t.Errorf("%s called %d times for an invalid forward", call, n)
				}
			}
			if h.view.pendingSend != nil {
				t.Errorf("an invalid forward must not stage a send marker")
			}
		})
	}
}
