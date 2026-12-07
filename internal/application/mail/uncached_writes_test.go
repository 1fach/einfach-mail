package mail_test

import (
	"context"
	"errors"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
)

// A server search result the cache lacks must never reach a provider write:
// the disabled buttons are not the only guard. Every cache-backed write
// refuses a message that is not cached, before it stages a marker or sends a
// request.
func TestEveryCacheBackedWriteRefusesAnUncachedMessage(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	missing := applicationtest.MessageID("not-cached")
	recipients := applicationtest.Must(domainmail.NewRecipients([]domainmail.Recipient{
		applicationtest.Must(domainmail.ParseRecipient("recipient@example.test")),
	}))
	replyAllRecipients := applicationtest.Must(domainmail.NewReplyAllRecipients(
		[]domainmail.Recipient{applicationtest.Must(domainmail.ParseRecipient("recipient@example.test"))}, nil))

	for name, tc := range map[string]struct {
		want error
		do   func(f *mailFixture) error
	}{
		"mark read": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageReadState(ctx, f.inbox, missing, domainmail.ReadStateRead)
			return err
		}},
		"categories": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageCategories(ctx, f.inbox, missing, nil)
			return err
		}},
		"flag": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageFollowUpFlagStatus(ctx, f.inbox, missing, domainmail.FollowUpFlagged)
			return err
		}},
		"move": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.MoveMessage(ctx, f.inbox, missing, f.custom)
			return err
		}},
		"copy": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.CopyMessage(ctx, f.inbox, missing, f.custom)
			return err
		}},
		"archive": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.MoveMessageToWellKnownFolder(ctx, f.inbox, missing, domainmail.FolderKindArchive)
			return err
		}},
		"delete": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.MoveMessageToWellKnownFolder(ctx, f.inbox, missing, domainmail.FolderKindDeletedItems)
			return err
		}},
		"junk": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetJunkStatus(ctx, f.inbox, missing, domainmail.JunkStatusJunk)
			return err
		}},
		"not junk": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetJunkStatus(ctx, f.junk, missing, domainmail.JunkStatusNotJunk)
			return err
		}},
		"permanent delete": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.PermanentlyDeleteMessage(ctx, f.deleted, missing)
			return err
		}},
		"move to other": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.inbox, missing, domainmail.InferenceClassificationOther)
			return err
		}},
		"always move to other": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.ReclassifySender(ctx, f.inbox, missing, domainmail.InferenceClassificationOther)
			return err
		}},
		"reply": {appmail.ErrReplySourceNotCached, func(f *mailFixture) error {
			draft := domainmail.NewReplyDraft(domainmail.NewReplySource(f.inbox, missing), "reply")
			_, err := f.workflow.ReplyToMessage(ctx, draft, syncStart)
			return err
		}},
		"reply all": {appmail.ErrReplySourceNotCached, func(f *mailFixture) error {
			draft := domainmail.NewReplyAllDraft(domainmail.NewReplySource(f.inbox, missing), replyAllRecipients, domainmail.NewPlainTextBody("x"))
			_, err := f.workflow.ReplyAllToMessage(ctx, draft, syncStart)
			return err
		}},
		"forward": {appmail.ErrReplySourceNotCached, func(f *mailFixture) error {
			draft := domainmail.NewForwardDraft(domainmail.NewReplySource(f.inbox, missing), recipients, domainmail.NewPlainTextBody("x"))
			_, err := f.workflow.ForwardMessage(ctx, draft, syncStart)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			err := tc.do(f)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if f.writes() != 0 {
				t.Fatalf("an uncached message reached %d provider writes: %v", f.writes(), f.provider.Calls())
			}
			if f.cache.WriteMarker(f.inbox) || f.cache.Count("StagePendingSend") != 0 {
				t.Fatal("an uncached message staged a recovery marker")
			}
		})
	}
}
