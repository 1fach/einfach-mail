package mail_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func syntheticDraft(t *testing.T) domainmail.Draft {
	t.Helper()
	recipient := applicationtest.Must(domainmail.ParseRecipient("recipient@example.test"))
	subject := applicationtest.Must(domainmail.ParseSubject("Synthetic subject"))
	return domainmail.NewDraft(recipient, subject, "synthetic body")
}

// phaseAtWrites records the stored marker phase each time the provider is called.
func phaseAtWrites(f *mailFixture) *[]domainmail.SendPhaseKind {
	phases := new([]domainmail.SendPhaseKind)
	f.provider.OnWrite = func(string) {
		pending, found := f.cache.Pending()
		if !found {
			*phases = append(*phases, 0)
			return
		}
		*phases = append(*phases, pending.Phase().Kind())
	}
	return phases
}

func TestSendMessageStagesMarkerBeforeDispatch(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	phases := phaseAtWrites(f)

	outcome, err := f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart)
	if err != nil || outcome.Kind != appmail.SendAccepted {
		t.Fatalf("SendMessage() = %+v, %v", outcome, err)
	}
	if len(*phases) != 1 || (*phases)[0] != domainmail.PhaseSingleRequestMayHaveDispatched {
		t.Fatalf("marker phases at dispatch = %v", *phases)
	}
	if _, found := f.cache.Pending(); found {
		t.Fatal("accepted send kept its marker")
	}
}

func TestSendOutcomeUnknownIsNeverRetried(t *testing.T) {
	t.Parallel()
	for name, providerErr := range map[string]error{
		"provider unknown": appmail.ErrSendOutcomeUnknown,
		"deadline":         context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.provider.SendFn = func() error { return providerErr }

			outcome, err := f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart)
			if err != nil || outcome.Kind != appmail.SendOutcomeUnknown {
				t.Fatalf("SendMessage() = %+v, %v", outcome, err)
			}
			stored, found := f.cache.Pending()
			if !found || stored.OperationID() != outcome.Pending.OperationID() {
				t.Fatal("uncertain send lost its marker")
			}

			f.provider.SendFn = nil
			_, err = f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart)
			var pendingErr *appmail.PendingResolutionRequiredError
			if !errors.As(err, &pendingErr) || !errors.Is(err, appmail.ErrSendAlreadyPending) {
				t.Fatalf("second SendMessage() error = %v, want PendingResolutionRequiredError", err)
			}
			if f.provider.Count("SendMail") != 1 {
				t.Fatalf("SendMail called %d times; uncertain sends must not be retried", f.provider.Count("SendMail"))
			}

			if err := f.workflow.ResolvePendingSend(context.Background(), outcome.Pending.OperationID()); err != nil {
				t.Fatalf("ResolvePendingSend() error = %v", err)
			}
			if _, err := f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart); err != nil {
				t.Fatalf("SendMessage() after resolution error = %v", err)
			}
		})
	}
}

func TestSendRejectionClearsMarker(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.SendFn = func() error { return appmail.ErrSendRejected }
	if _, err := f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart); !errors.Is(err, appmail.ErrSendRejected) {
		t.Fatalf("SendMessage() error = %v, want ErrSendRejected", err)
	}
	if _, found := f.cache.Pending(); found {
		t.Fatal("rejected send kept its marker")
	}
}

func TestSendRejectionWithCacheFailureNeedsResolution(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.SendFn = func() error { return appmail.ErrSendRejected }
	f.cache.Fail("ClearPendingSend", appshared.ErrCacheUnavailable)
	_, err := f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart)
	var rejected *appmail.RejectedNeedsResolutionError
	if !errors.As(err, &rejected) || !errors.Is(err, appmail.ErrSendRejected) || !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("SendMessage() error = %v, want RejectedNeedsResolutionError", err)
	}
	if _, found := f.cache.Pending(); !found {
		t.Fatal("marker vanished although the cache could not clear it")
	}
}

func TestSendStageFailureDispatchesNothing(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.cache.Fail("StagePendingSend", appshared.ErrCacheUnavailable)
	if _, err := f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart); !errors.Is(err, appshared.ErrCacheUnavailable) {
		t.Fatalf("SendMessage() error = %v", err)
	}
	if f.writes() != 0 {
		t.Fatal("send dispatched without a durable marker")
	}
}

func TestReplyNeedsCachedSource(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	source := domainmail.NewReplySource(f.inbox, applicationtest.MessageID("missing"))
	if _, err := f.workflow.ReplyToMessage(context.Background(), domainmail.NewReplyDraft(source, "reply"), syncStart); !errors.Is(err, appmail.ErrReplySourceNotCached) {
		t.Fatalf("ReplyToMessage() error = %v, want ErrReplySourceNotCached", err)
	}
	if f.writes() != 0 || f.cache.Count("StagePendingSend") != 0 {
		t.Fatal("reply to an uncached source staged or dispatched")
	}

	source = domainmail.NewReplySource(f.inbox, f.message)
	outcome, err := f.workflow.ReplyToMessage(context.Background(), domainmail.NewReplyDraft(source, "reply"), syncStart)
	if err != nil || outcome.Kind != appmail.SendAccepted {
		t.Fatalf("ReplyToMessage() = %+v, %v", outcome, err)
	}
}

func TestReplyAllAdvancesMarkerThroughPhases(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	phases := phaseAtWrites(f)
	draft := domainmail.NewReplyAllDraft(domainmail.NewReplySource(f.inbox, f.message), domainmail.NewPlainTextBody("reply all"))

	outcome, err := f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)
	if err != nil || outcome.Kind != appmail.SendAccepted {
		t.Fatalf("ReplyAllToMessage() = %+v, %v", outcome, err)
	}
	want := []domainmail.SendPhaseKind{domainmail.PhaseCreateMayHaveDispatched, domainmail.PhaseSendMayHaveDispatched}
	if len(*phases) != len(want) || (*phases)[0] != want[0] || (*phases)[1] != want[1] {
		t.Fatalf("marker phases at dispatch = %v, want %v", *phases, want)
	}
}

func TestReplyAllDraftSendOutcomes(t *testing.T) {
	t.Parallel()
	t.Run("rejected draft send returns to draft ready", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.SendDraftFn = func() error { return appmail.ErrSendRejected }
		draft := domainmail.NewReplyAllDraft(domainmail.NewReplySource(f.inbox, f.message), domainmail.NewPlainTextBody("x"))
		if _, err := f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart); !errors.Is(err, appmail.ErrSendRejected) {
			t.Fatalf("ReplyAllToMessage() error = %v", err)
		}
		pending, found := f.cache.Pending()
		if !found || pending.Phase().Kind() != domainmail.PhaseDraftReady {
			t.Fatal("rejected draft send did not keep a draft-ready marker")
		}
		if id, _ := pending.Phase().DraftID().Get(); id != applicationtest.MessageID("draft") {
			t.Fatal("draft-ready marker lost the draft ID")
		}
	})
	t.Run("uncertain draft creation keeps the marker", func(t *testing.T) {
		t.Parallel()
		f := newMailFixture(t).synced(t)
		f.provider.CreateDraftFn = func() (domainshared.MessageID, error) {
			return domainshared.MessageID{}, appmail.ErrSendOutcomeUnknown
		}
		draft := domainmail.NewReplyAllDraft(domainmail.NewReplySource(f.inbox, f.message), domainmail.NewPlainTextBody("x"))
		outcome, err := f.workflow.ReplyAllToMessage(context.Background(), draft, syncStart)
		if err != nil || outcome.Kind != appmail.SendOutcomeUnknown {
			t.Fatalf("ReplyAllToMessage() = %+v, %v", outcome, err)
		}
		if pending, found := f.cache.Pending(); !found || pending.Phase().Kind() != domainmail.PhaseCreateMayHaveDispatched {
			t.Fatal("uncertain creation did not keep its marker")
		}
		if f.provider.Count("SendDraft") != 0 {
			t.Fatal("draft sent after uncertain creation")
		}
	})
}

func TestForwardReadsSourceBeforeStaging(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	recipients := applicationtest.Must(domainmail.NewRecipients([]domainmail.Recipient{
		applicationtest.Must(domainmail.ParseRecipient("recipient@example.test")),
	}))
	draft := domainmail.NewForwardDraft(domainmail.NewReplySource(f.inbox, f.message), recipients, domainmail.NewPlainTextBody("fyi"))

	f.provider.ForwardSourceFn = func() (domainmail.ForwardSourceText, error) {
		return domainmail.ForwardSourceText{}, appshared.ErrServiceUnavailable
	}
	if _, err := f.workflow.ForwardMessage(context.Background(), draft, syncStart); !errors.Is(err, appshared.ErrServiceUnavailable) {
		t.Fatalf("ForwardMessage() error = %v", err)
	}
	if f.cache.Count("StagePendingSend") != 0 || f.writes() != 0 {
		t.Fatal("forward staged a marker before reading its source")
	}

	f.provider.ForwardSourceFn = nil
	outcome, err := f.workflow.ForwardMessage(context.Background(), draft, syncStart)
	if err != nil || outcome.Kind != appmail.SendAccepted {
		t.Fatalf("ForwardMessage() = %+v, %v", outcome, err)
	}
	if f.provider.Count("CreateForwardDraft") != 1 || f.provider.Count("SendDraft") != 1 {
		t.Fatal("forward did not create and send one draft")
	}
}

func TestResolvePendingSendRequiresMatchingOperation(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.SendFn = func() error { return appmail.ErrSendOutcomeUnknown }
	if _, err := f.workflow.SendMessage(context.Background(), syntheticDraft(t), syncStart); err != nil {
		t.Fatal(err)
	}
	err := f.workflow.ResolvePendingSend(context.Background(), domainmail.NewSendOperationID())
	var pendingErr *appmail.PendingResolutionRequiredError
	if !errors.As(err, &pendingErr) {
		t.Fatalf("ResolvePendingSend(other) error = %v", err)
	}
	if _, found := f.cache.Pending(); !found {
		t.Fatal("mismatched resolution cleared the marker")
	}
}
