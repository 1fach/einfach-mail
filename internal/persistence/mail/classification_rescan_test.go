package mail_test

import (
	"context"
	"testing"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func (f *rescanFixture) requireClassifications(t *testing.T, label string, want map[domainshared.MessageID]classificationOption) {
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
		if got := message.Metadata().InferenceClassification(); got != wantValue {
			t.Errorf("%s: %s classification = %v, want %v", label, message.ID().Value(), got, wantValue)
		}
	}
}

func upsertClassified(id domainshared.MessageID, hours int, value domainmail.InferenceClassification) domainmail.DeltaChange {
	change := upsertWithBoth(id, hours, false, domainmail.ImportanceNormal)
	patch, _ := change.Upsert()
	patch.SetInferenceClassification(domainshared.Some(value))
	return domainmail.NewUpsertChange(id, patch)
}

// Migration 25 must start a real replacement scan from every earlier schema:
// the scan prunes a message the server dropped, and a migrated row shows no
// classification until the scan reaches it.
func TestClassificationMigrationStartsAReplacementScanThatPrunesDroppedMessages(t *testing.T) {
	t.Parallel()
	for _, from := range []int{24, 22, 21, 20} {
		t.Run(schemaName(from), func(t *testing.T) {
			t.Parallel()
			f := newUpgradedRescanFixture(t, from)
			ctx := context.Background()
			unknown := classificationUnknown()

			state := f.state(t)
			if !state.IsRebuilding() || state.IsSynchronized() || state.Request().IsSome() {
				t.Fatalf("migrated state = %v, want a replacement scan that awaits the initial query", state)
			}
			f.requireClassifications(t, "after the upgrade", map[domainshared.MessageID]classificationOption{
				f.a: unknown, f.b: unknown, f.ghost: unknown,
			})
			f.requireMarkersSurvive(t, "after the upgrade")

			done := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{
					upsertClassified(f.a, 3, domainmail.InferenceClassificationFocused),
					upsertClassified(f.b, 2, domainmail.InferenceClassificationOther),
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
			f.requireClassifications(t, "after the complete round", map[domainshared.MessageID]classificationOption{
				f.a: classificationOf(domainmail.InferenceClassificationFocused),
				f.b: classificationOf(domainmail.InferenceClassificationOther),
			})
			if _, found, err := f.env.cache.LoadPendingSend(ctx, f.env.accountID); err != nil || !found {
				t.Errorf("pending send after the scan = (%v, %v), want it kept", found, err)
			}
		})
	}
}

// An interrupted scan prunes nothing and resumes where it stopped, even after
// the cache is reopened.
func TestInterruptedClassificationScanPrunesNothingAndResumes(t *testing.T) {
	t.Parallel()
	for _, from := range []int{24, 22} {
		t.Run(schemaName(from), func(t *testing.T) {
			t.Parallel()
			f := newUpgradedRescanFixture(t, from)
			ctx := context.Background()
			unknown := classificationUnknown()

			first := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{upsertClassified(f.a, 3, domainmail.InferenceClassificationOther)},
				domainmail.NextDeltaPage(domainmail.NewDeltaLink("https://example.test/page-2")),
			)
			interrupted, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, f.state(t), first, rescanCutoff.Add(timeHours(5)))
			if err != nil {
				t.Fatalf("first page failed: %v", err)
			}
			if !interrupted.IsRebuilding() || !interrupted.NextLink().IsSome() {
				t.Fatalf("state after the first page = %v, want a scan resuming at its next link", interrupted)
			}

			f.env.reopen(t)
			resumed := f.state(t)
			if !resumed.IsRebuilding() || resumed.Request() != interrupted.NextLink() {
				t.Fatalf("state after reopening = %v, want the scan to resume at %v", resumed, interrupted.NextLink())
			}
			f.requireClassifications(t, "after reopening mid-scan", map[domainshared.MessageID]classificationOption{
				f.a: classificationOf(domainmail.InferenceClassificationOther), f.b: unknown, f.ghost: unknown,
			})
			f.requireMarkersSurvive(t, "after reopening mid-scan")

			last := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{upsertClassified(f.b, 2, domainmail.InferenceClassificationFocused)},
				domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta-new")),
			)
			if _, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, resumed, last, rescanCutoff.Add(timeHours(6))); err != nil {
				t.Fatalf("last page failed: %v", err)
			}
			f.requireClassifications(t, "after the resumed scan completes", map[domainshared.MessageID]classificationOption{
				f.a: classificationOf(domainmail.InferenceClassificationOther),
				f.b: classificationOf(domainmail.InferenceClassificationFocused),
			})
		})
	}
}
