package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func replyContextFor(t *testing.T, replyTo []string, from string, to, cc []string, forwardOmitsAttachments bool) domainmail.ReplyContext {
	t.Helper()
	parse := func(values []string) []domainmail.Recipient {
		var out []domainmail.Recipient
		for _, v := range values {
			r, err := domainmail.ParseRecipient(v)
			if err != nil {
				t.Fatal(err)
			}
			out = append(out, r)
		}
		return out
	}
	origin := domainshared.None[domainmail.Recipient]()
	if from != "" {
		origin = domainshared.Some(parse([]string{from})[0])
	}
	return domainmail.NewReplyContext(
		domainmail.NewReplyAddressing(parse(replyTo), origin, parse(to), parse(cc)),
		forwardOmitsAttachments,
	)
}

func containsText(tt *ui.Tester, fragment string) bool {
	for _, text := range tt.Texts() {
		if strings.Contains(text, fragment) {
			return true
		}
	}
	return false
}

func TestReplyAllComposerShowsTheRecipientsThatWillBeSent(t *testing.T) {
	h, tt := openSeededMessage(t, allMailCapabilities())
	// The account is ada@example.test.
	h.provider.ReplyContextFn = func() (domainmail.ReplyContext, error) {
		return replyContextFor(t,
			[]string{"lists@example.test"}, "bob@example.test",
			[]string{"ADA@example.test", "carol@example.test", "Carol@example.test"},
			[]string{"Ada@example.test", "dave@example.test", "carol@example.test"}, false), nil
	}
	var sent domainmail.ReplyAllRecipients
	h.provider.SetDraftRecipientsFn = func(r domainmail.ReplyAllRecipients) error { sent = r; return nil }

	if err := tt.Click("Reply all"); err != nil {
		t.Fatalf("open Reply all composer: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("To: lists@example.test, carol@example.test") }, "computed To")
	if !tt.HasText("Cc: dave@example.test") {
		t.Errorf("missing computed Cc; texts=%q", tt.Texts())
	}
	// The From row names the account itself, so only the recipient lines are checked for it.
	for _, leaked := range []string{"bob@example.test", "ada@example.test"} {
		if containsRecipientLine(tt, leaked) {
			t.Errorf("composer shows %q although Reply-To replaces From and self is excluded; texts=%q", leaked, tt.Texts())
		}
	}

	if err := tt.Click("Send reply all"); err != nil {
		t.Fatalf("submit: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Message sent.") }, "accepted")
	var to, cc []string
	for _, r := range sent.To() {
		to = append(to, r.Value())
	}
	for _, r := range sent.Cc() {
		cc = append(cc, r.Value())
	}
	if strings.Join(to, ",") != "lists@example.test,carol@example.test" || strings.Join(cc, ",") != "dave@example.test" {
		t.Errorf("sent To=%q Cc=%q differs from the shown set", to, cc)
	}
}

func TestReplyAllSendStaysDisabledUntilRecipientsAreKnown(t *testing.T) {
	cases := []struct {
		name    string
		load    func(t *testing.T) (domainmail.ReplyContext, error)
		message string
	}{
		{"no recipient besides the account", func(t *testing.T) (domainmail.ReplyContext, error) {
			return replyContextFor(t, nil, "ada@example.test", []string{"ada@example.test"}, nil, false), nil
		}, "Reply all has no recipients other than this account. Nothing can be sent."},
		{"recipients could not be loaded", func(t *testing.T) (domainmail.ReplyContext, error) {
			return domainmail.ReplyContext{}, appmail.ErrSendOutcomeUnknown
		}, "Recipients could not be loaded. Nothing was sent."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := openSeededMessage(t, allMailCapabilities())
			h.provider.ReplyContextFn = func() (domainmail.ReplyContext, error) { return tc.load(t) }
			if err := tt.Click("Reply all"); err != nil {
				t.Fatalf("open Reply all composer: %v", err)
			}
			waitMailUntil(t, tt, func() bool { return tt.HasText(tc.message) }, "recipient state message")
			if h.view.canComposerSend() {
				t.Error("Send must stay disabled")
			}
			_ = tt.Click("Send reply all")
			for _, call := range []string{"CreateReplyAllDraft", "SetReplyAllDraftRecipients", "SendDraft"} {
				if n := h.provider.Count(call); n != 0 {
					t.Errorf("%s called %d times", call, n)
				}
			}
		})
	}
}

func TestReplyAllSendIsDisabledWhileRecipientsLoad(t *testing.T) {
	h, tt := openSeededMessage(t, allMailCapabilities())
	gate := make(chan struct{})
	h.provider.ReplyContextFn = func() (domainmail.ReplyContext, error) {
		<-gate
		return replyContextFor(t, nil, "bob@example.test", nil, nil, false), nil
	}
	if err := tt.Click("Reply all"); err != nil {
		t.Fatalf("open Reply all composer: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Loading recipients…") }, "loading state")
	if h.view.canComposerSend() {
		t.Error("Send must stay disabled while recipients load")
	}
	close(gate)
	waitMailUntil(t, tt, func() bool { return tt.HasText("To: bob@example.test") }, "loaded recipients")
	if !h.view.canComposerSend() {
		t.Error("Send must be enabled once non-empty recipients loaded")
	}
}

func TestReplyAllReportsASavedDraftThatWasNotSent(t *testing.T) {
	h, tt := openSeededMessage(t, allMailCapabilities())
	h.provider.SetDraftRecipientsFn = func(domainmail.ReplyAllRecipients) error { return appmail.ErrSendOutcomeUnknown }
	if err := tt.Click("Reply all"); err != nil {
		t.Fatalf("open Reply all composer: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.canComposerSend() }, "recipients loaded")
	if err := tt.Click("Send reply all"); err != nil {
		t.Fatalf("submit: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return containsText(tt, "Reply all was not sent") }, "draft not sent message")
	if !containsText(tt, "may list other recipients") {
		t.Error("the message must warn that the saved draft may list recipients the composer did not show")
	}
	if h.provider.Count("SendDraft") != 0 {
		t.Error("the draft was sent")
	}
	if h.view.pendingSend == nil {
		t.Error("the marker must stay so the saved draft is resolved by the user")
	}
}

func TestForwardComposerWarnsOnlyWhenAttachmentsAreNotCarried(t *testing.T) {
	const notice = "Attachments are not included when forwarding from this account"
	for _, tc := range []struct {
		name string
		omit bool
	}{{"provider drops attachments", true}, {"provider carries attachments", false}} {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := openSeededMessage(t, allMailCapabilities())
			h.provider.ReplyContextFn = func() (domainmail.ReplyContext, error) {
				return replyContextFor(t, nil, "bob@example.test", nil, nil, tc.omit), nil
			}
			if err := tt.Click("Forward"); err != nil {
				t.Fatalf("open Forward composer: %v", err)
			}
			if tc.omit {
				waitMailUntil(t, tt, func() bool { return tt.HasText(notice) }, "attachment notice")
				return
			}
			waitMailUntil(t, tt, func() bool { return h.provider.Count("ReadReplyContext") > 0 }, "context read")
			if containsText(tt, notice) {
				t.Errorf("attachment notice shown although the provider carries attachments; texts=%q", tt.Texts())
			}
		})
	}
}

// containsRecipientLine reports whether a To or Cc line of the composer shows
// text.
func containsRecipientLine(tt *ui.Tester, text string) bool {
	for _, shown := range tt.Texts() {
		if (strings.HasPrefix(shown, "To: ") || strings.HasPrefix(shown, "Cc: ")) && strings.Contains(shown, text) {
			return true
		}
	}
	return false
}
