package mail_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func recipientOf(address string) domainmail.Recipient {
	return applicationtest.Must(domainmail.ParseRecipient(address))
}

// aliasFixture is a synced account whose verified senders are its primary
// address and one alias.
func aliasFixture(t *testing.T) *mailFixture {
	t.Helper()
	f := newMailFixture(t).synced(t)
	f.provider.Senders = []domainmail.Recipient{recipientOf("ada@example.test"), recipientOf("billing@example.test")}
	return f
}

// withoutSendFromAlias removes only the alias action from the provider.
func withoutSendFromAlias(f *mailFixture) {
	var actions []domainaccount.MailAction
	for action := domainaccount.MailActionSetReadState; action <= domainaccount.MailActionSendFromAlias; action++ {
		if action != domainaccount.MailActionSendFromAlias && f.provider.Capabilities.Supports(action) {
			actions = append(actions, action)
		}
	}
	f.provider.Capabilities = domainaccount.NewMailCapabilities(actions...)
}

// sendOperation is one of the four sends that can carry a chosen From.
type sendOperation struct {
	name string
	// send runs the operation from the given sender; none means the primary address.
	send func(f *mailFixture, from domainshared.Option[domainmail.Recipient]) (appmail.SendOutcome, error)
	// rejectSend makes the provider's final request fail with err.
	rejectSend func(f *mailFixture, err error)
	// viaDraft is true when the operation saves a draft before sending it.
	viaDraft bool
}

func sendOperations(t *testing.T) []sendOperation {
	source := func(f *mailFixture) domainmail.ReplySource {
		return domainmail.NewReplySource(f.inbox, f.message)
	}
	return []sendOperation{
		{
			name: "send",
			send: func(f *mailFixture, from domainshared.Option[domainmail.Recipient]) (appmail.SendOutcome, error) {
				draft := syntheticDraft(t)
				if chosen, ok := from.Get(); ok {
					draft = draft.WithFrom(chosen)
				}
				return f.workflow.SendMessage(context.Background(), draft, syncStart)
			},
			rejectSend: func(f *mailFixture, err error) { f.provider.SendFn = func() error { return err } },
		},
		{
			name: "reply",
			send: func(f *mailFixture, from domainshared.Option[domainmail.Recipient]) (appmail.SendOutcome, error) {
				draft := domainmail.NewReplyDraft(source(f), "reply")
				if chosen, ok := from.Get(); ok {
					draft = draft.WithFrom(chosen)
				}
				return f.workflow.ReplyToMessage(context.Background(), draft, syncStart)
			},
			rejectSend: func(f *mailFixture, err error) { f.provider.SendFn = func() error { return err } },
		},
		{
			name: "reply all",
			send: func(f *mailFixture, from domainshared.Option[domainmail.Recipient]) (appmail.SendOutcome, error) {
				draft := replyAllDraftFor(f, []string{"recipient@example.test"}, nil)
				if chosen, ok := from.Get(); ok {
					draft = draft.WithFrom(chosen)
				}
				return f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)
			},
			rejectSend: func(f *mailFixture, err error) { f.provider.SendDraftFn = func() error { return err } },
			viaDraft:   true,
		},
		{
			name: "forward",
			send: func(f *mailFixture, from domainshared.Option[domainmail.Recipient]) (appmail.SendOutcome, error) {
				to := applicationtest.Must(domainmail.NewRecipients([]domainmail.Recipient{recipientOf("recipient@example.test")}))
				draft := domainmail.NewForwardDraft(source(f), to, domainmail.NewPlainTextBody("fyi"))
				if chosen, ok := from.Get(); ok {
					draft = draft.WithFrom(chosen)
				}
				return f.workflow.ForwardMessage(context.Background(), draft, syncStart)
			},
			rejectSend: func(f *mailFixture, err error) { f.provider.SendDraftFn = func() error { return err } },
			viaDraft:   true,
		},
	}
}

func chosen(address string) domainshared.Option[domainmail.Recipient] {
	return domainshared.Some(recipientOf(address))
}

func TestVerifiedAliasIsSentFromOnEveryOperation(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			// The match ignores case: the composer sends what the provider listed,
			// but a differently cased address is the same mailbox.
			outcome, err := op.send(f, chosen("BILLING@example.test"))
			if err != nil || outcome.Kind != appmail.SendAccepted {
				t.Fatalf("send = %+v, %v", outcome, err)
			}
			froms := f.provider.SentFroms()
			if len(froms) != 1 {
				t.Fatalf("provider received %d requests, want 1", len(froms))
			}
			if got, ok := froms[0].Get(); !ok || got.Value() != "BILLING@example.test" {
				t.Errorf("provider From = %v, want the chosen alias", froms[0])
			}
			if _, found := f.cache.Pending(); found {
				t.Error("accepted send kept its marker")
			}
		})
	}
}

func TestPrimaryAddressNeedsNoAliasSupport(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			withoutSendFromAlias(f)
			outcome, err := op.send(f, domainshared.None[domainmail.Recipient]())
			if err != nil || outcome.Kind != appmail.SendAccepted {
				t.Fatalf("send = %+v, %v", outcome, err)
			}
			if f.provider.Count("VerifiedSenders") != 0 {
				t.Error("a primary-address send looked up verified senders")
			}
			if froms := f.provider.SentFroms(); len(froms) != 1 || froms[0].IsSome() {
				t.Errorf("provider From = %v, want none", froms)
			}
		})
	}
}

func TestUnverifiedSenderIsRefusedBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			_, err := op.send(f, chosen("stranger@example.test"))
			if !errors.Is(err, appmail.ErrSenderNotAllowed) {
				t.Fatalf("send error = %v, want ErrSenderNotAllowed", err)
			}
			if f.cache.Count("StagePendingSend") != 0 || f.writes() != 0 || f.provider.Count("ReadForwardSourceText") != 0 {
				t.Errorf("refused sender staged a marker or reached the provider: %v", f.provider.Calls())
			}
			if _, found := f.cache.Pending(); found {
				t.Error("refused sender left a marker")
			}
		})
	}
}

func TestSenderIsRefusedWhenTheProviderListsNoSenders(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			if _, err := op.send(f, chosen("billing@example.test")); !errors.Is(err, appmail.ErrSenderNotAllowed) {
				t.Fatalf("send error = %v, want ErrSenderNotAllowed", err)
			}
			if f.writes() != 0 {
				t.Error("refused sender reached the provider")
			}
		})
	}
}

func TestSenderLookupFailureIsRefusedWithoutAMarker(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			f.provider.VerifiedSendersFn = func() ([]domainmail.Recipient, error) { return nil, appshared.ErrServiceUnavailable }
			if _, err := op.send(f, chosen("billing@example.test")); !errors.Is(err, appshared.ErrServiceUnavailable) {
				t.Fatalf("send error = %v, want ErrServiceUnavailable", err)
			}
			if f.cache.Count("StagePendingSend") != 0 || f.writes() != 0 {
				t.Error("failed lookup staged a marker or reached the provider")
			}
		})
	}
}

func TestChosenSenderNeedsTheAliasCapability(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			withoutSendFromAlias(f)
			if _, err := op.send(f, chosen("billing@example.test")); !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("send error = %v, want ErrUnsupportedOperation", err)
			}
			if f.provider.Count("VerifiedSenders") != 0 || f.cache.Count("StagePendingSend") != 0 || f.writes() != 0 {
				t.Errorf("unsupported alias send went further: %v", f.provider.Calls())
			}
		})
	}
}

func TestRejectedSenderIsDefiniteAndNeverRetried(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			op.rejectSend(f, appmail.ErrSenderRejected)
			outcome, err := op.send(f, chosen("billing@example.test"))
			if !errors.Is(err, appmail.ErrSenderRejected) || errors.Is(err, appmail.ErrSendOutcomeUnknown) {
				t.Fatalf("send = %+v, %v, want a definite ErrSenderRejected", outcome, err)
			}
			pending, found := f.cache.Pending()
			switch {
			case op.viaDraft && (!found || pending.Phase().Kind() != domainmail.PhaseDraftReady):
				t.Error("rejected draft send did not return to draft-ready")
			case !op.viaDraft && found:
				t.Error("rejected single request kept its marker")
			}
			final := "SendMail"
			if op.viaDraft {
				final = "SendDraft"
			}
			if op.name == "reply" {
				final = "ReplyToMessage"
			}
			if got := f.provider.Count(final); got != 1 {
				t.Errorf("%s ran %d times, want exactly 1 and no retry", final, got)
			}
		})
	}
}

func TestRejectedSenderWhileCreatingADraftClearsTheMarker(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		if !op.viaDraft {
			continue
		}
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			f.provider.CreateDraftFn = func() (domainshared.MessageID, error) {
				return domainshared.MessageID{}, appmail.ErrSenderRejected
			}
			if _, err := op.send(f, chosen("billing@example.test")); !errors.Is(err, appmail.ErrSenderRejected) {
				t.Fatalf("send error = %v, want ErrSenderRejected", err)
			}
			if _, found := f.cache.Pending(); found {
				t.Error("a rejected draft creation kept its marker")
			}
			if f.provider.Count("SendDraft") != 0 {
				t.Error("a draft that was never created was sent")
			}
		})
	}
}

func TestSenderRefusalsAreNotPermissionErrors(t *testing.T) {
	t.Parallel()
	if slices.ContainsFunc([]error{appmail.ErrSenderNotAllowed, appmail.ErrSenderRejected}, func(err error) bool {
		return errors.Is(err, appmail.ErrSendPermissionRequired)
	}) {
		t.Fatal("a sender refusal is reported as missing send permission")
	}
}

func TestSenderLookupHoldsNoAccountReservation(t *testing.T) {
	t.Parallel()
	for _, op := range sendOperations(t) {
		t.Run(op.name, func(t *testing.T) {
			t.Parallel()
			f := aliasFixture(t)
			var reserveErr error
			f.provider.VerifiedSendersFn = func() ([]domainmail.Recipient, error) {
				reservation, err := f.reservations.ReserveAccount(f.account)
				if err != nil {
					reserveErr = err
				} else {
					reservation.Release()
				}
				return f.provider.Senders, nil
			}
			if _, err := op.send(f, chosen("billing@example.test")); err != nil {
				t.Fatalf("send error = %v", err)
			}
			if reserveErr != nil {
				t.Errorf("the sender lookup ran while the account was reserved: %v", reserveErr)
			}
		})
	}
}
