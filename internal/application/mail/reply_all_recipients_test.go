package mail_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func replyAllDraftFor(f *mailFixture, to, cc []string) domainmail.ReplyAllDraft {
	parse := func(values []string) []domainmail.Recipient {
		var out []domainmail.Recipient
		for _, v := range values {
			out = append(out, applicationtest.Must(domainmail.ParseRecipient(v)))
		}
		return out
	}
	recipients := applicationtest.Must(domainmail.NewReplyAllRecipients(parse(to), parse(cc)))
	return domainmail.NewReplyAllDraft(domainmail.NewReplySource(f.inbox, f.message), recipients, domainmail.NewPlainTextBody("reply all"))
}

func TestReplyAllSetsTheShownRecipientsOnTheDraftBeforeSending(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	draft := replyAllDraftFor(f, []string{"bob@example.test"}, []string{"carol@example.test"})

	var order []string
	var phaseAtSet domainmail.SendPhaseKind
	var set domainmail.ReplyAllRecipients
	f.provider.OnWrite = func(method string) {
		order = append(order, method)
		if method == "SetReplyAllDraftRecipients" {
			pending, _ := f.cache.Pending()
			phaseAtSet = pending.Phase().Kind()
		}
	}
	f.provider.SetDraftRecipientsFn = func(recipients domainmail.ReplyAllRecipients) error {
		set = recipients
		return nil
	}

	outcome, err := f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)
	if err != nil || outcome.Kind != appmail.SendAccepted {
		t.Fatalf("ReplyAllToMessage() = %+v, %v", outcome, err)
	}
	want := []string{"CreateReplyAllDraft", "SetReplyAllDraftRecipients", "SendDraft"}
	if !slices.Equal(order, want) {
		t.Fatalf("provider writes = %v, want %v", order, want)
	}
	if phaseAtSet != domainmail.PhaseDraftReady {
		t.Errorf("marker phase while setting recipients = %v, want draft-ready so the draft ID is durable first", phaseAtSet)
	}
	if !slices.Equal(set.To(), draft.Recipients().To()) || !slices.Equal(set.Cc(), draft.Recipients().Cc()) {
		t.Error("the draft received a different recipient set than the user was shown")
	}
}

func TestReplyAllNeverSendsWhenRecipientsAreNotConfirmed(t *testing.T) {
	t.Parallel()
	for name, patchErr := range map[string]error{
		"confirmation mismatch": errors.New("echoed recipients differ from the requested set"),
		"uncertain outcome":     appmail.ErrSendOutcomeUnknown,
		"definite rejection":    appmail.ErrSendRejected,
		"permission denied":     appshared.ErrAccessDenied,
		"deadline":              context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.provider.SetDraftRecipientsFn = func(domainmail.ReplyAllRecipients) error { return patchErr }
			draft := replyAllDraftFor(f, []string{"bob@example.test"}, nil)

			outcome, err := f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)
			if err != nil || outcome.Kind != appmail.SendDraftNotSent {
				t.Fatalf("ReplyAllToMessage() = %+v, %v; want SendDraftNotSent", outcome, err)
			}
			if outcome.Step != appmail.DraftStepRecipients {
				t.Fatalf("step = %v, want the recipients", outcome.Step)
			}
			if f.provider.Count("SendDraft") != 0 {
				t.Fatal("the draft was sent although its recipients were not confirmed")
			}
			pending, found := f.cache.Pending()
			if !found || pending.Phase().Kind() != domainmail.PhaseDraftReady {
				t.Fatal("the marker must stay draft-ready so the saved draft is not forgotten")
			}
			if id, _ := pending.Phase().DraftID().Get(); id != applicationtest.MessageID("draft") {
				t.Fatal("the marker lost the saved draft's ID")
			}
			if outcome.Pending.OperationID() != pending.OperationID() {
				t.Error("the outcome does not carry the stored marker")
			}

			f.provider.SetDraftRecipientsFn = nil
			_, err = f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)
			var pendingErr *appmail.PendingResolutionRequiredError
			if !errors.As(err, &pendingErr) {
				t.Fatalf("second ReplyAllToMessage() error = %v, want PendingResolutionRequiredError", err)
			}
			if f.provider.Count("CreateReplyAllDraft") != 1 || f.provider.Count("SetReplyAllDraftRecipients") != 1 {
				t.Fatal("an unconfirmed reply all was retried")
			}
		})
	}
}

func TestLoadReplyContextReadsTheSourceThroughTheProvider(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	source := domainmail.NewReplySource(f.inbox, f.message)

	want := domainmail.NewReplyContext(domainmail.NewReplyAddressing(nil, domainshared.None[domainmail.Recipient](), nil, nil), true)
	f.provider.ReplyContextFn = func() (domainmail.ReplyContext, error) { return want, nil }
	got, err := f.workflow.LoadReplyContext(context.Background(), source)
	if err != nil || !got.ForwardOmitsAttachments() {
		t.Fatalf("LoadReplyContext() = %+v, %v", got, err)
	}
	if f.writes() != 0 {
		t.Error("loading the reply context must not write")
	}

	other := domainmail.NewReplySource(applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox"), f.message)
	if _, err := f.workflow.LoadReplyContext(context.Background(), other); !errors.Is(err, appshared.ErrAccountMismatch) {
		t.Fatalf("LoadReplyContext(other account) error = %v", err)
	}
}
