package mail

import (
	"database/sql"
	"errors"
	"testing"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func TestDecodePendingTarget_SavedDraftRejectsTamperedColumns(t *testing.T) {
	t.Parallel()

	accountID, err := domainshared.NewAccountID("acct-1")
	if err != nil {
		t.Fatal(err)
	}
	attempt := domainmail.SendAttempt{
		OperationID: domainmail.NewSendOperationID(),
		CreatedAt:   time.Date(2030, 4, 2, 9, 0, 0, 0, time.UTC),
	}
	baseRow := func() storedPendingSend {
		return storedPendingSend{
			accountID:      accountID.Value(),
			operationID:    attempt.OperationID.UUID().String(),
			targetKind:     "saved_draft",
			recipientsJSON: sql.NullString{String: `["bob@example.test"]`, Valid: true},
			subject:        sql.NullString{String: "Synthetic subject", Valid: true},
			phase:          "send_may_have_dispatched",
			draftID:        sql.NullString{String: "draft-1", Valid: true},
		}
	}

	if _, err := decodePendingTarget(baseRow(), accountID, attempt); err != nil {
		t.Fatalf("decodePendingTarget(valid saved_draft) error = %v, want nil", err)
	}

	cases := map[string]func(*storedPendingSend){
		"unexpected recipient": func(r *storedPendingSend) {
			r.recipient = sql.NullString{String: "bob@example.test", Valid: true}
		},
		"unexpected sourceFolderID": func(r *storedPendingSend) {
			r.sourceFolderID = sql.NullString{String: "drafts", Valid: true}
		},
		"unexpected sourceMessageID": func(r *storedPendingSend) {
			r.sourceMessageID = sql.NullString{String: "msg-1", Valid: true}
		},
		"missing draftID": func(r *storedPendingSend) {
			r.draftID = sql.NullString{}
		},
	}

	for name, tamper := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			row := baseRow()
			tamper(&row)
			_, err := decodePendingTarget(row, accountID, attempt)
			if !errors.Is(err, appshared.ErrCacheInvalidData) {
				t.Fatalf("decodePendingTarget(%s) error = %v, want ErrCacheInvalidData", name, err)
			}
		})
	}
}
