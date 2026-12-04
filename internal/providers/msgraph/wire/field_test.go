package wire_test

import (
	"encoding/json"
	"errors"
	"testing"

	"einfach-mail/internal/domain/account"
	"einfach-mail/internal/providers/msgraph/transport"
	"einfach-mail/internal/providers/msgraph/wire"
)

func TestField_MissingVsNullVsValue(t *testing.T) {
	t.Parallel()

	type sample struct {
		A wire.Field[string] `json:"a"`
		B wire.Field[string] `json:"b"`
		C wire.Field[string] `json:"c"`
	}

	var got sample
	if err := json.Unmarshal([]byte(`{"b":null,"c":"hello"}`), &got); err != nil {
		t.Fatalf("Unmarshal: %v", err)
	}
	if !got.A.IsMissing() {
		t.Fatalf("A expected Missing, got state=%d", got.A.State)
	}
	if !got.B.IsNull() {
		t.Fatalf("B expected Null, got state=%d", got.B.State)
	}
	v, ok := got.C.Get()
	if !ok || v != "hello" {
		t.Fatalf("C = (%q, %v), want (hello, true)", v, ok)
	}
}

func TestPaginationBudget_Limits(t *testing.T) {
	t.Parallel()

	budget := wire.NewPaginationBudget()
	for range wire.MaxPaginationPages {
		if err := budget.BeginPage(); err != nil {
			t.Fatalf("BeginPage within cap failed: %v", err)
		}
	}
	if err := budget.BeginPage(); !errors.Is(err, transport.ErrPaginationLimitExceeded) {
		t.Fatalf("page over cap err = %v, want ErrPaginationLimitExceeded", err)
	}

	byteBudget := wire.NewPaginationBudget()
	if err := byteBudget.AddResponseBytes(wire.MaxPaginationResponseBytes); err != nil {
		t.Fatalf("exact 64 MiB byte cap failed: %v", err)
	}
	if err := byteBudget.AddResponseBytes(1); !errors.Is(err, transport.ErrPaginationLimitExceeded) {
		t.Fatalf("1 byte over 64 MiB err = %v, want ErrPaginationLimitExceeded", err)
	}
}

func TestGraphAccountCapabilities(t *testing.T) {
	t.Parallel()

	caps := wire.GraphAccountCapabilities()
	if !caps.CanReviewWritePermission() {
		t.Fatalf("Graph capabilities must enable mail write permission review")
	}
	if !caps.Mail().Supports(account.MailActionCopy) || !caps.Mail().Supports(account.MailActionSetJunkStatus) {
		t.Fatalf("Graph capabilities missing expected mail actions")
	}
	if !caps.Mail().Supports(account.MailActionMarkFolderRead) {
		t.Fatalf("Graph capabilities must advertise MarkFolderRead")
	}
	if caps.Mail().Supports(account.MailActionReplyAll) || caps.Mail().Supports(account.MailActionForward) {
		t.Fatalf("ReplyAll and Forward must remain disabled in GraphMailActions")
	}
	if !caps.Calendar().Supports(account.CalendarActionDeleteEvent) {
		t.Fatalf("Graph capabilities must advertise full calendar access")
	}
}
