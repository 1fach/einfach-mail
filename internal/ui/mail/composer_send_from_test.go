package mail

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"

	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const (
	primaryAddress = "ada@example.test"
	billingAddress = "billing@example.test"
	supportAddress = "support@example.test"
)

func aliasCapabilities(without ...domainaccount.MailAction) domainaccount.Capabilities {
	var actions []domainaccount.MailAction
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		actions = append(actions, a)
	}
	if !slices.Contains(without, domainaccount.MailActionSendFromAlias) {
		actions = append(actions, domainaccount.MailActionSendFromAlias)
	}
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

type composerOpener struct {
	name string
	open func(t *testing.T, h *mailTestHarness, tt *ui.Tester) (sendLabel string)
}

func composerOpeners() []composerOpener {
	waitReady := func(t *testing.T, h *mailTestHarness, tt *ui.Tester) {
		t.Helper()
		waitMailUntil(t, tt, func() bool { return h.view.canComposerSend() }, "composer ready")
	}
	return []composerOpener{
		{"new message", func(t *testing.T, h *mailTestHarness, tt *ui.Tester) string {
			if err := tt.Click("New mail"); err != nil {
				t.Fatalf("open composer: %v", err)
			}
			h.view.composer.to.Set("bob@example.test")
			h.view.composer.subject.Set("Hello")
			h.view.composer.setBodyText("Body")
			return "Send"
		}},
		{"reply", func(t *testing.T, h *mailTestHarness, tt *ui.Tester) string {
			if err := tt.Click("Reply"); err != nil {
				t.Fatalf("open Reply composer: %v", err)
			}
			h.view.composer.setBodyText("Body")
			return "Send reply"
		}},
		{"reply all", func(t *testing.T, h *mailTestHarness, tt *ui.Tester) string {
			if err := tt.Click("Reply all"); err != nil {
				t.Fatalf("open Reply all composer: %v", err)
			}
			waitReady(t, h, tt)
			h.view.composer.setBodyText("Body")
			return "Send reply all"
		}},
		{"forward", func(t *testing.T, h *mailTestHarness, tt *ui.Tester) string {
			if err := tt.Click("Forward"); err != nil {
				t.Fatalf("open Forward composer: %v", err)
			}
			h.view.composer.to.Set("bob@example.test")
			h.view.composer.setBodyText("Body")
			return "Send forward"
		}},
	}
}

func TestFromPickerAppearsOnlyForAnAccountThatCanSendFromAnAlias(t *testing.T) {
	for _, tc := range []struct {
		name    string
		caps    domainaccount.Capabilities
		aliases []string
		want    bool
	}{
		{"alias capability and two aliases", aliasCapabilities(), []string{billingAddress, supportAddress}, true},
		{"alias capability and one alias", aliasCapabilities(), []string{billingAddress}, true},
		{"alias capability and no alias", aliasCapabilities(), nil, false},
		{"aliases without the capability", aliasCapabilities(domainaccount.MailActionSendFromAlias), []string{billingAddress}, false},
	} {
		for _, opener := range composerOpeners() {
			t.Run(tc.name+"/"+opener.name, func(t *testing.T) {
				h, tt := openSeededMessage(t, tc.caps, tc.aliases...)
				opener.open(t, h, tt)
				tt.Frame()
				if got := fromPickerShown(tt); got != tc.want {
					t.Errorf("From picker shown = %v, want %v; texts=%q", got, tc.want, tt.Texts())
				}
				if !tt.HasText(primaryAddress) {
					t.Errorf("From row does not show the account's address; texts=%q", tt.Texts())
				}
				if tc.want && h.view.composer.fromChoice.Peek() != primaryAddress {
					t.Errorf("From defaults to %q, want the primary address", h.view.composer.fromChoice.Peek())
				}
				if tc.want && !slices.Equal(senderOptions(h.view.composer.verifiedSenders), append([]string{primaryAddress}, tc.aliases...)) {
					t.Errorf("From offers %q", senderOptions(h.view.composer.verifiedSenders))
				}
			})
		}
	}
}

func TestSendingFromTheChosenAliasReachesTheProvider(t *testing.T) {
	for _, opener := range composerOpeners() {
		for _, tc := range []struct {
			name   string
			choice string
			want   domainshared.Option[domainmail.Recipient]
		}{
			{"alias", billingAddress, domainshared.Some(applicationRecipient(billingAddress))},
			{"default primary", primaryAddress, domainshared.None[domainmail.Recipient]()},
		} {
			t.Run(opener.name+"/"+tc.name, func(t *testing.T) {
				h, tt := openSeededMessage(t, aliasCapabilities(), billingAddress, supportAddress)
				label := opener.open(t, h, tt)
				h.view.composer.fromChoice.Set(tc.choice)
				if err := tt.Click(label); err != nil {
					t.Fatalf("submit: %v", err)
				}
				waitMailUntil(t, tt, func() bool { return tt.HasText("Message sent.") }, "send accepted")
				froms := h.provider.SentFroms()
				if len(froms) != 1 || froms[0] != tc.want {
					t.Errorf("provider received From = %v, want %v", froms, tc.want)
				}
			})
		}
	}
}

func applicationRecipient(address string) domainmail.Recipient {
	recipient, err := domainmail.ParseRecipient(address)
	if err != nil {
		panic(err)
	}
	return recipient
}

func TestRefusedAliasShowsAVisibleErrorWithoutOfferingPermissionReview(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"provider rejected the sender", appmail.ErrSenderRejected, "The mail service rejected sending from that address. Nothing was sent. Choose another From address or send from your primary address."},
		{"sender not verified", appmail.ErrSenderNotAllowed, "This account is not allowed to send from that address. Nothing was sent. Choose another From address."},
	} {
		for _, opener := range composerOpeners() {
			t.Run(tc.name+"/"+opener.name, func(t *testing.T) {
				h, tt := openSeededMessage(t, aliasCapabilities(), billingAddress)
				switch {
				case tc.err == appmail.ErrSenderRejected && (opener.name == "reply all" || opener.name == "forward"):
					h.provider.SendDraftFn = func() error { return tc.err }
				case tc.err == appmail.ErrSenderRejected:
					h.provider.SendFn = func() error { return tc.err }
				default:
					h.provider.VerifiedSendersFn = func() ([]domainmail.Recipient, error) {
						return []domainmail.Recipient{applicationRecipient(primaryAddress)}, nil
					}
				}
				label := opener.open(t, h, tt)
				h.view.composer.fromChoice.Set(billingAddress)
				if err := tt.Click(label); err != nil {
					t.Fatalf("submit: %v", err)
				}
				waitMailUntil(t, tt, func() bool { return tt.HasText(tc.want) }, "visible sender error")
				if tt.HasText("Review Microsoft send permission…") || tt.HasText("The mail service denied send permission.") {
					t.Errorf("a refused sender was reported as missing send permission; texts=%q", tt.Texts())
				}
				if tt.HasText("Sending message…") {
					t.Error("composer is still sending after a definite refusal")
				}
			})
		}
	}
}

func TestReplyAllDropsTheAccountsOwnAliases(t *testing.T) {
	h, tt := openSeededMessage(t, aliasCapabilities(), billingAddress, supportAddress)
	h.provider.ReplyContextFn = func() (domainmail.ReplyContext, error) {
		addressing := domainmail.NewReplyAddressing(
			nil,
			domainshared.Some(applicationRecipient("alice@example.test")),
			[]domainmail.Recipient{applicationRecipient("BILLING@example.test"), applicationRecipient("carol@example.test")},
			[]domainmail.Recipient{applicationRecipient(supportAddress), applicationRecipient(primaryAddress), applicationRecipient("dave@example.test")},
		)
		return domainmail.NewReplyContext(addressing, false), nil
	}
	if err := tt.Click("Reply all"); err != nil {
		t.Fatalf("open Reply all composer: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.canComposerSend() }, "reply all recipients loaded")
	recipients := h.view.composer.replyAllRecipients
	if got := senderOptions(recipients.To()); !slices.Equal(got, []string{"alice@example.test", "carol@example.test"}) {
		t.Errorf("To = %q, want the aliases removed", got)
	}
	if got := senderOptions(recipients.Cc()); !slices.Equal(got, []string{"dave@example.test"}) {
		t.Errorf("Cc = %q, want the primary address and aliases removed", got)
	}
}

func TestFromPickerChoosesAnAliasWithThePointer(t *testing.T) {
	h, tt := openSeededMessage(t, aliasCapabilities(), billingAddress, supportAddress)
	if err := tt.Click("New mail"); err != nil {
		t.Fatalf("open composer: %v", err)
	}
	tt.Frame()
	if err := tt.Click(primaryAddress); err != nil {
		t.Fatalf("open the From picker: %v", err)
	}
	for _, want := range []string{billingAddress, supportAddress} {
		if !slices.Contains(tt.Texts(), want) {
			t.Fatalf("open From picker does not offer %q; texts=%q", want, tt.Texts())
		}
	}
	if err := tt.Click(supportAddress); err != nil {
		t.Fatalf("choose an alias: %v", err)
	}
	tt.Frame()
	if got := h.view.composer.chosenSender(); !got.IsSome() {
		t.Fatal("choosing an alias left the sender at the primary address")
	} else if sender, _ := got.Get(); sender.Value() != supportAddress {
		t.Errorf("chosen sender = %q, want %q", sender.Value(), supportAddress)
	}
}

func TestFromPickerIsLockedWhileTheMessageIsSending(t *testing.T) {
	h, tt := openSeededMessage(t, aliasCapabilities(), billingAddress)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.provider.SendFn = func() error {
		started <- struct{}{}
		<-gate
		return nil
	}
	defer close(gate)
	label := composerOpeners()[0].open(t, h, tt)
	if err := tt.Click(label); err != nil {
		t.Fatalf("submit: %v", err)
	}
	<-started
	tt.Frame()
	if err := tt.Click(primaryAddress); err == nil && slices.Contains(tt.Texts(), billingAddress) {
		t.Fatalf("From picker opened while the message was sending; texts=%q", tt.Texts())
	}
}

func TestReplyAllFailsClosedWithoutAKnownOwnAddress(t *testing.T) {
	addressing := domainmail.NewReplyAddressing(
		nil,
		domainshared.Some(applicationRecipient("alice@example.test")),
		[]domainmail.Recipient{applicationRecipient("carol@example.test")},
		nil,
	)
	replyContext := domainmail.NewReplyContext(addressing, false)
	aliases := []domainmail.Recipient{applicationRecipient(billingAddress)}

	unknown := composerState{mode: composerReplyAll}
	unknown.applyReplyContext(replyContext, nil, domainshared.None[domainmail.Recipient](), aliases)
	if unknown.recipients != recipientsFailed {
		t.Errorf("recipients = %v without an own address, want recipientsFailed", unknown.recipients)
	}

	known := composerState{mode: composerReplyAll}
	known.applyReplyContext(replyContext, nil, domainshared.Some(applicationRecipient(primaryAddress)), aliases)
	if known.recipients != recipientsReady {
		t.Errorf("recipients = %v with an own address, want recipientsReady", known.recipients)
	}
}

// fromPickerShown reports whether the From row offers a choice. The row is
// always there, and with one sender it only names it.
func fromPickerShown(tt *ui.Tester) bool {
	for _, role := range []ui.AccessRole{ui.RolePopUpButton, ui.RoleComboBox, ui.RoleMenuButton} {
		if _, ok := tt.AccessByRole(role, "From"); ok {
			return true
		}
	}
	return false
}
