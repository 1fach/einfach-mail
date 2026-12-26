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
)

func replyFiles(t *testing.T, names ...string) []domainmail.OutgoingAttachment {
	t.Helper()
	var out []domainmail.OutgoingAttachment
	for _, name := range names {
		out = append(out, applicationtest.Must(domainmail.NewOutgoingAttachment(name, "text/plain", []byte("synthetic "+name))))
	}
	return out
}

type replyKindSend struct {
	name       string
	send       func(t *testing.T, f *mailFixture, files []domainmail.OutgoingAttachment) (appmail.SendOutcome, error)
	singleCall string
	// draftWrites are the provider writes before the files go up, for the draft kinds.
	draftWrites []string
}

func replyKindSends() []replyKindSend {
	ctx := context.Background()
	return []replyKindSend{
		{
			name:       "reply",
			singleCall: "ReplyToMessage",
			send: func(t *testing.T, f *mailFixture, files []domainmail.OutgoingAttachment) (appmail.SendOutcome, error) {
				draft := applicationtest.Must(domainmail.NewReplyDraft(domainmail.NewReplySource(f.inbox, f.message), "hi").WithAttachments(files))
				return f.workflow.ReplyToMessage(ctx, draft, syncStart)
			},
		},
		{
			name:        "reply all",
			draftWrites: []string{"CreateReplyAllDraft", "SetReplyAllDraftRecipients"},
			send: func(t *testing.T, f *mailFixture, files []domainmail.OutgoingAttachment) (appmail.SendOutcome, error) {
				draft := applicationtest.Must(replyAllDraftFor(f, []string{"bob@example.test"}, nil).WithAttachments(files))
				return f.workflow.ReplyAllToMessage(ctx, draft, syncStart)
			},
		},
		{
			name:        "forward",
			draftWrites: []string{"CreateForwardDraft"},
			send: func(t *testing.T, f *mailFixture, files []domainmail.OutgoingAttachment) (appmail.SendOutcome, error) {
				draft := applicationtest.Must(forwardDraftFor(f).WithAttachments(files))
				return f.workflow.ForwardMessage(ctx, draft, syncStart)
			},
		},
	}
}

func TestReplyKindsRefuseFilesWithoutSendAttachmentsBeforeAnyMarkerOrWrite(t *testing.T) {
	t.Parallel()
	for _, kind := range replyKindSends() {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			f.provider.Capabilities = domainaccount.NewMailCapabilities(
				domainaccount.MailActionReply, domainaccount.MailActionReplyAll, domainaccount.MailActionForward)
			var writes []string
			f.provider.OnWrite = func(method string) { writes = append(writes, method) }

			_, err := kind.send(t, f, replyFiles(t, "a.txt"))
			if !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("err = %v, want ErrUnsupportedOperation", err)
			}
			if _, found := f.cache.Pending(); found {
				t.Fatal("a marker was staged for a send the account cannot make")
			}
			if len(writes) != 0 {
				t.Fatalf("provider writes = %v, want none", writes)
			}
		})
	}
}

func TestReplyKindsHandTheFilesToTheProviderOnce(t *testing.T) {
	t.Parallel()
	for _, kind := range replyKindSends() {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			var writes []string
			f.provider.OnWrite = func(method string) { writes = append(writes, method) }
			var uploaded []domainmail.OutgoingAttachment
			f.provider.AttachFilesFn = func(files []domainmail.OutgoingAttachment) error {
				uploaded = files
				return nil
			}

			outcome, err := kind.send(t, f, replyFiles(t, "a.txt", "b.txt"))
			if err != nil || outcome.Kind != appmail.SendAccepted {
				t.Fatalf("send = %+v, %v", outcome, err)
			}
			if _, found := f.cache.Pending(); found {
				t.Fatal("the marker outlived an accepted send")
			}
			if kind.singleCall != "" {
				// The reply is one request that carries the files, so the port that
				// uploads to a created draft stays unused.
				if !slices.Equal(writes, []string{kind.singleCall}) || len(uploaded) != 0 {
					t.Fatalf("writes = %v, uploaded = %d, want one %s", writes, len(uploaded), kind.singleCall)
				}
				if sent := f.provider.SentAttachments(); len(sent) != 1 || len(sent[0]) != 2 {
					t.Fatalf("sent files = %v, want both files in the one request", sent)
				}
				return
			}
			want := append(slices.Clone(kind.draftWrites), "AttachFilesToDraft", "SendDraft")
			if !slices.Equal(writes, want) {
				t.Fatalf("writes = %v, want %v", writes, want)
			}
			if len(uploaded) != 2 {
				t.Fatalf("uploaded files = %d, want 2", len(uploaded))
			}
		})
	}
}

func TestReplyKindsWithoutFilesNeverCallTheUploadPort(t *testing.T) {
	t.Parallel()
	for _, kind := range replyKindSends() {
		t.Run(kind.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			if outcome, err := kind.send(t, f, nil); err != nil || outcome.Kind != appmail.SendAccepted {
				t.Fatalf("send = %+v, %v", outcome, err)
			}
			if f.provider.Count("AttachFilesToDraft") != 0 {
				t.Fatal("a send without files wrote attachments")
			}
		})
	}
}

func TestDraftKindsNeverSendWhenTheFilesDidNotUpload(t *testing.T) {
	t.Parallel()
	for _, kind := range replyKindSends() {
		if kind.singleCall != "" {
			continue
		}
		for name, uploadErr := range map[string]error{
			"upload failed":     appmail.ErrAttachmentUploadFailed,
			"upload canceled":   appmail.ErrAttachmentUploadCanceled,
			"outcome uncertain": appmail.ErrSendOutcomeUnknown,
		} {
			t.Run(kind.name+" "+name, func(t *testing.T) {
				t.Parallel()
				f := newMailFixture(t).synced(t)
				f.provider.AttachFilesFn = func([]domainmail.OutgoingAttachment) error { return uploadErr }

				outcome, err := kind.send(t, f, replyFiles(t, "a.txt"))
				if err != nil || outcome.Kind != appmail.SendDraftNotSent {
					t.Fatalf("send = %+v, %v, want SendDraftNotSent", outcome, err)
				}
				if outcome.Step != appmail.DraftStepFiles {
					t.Fatalf("step = %v, want the file upload", outcome.Step)
				}
				if f.provider.Count("SendDraft") != 0 {
					t.Fatal("the draft was sent without its files")
				}
				pending, found := f.cache.Pending()
				if !found || pending.Phase().Kind() != domainmail.PhaseDraftReady {
					t.Fatal("the marker must stay draft-ready so the saved draft is not forgotten")
				}

				// Another attempt is refused while the marker stands, so nothing is replayed.
				f.provider.AttachFilesFn = nil
				_, err = kind.send(t, f, replyFiles(t, "a.txt"))
				var pendingErr *appmail.PendingResolutionRequiredError
				if !errors.As(err, &pendingErr) {
					t.Fatalf("second send error = %v, want PendingResolutionRequiredError", err)
				}
				if f.provider.Count("AttachFilesToDraft") != 1 || f.provider.Count(kind.draftWrites[0]) != 1 {
					t.Fatal("an unconfirmed send was retried")
				}
			})
		}
	}
}
