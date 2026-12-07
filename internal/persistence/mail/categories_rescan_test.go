package mail_test

import (
	"context"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func (f *rescanFixture) requireCategories(t *testing.T, label string, want map[domainshared.MessageID]string) {
	t.Helper()
	messages, err := f.env.cache.ListMessages(context.Background(), f.inbox)
	if err != nil || len(messages) != len(want) {
		t.Fatalf("%s: ListMessages = %d messages, %v; want %d", label, len(messages), err, len(want))
	}
	for _, message := range messages {
		wantValue, ok := want[message.ID()]
		if !ok {
			t.Errorf("%s: unexpected message %s", label, message.ID().Value())
			continue
		}
		if got := describeCategories(message.Metadata().Categories()); got != wantValue {
			t.Errorf("%s: %s categories = %s, want %s", label, message.ID().Value(), got, wantValue)
		}
	}
}

func upsertCategorized(id domainshared.MessageID, hours int, value categoriesOption) domainmail.DeltaChange {
	change := upsertWithBoth(id, hours, false, domainmail.ImportanceNormal)
	patch, _ := change.Upsert()
	patch.SetCategories(value)
	return domainmail.NewUpsertChange(id, patch)
}

// Migration 26 must start a real replacement scan from every earlier schema:
// the scan prunes a message the server dropped, rows stay readable meanwhile
// with unknown categories, and the catalog table starts empty.
func TestCategoriesMigrationStartsAReplacementScanThatPrunesDroppedMessages(t *testing.T) {
	t.Parallel()
	for _, from := range []int{25, 24, 22, 21, 20} {
		t.Run(schemaName(from), func(t *testing.T) {
			t.Parallel()
			f := newUpgradedRescanFixture(t, from)
			ctx := context.Background()

			state := f.state(t)
			if !state.IsRebuilding() || state.IsSynchronized() || state.Request().IsSome() {
				t.Fatalf("migrated state = %v, want a replacement scan that awaits the initial query", state)
			}
			f.requireCategories(t, "after the upgrade", map[domainshared.MessageID]string{
				f.a: "unknown", f.b: "unknown", f.ghost: "unknown",
			})
			f.requireMarkersSurvive(t, "after the upgrade")
			if catalog, err := f.env.cache.ListMasterCategories(ctx, f.env.accountID); err != nil || len(catalog) != 0 {
				t.Fatalf("catalog after the upgrade = %v, %v; want empty", catalog, err)
			}

			done := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{
					upsertCategorized(f.a, 3, someCategories(t, "Work", "Home")),
					upsertCategorized(f.b, 2, someCategories(t)),
				},
				domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta-new")),
			)
			final, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, state, done, rescanCutoff.Add(timeHours(5)))
			if err != nil {
				t.Fatalf("complete round failed: %v", err)
			}
			if final.IsRebuilding() || !final.IsSynchronized() {
				t.Fatalf("final state = %v, want synchronized and not rebuilding", final)
			}
			f.requireCategories(t, "after the complete round", map[domainshared.MessageID]string{
				f.a: "[Work,Home]", f.b: "[]",
			})
			if _, found, err := f.env.cache.LoadPendingSend(ctx, f.env.accountID); err != nil || !found {
				t.Errorf("pending send after the scan = (%v, %v), want it kept", found, err)
			}
		})
	}
}
