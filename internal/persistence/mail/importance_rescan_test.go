package mail_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func (f *rescanFixture) requireImportance(t *testing.T, label string, want map[domainshared.MessageID]importanceOption) {
	t.Helper()
	messages, err := f.env.cache.ListMessages(context.Background(), f.inbox)
	if err != nil || len(messages) != len(want) {
		t.Fatalf("%s: ListMessages = %d messages, %v; want %d", label, len(messages), err, len(want))
	}
	for _, message := range messages {
		wantLevel, ok := want[message.ID()]
		if !ok {
			t.Errorf("%s: unexpected message %s", label, message.ID().Value())
			continue
		}
		if got := message.Metadata().Importance(); got != wantLevel {
			t.Errorf("%s: %s importance = %v, want %v", label, message.ID().Value(), got, wantLevel)
		}
	}
}

// upsertWithBoth sets both migrated fields, as a replacement scan does for
// every message it returns.
func upsertWithBoth(id domainshared.MessageID, hours int, attachments bool, level domainmail.Importance) domainmail.DeltaChange {
	change := upsertWithAttachments(id, rescanCutoff.Add(timeHours(hours)), optionalFlag(domainshared.Some(attachments)))
	patch, _ := change.Upsert()
	patch.SetImportance(domainshared.Some(level))
	return domainmail.NewUpsertChange(id, patch)
}

// Migration 22 must start a real replacement scan, from a cache that finished
// schema 21's scan (21) and from one that never ran it (20): both end in one
// scan that prunes a message the server dropped, and a migrated row shows no
// importance until the scan reaches it.
func TestImportanceMigrationStartsAReplacementScanThatPrunesDroppedMessages(t *testing.T) {
	t.Parallel()
	for _, from := range []int{21, 20} {
		t.Run(schemaName(from), func(t *testing.T) {
			t.Parallel()
			f := newUpgradedRescanFixture(t, from)
			ctx := context.Background()
			unknown := importanceUnknown()

			state := f.state(t)
			if !state.IsRebuilding() || state.IsSynchronized() || state.Request().IsSome() {
				t.Fatalf("migrated state = %v, want a replacement scan that awaits the initial query", state)
			}
			f.requireImportance(t, "after the upgrade", map[domainshared.MessageID]importanceOption{
				f.a: unknown, f.b: unknown, f.ghost: unknown,
			})
			f.requireMarkersSurvive(t, "after the upgrade")

			done := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{
					upsertWithBoth(f.a, 3, true, domainmail.ImportanceHigh),
					upsertWithBoth(f.b, 2, false, domainmail.ImportanceNormal),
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
			f.requireImportance(t, "after the complete round", map[domainshared.MessageID]importanceOption{
				f.a: importanceLevel(domainmail.ImportanceHigh), f.b: importanceLevel(domainmail.ImportanceNormal),
			})
			f.requireVisible(t, "after the complete round", map[domainshared.MessageID]domainshared.Option[bool]{
				f.a: domainshared.Some(true), f.b: domainshared.Some(false),
			})
			if _, found, err := f.env.cache.LoadPendingSend(ctx, f.env.accountID); err != nil || !found {
				t.Errorf("pending send after the scan = (%v, %v), want it kept", found, err)
			}
		})
	}
}

// An interrupted scan prunes nothing and resumes where it stopped, even after
// the cache is reopened.
func TestInterruptedImportanceScanPrunesNothingAndResumes(t *testing.T) {
	t.Parallel()
	for _, from := range []int{21, 20} {
		t.Run(schemaName(from), func(t *testing.T) {
			t.Parallel()
			f := newUpgradedRescanFixture(t, from)
			ctx := context.Background()
			unknown := importanceUnknown()

			first := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{upsertWithBoth(f.a, 3, true, domainmail.ImportanceHigh)},
				domainmail.NextDeltaPage(domainmail.NewDeltaLink("https://example.test/page-2")),
			)
			interrupted, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, f.state(t), first, rescanCutoff.Add(timeHours(5)))
			if err != nil {
				t.Fatalf("first page failed: %v", err)
			}
			if !interrupted.IsRebuilding() || !interrupted.NextLink().IsSome() {
				t.Fatalf("state after the first page = %v, want a scan resuming at its next link", interrupted)
			}
			f.requireImportance(t, "mid-scan", map[domainshared.MessageID]importanceOption{
				f.a: importanceLevel(domainmail.ImportanceHigh), f.b: unknown, f.ghost: unknown,
			})

			f.env.reopen(t)
			resumed := f.state(t)
			if !resumed.IsRebuilding() || resumed.Request() != interrupted.NextLink() {
				t.Fatalf("state after reopening = %v, want the scan to resume at %v", resumed, interrupted.NextLink())
			}
			f.requireImportance(t, "after reopening mid-scan", map[domainshared.MessageID]importanceOption{
				f.a: importanceLevel(domainmail.ImportanceHigh), f.b: unknown, f.ghost: unknown,
			})
			f.requireMarkersSurvive(t, "after reopening mid-scan")

			last := domainmail.NewDeltaPage(
				[]domainmail.DeltaChange{upsertWithBoth(f.b, 2, false, domainmail.ImportanceLow)},
				domainmail.CompletedDeltaRound(domainmail.NewDeltaLink("https://example.test/delta-new")),
			)
			if _, err := f.env.cache.CommitMessageDeltaPage(ctx, f.inbox, resumed, last, rescanCutoff.Add(timeHours(6))); err != nil {
				t.Fatalf("last page failed: %v", err)
			}
			f.requireImportance(t, "after the resumed scan completes", map[domainshared.MessageID]importanceOption{
				f.a: importanceLevel(domainmail.ImportanceHigh), f.b: importanceLevel(domainmail.ImportanceLow),
			})
		})
	}
}

func timeHours(n int) time.Duration { return time.Duration(n) * time.Hour }

func schemaName(version int) string { return fmt.Sprintf("from schema %d", version) }
