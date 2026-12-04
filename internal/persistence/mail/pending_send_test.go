package mail_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestPendingSendLifecycleAllTargetsAndReopen(t *testing.T) {
	t.Parallel()

	env := newMailTestEnv(t)
	ctx := context.Background()
	now := time.Date(2030, 1, 7, 10, 0, 0, 0, time.UTC)

	r1, _ := domainmail.ParseRecipient("ada@example.test")
	r2, _ := domainmail.ParseRecipient("grace@example.test")
	subj, _ := domainmail.ParseSubject("Synthetic Subject")
	source := domainmail.NewReplySource(
		applicationtest.FolderRef(env.accountID, "inbox"),
		applicationtest.MessageID("src-1"),
	)
	draftID := applicationtest.MessageID("draft-1")

	// 1. NewMessage + ClearPendingSend.
	newMsg := domainmail.NewPendingNewMessage(
		env.accountID,
		domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: now},
		r1,
		subj,
	)
	if err := env.cache.StagePendingSend(ctx, newMsg); err != nil {
		t.Fatalf("StagePendingSend(new) failed: %v", err)
	}
	if err := env.cache.StagePendingSend(ctx, newMsg); !errors.Is(err, appmail.ErrSendAlreadyPending) {
		t.Fatalf("duplicate StagePendingSend error = %v, want ErrSendAlreadyPending", err)
	}
	if err := env.cache.ClearPendingSend(ctx, env.accountID, domainmail.NewSendOperationID()); !errors.Is(err, appmail.ErrPendingSendMismatch) {
		t.Fatalf("ClearPendingSend mismatch = %v, want ErrPendingSendMismatch", err)
	}
	if err := env.cache.ClearPendingSend(ctx, env.accountID, newMsg.OperationID()); err != nil {
		t.Fatalf("ClearPendingSend failed: %v", err)
	}
	if err := env.cache.ClearPendingSend(ctx, env.accountID, newMsg.OperationID()); !errors.Is(err, appmail.ErrPendingSendNotFound) {
		t.Fatalf("ClearPendingSend when absent = %v, want ErrPendingSendNotFound", err)
	}

	// 2. Reply.
	reply := domainmail.NewPendingReply(
		source,
		domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: now},
		domainshared.Some("Re: Synthetic"),
	)
	if err := env.cache.StagePendingSend(ctx, reply); err != nil {
		t.Fatalf("StagePendingSend(reply) failed: %v", err)
	}
	loaded, found, err := env.cache.LoadPendingSend(ctx, env.accountID)
	if err != nil || !found || loaded.Target().Kind() != domainmail.SendTargetReply {
		t.Fatalf("LoadPendingSend(reply) = (%v, %v, %v)", loaded, found, err)
	}
	if err := env.cache.ClearPendingSend(ctx, env.accountID, reply.OperationID()); err != nil {
		t.Fatalf("ClearPendingSend(reply) failed: %v", err)
	}

	// 3. Forward with phase transitions + reopen persistence.
	recipients, _ := domainmail.NewRecipients([]domainmail.Recipient{r1, r2})
	fwd := domainmail.NewPendingForward(
		source,
		recipients,
		domainmail.SendAttempt{OperationID: domainmail.NewSendOperationID(), CreatedAt: now},
		domainshared.Some("Fwd: Synthetic"),
	)
	if err := env.cache.StagePendingSend(ctx, fwd); err != nil {
		t.Fatalf("StagePendingSend(forward) failed: %v", err)
	}
	ready, err := fwd.WithCreatedDraft(draftID)
	if err != nil {
		t.Fatalf("WithCreatedDraft failed: %v", err)
	}
	if err := env.cache.AdvancePendingSend(ctx, fwd, ready); err != nil {
		t.Fatalf("AdvancePendingSend(create->draftReady) failed: %v", err)
	}
	// Stale expected must fail with ErrPendingSendMismatch.
	if err := env.cache.AdvancePendingSend(ctx, fwd, ready); !errors.Is(err, appmail.ErrPendingSendMismatch) {
		t.Fatalf("stale AdvancePendingSend = %v, want ErrPendingSendMismatch", err)
	}
	sending, err := ready.BeforeDraftSend()
	if err != nil {
		t.Fatalf("BeforeDraftSend failed: %v", err)
	}
	if err := env.cache.AdvancePendingSend(ctx, ready, sending); err != nil {
		t.Fatalf("AdvancePendingSend(draftReady->sending) failed: %v", err)
	}

	reopened := env.reopen(t)
	recovered, found, err := reopened.LoadPendingSend(ctx, env.accountID)
	if err != nil || !found {
		t.Fatalf("LoadPendingSend after reopen = (%v, %v), want found", found, err)
	}
	if recovered.Phase().Kind() != domainmail.PhaseSendMayHaveDispatched {
		t.Fatalf("recovered phase = %v, want SendMayHaveDispatched", recovered.Phase())
	}
	if gotDraft, ok := recovered.Phase().DraftID().Get(); !ok || gotDraft != draftID {
		t.Fatalf("recovered draftID = (%v, %v), want %v", gotDraft, ok, draftID)
	}
	if len(recovered.Target().Recipients()) != 2 {
		t.Fatalf("recovered forward recipients = %d, want 2", len(recovered.Target().Recipients()))
	}

	// Rejected draft send transitions back to DraftReady.
	rejectedReady, err := recovered.AfterRejectedDraftSend()
	if err != nil {
		t.Fatalf("AfterRejectedDraftSend failed: %v", err)
	}
	if err := reopened.AdvancePendingSend(ctx, recovered, rejectedReady); err != nil {
		t.Fatalf("AdvancePendingSend(sending->draftReady) failed: %v", err)
	}
	// Invalid transition (skipping DraftReady -> CreateMayHaveDispatched) fails with ErrCacheInvalidData.
	if err := reopened.AdvancePendingSend(ctx, rejectedReady, fwd); !errors.Is(err, appshared.ErrCacheInvalidData) {
		t.Fatalf("invalid phase transition error = %v, want ErrCacheInvalidData", err)
	}
	if err := reopened.ClearPendingSend(ctx, env.accountID, fwd.OperationID()); err != nil {
		t.Fatalf("ClearPendingSend(forward) failed: %v", err)
	}
}
