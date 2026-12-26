package router_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	appaccount "einfach-mail/internal/application/account"
	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/router"
)

func TestRouter_ServerDraftsNeedTheirCapabilitiesBeforeDispatch(t *testing.T) {
	t.Parallel()
	accountID := applicationtest.AccountID("draft-acct")
	otherID := applicationtest.AccountID("other-acct")
	alias := applicationtest.Must(domainmail.ParseRecipient("billing@example.test"))
	to := applicationtest.Must(domainmail.ParseRecipient("bob@example.test"))
	version := applicationtest.Must(domainmail.NewDraftVersion("v1"))
	messageID := applicationtest.MessageID("draft-1")
	newContent := func(withFrom bool) domainmail.DraftContent {
		from := domainshared.None[domainmail.Recipient]()
		if withFrom {
			from = domainshared.Some(alias)
		}
		return applicationtest.Must(domainmail.NewDraftContent([]domainmail.Recipient{to}, nil, nil, "Subject", domainmail.NewPlainOutgoingBody("body"), from))
	}
	draftFor := func(account domainshared.AccountID, withFrom bool) domainmail.VersionedServerDraft {
		return applicationtest.ServerDraft(account, messageID, "v1", newContent(withFrom))
	}
	updateFor := func(account domainshared.AccountID, withFrom bool) domainmail.DraftUpdate {
		changed := applicationtest.Must(domainmail.NewDraftContent([]domainmail.Recipient{to}, nil, nil, "Changed", domainmail.NewPlainOutgoingBody("body"), newContent(withFrom).From()))
		return applicationtest.Must(domainmail.NewDraftUpdate(draftFor(account, withFrom), changed))
	}

	ctx := context.Background()
	calls := map[string]func(r *router.AccountProviderRouter, withFrom bool) error{
		"LoadServerDraft": func(r *router.AccountProviderRouter, _ bool) error {
			_, err := r.LoadServerDraft(ctx, accountID, messageID)
			return err
		},
		"CreateServerDraft": func(r *router.AccountProviderRouter, withFrom bool) error {
			_, err := r.CreateServerDraft(ctx, accountID, domainmail.NewDraftOperationID(), newContent(withFrom), nil)
			return err
		},
		"RecoverServerDraftCreation": func(r *router.AccountProviderRouter, _ bool) error {
			_, err := r.RecoverServerDraftCreation(ctx, accountID, domainmail.NewDraftOperationID())
			return err
		},
		"UpdateServerDraft": func(r *router.AccountProviderRouter, withFrom bool) error {
			_, err := r.UpdateServerDraft(ctx, accountID, updateFor(accountID, withFrom))
			return err
		},
		"DiscardServerDraft": func(r *router.AccountProviderRouter, _ bool) error {
			return r.DiscardServerDraft(ctx, accountID, messageID, version)
		},
		"SendSavedDraft": func(r *router.AccountProviderRouter, withFrom bool) error {
			return r.SendSavedDraft(ctx, accountID, draftFor(accountID, withFrom))
		},
	}
	usesFrom := map[string]bool{"CreateServerDraft": true, "UpdateServerDraft": true, "SendSavedDraft": true}
	save := domainaccount.MailActionSaveDraft
	send := domainaccount.MailActionSend
	aliasAction := domainaccount.MailActionSendFromAlias

	for name, call := range calls {
		cases := map[string]struct {
			actions  []domainaccount.MailAction
			withFrom bool
			wantErr  error
			wantSent int
		}{
			"no capability":           {actions: []domainaccount.MailAction{send, aliasAction}, wantErr: appshared.ErrUnsupportedOperation},
			"save-draft capability":   {actions: []domainaccount.MailAction{save, send}, wantSent: 1},
			"read-only is not saving": {actions: []domainaccount.MailAction{domainaccount.MailActionSetReadState}, wantErr: appshared.ErrUnsupportedOperation},
		}
		if usesFrom[name] {
			cases["alias without alias support"] = struct {
				actions  []domainaccount.MailAction
				withFrom bool
				wantErr  error
				wantSent int
			}{actions: []domainaccount.MailAction{save, send}, withFrom: true, wantErr: appshared.ErrUnsupportedOperation}
			cases["alias with alias support"] = struct {
				actions  []domainaccount.MailAction
				withFrom bool
				wantErr  error
				wantSent int
			}{actions: []domainaccount.MailAction{save, send, aliasAction}, withFrom: true, wantSent: 1}
		}
		if name == "SendSavedDraft" {
			cases["saving without sending"] = struct {
				actions  []domainaccount.MailAction
				withFrom bool
				wantErr  error
				wantSent int
			}{actions: []domainaccount.MailAction{save}, wantErr: appshared.ErrUnsupportedOperation}
			cases["sending without saving"] = struct {
				actions  []domainaccount.MailAction
				withFrom bool
				wantErr  error
				wantSent int
			}{actions: []domainaccount.MailAction{send}, wantErr: appshared.ErrUnsupportedOperation}
		}
		for label, tc := range cases {
			t.Run(name+"/"+label, func(t *testing.T) {
				t.Parallel()
				backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
					domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(tc.actions...), domainaccount.ViewOnlyCalendarCapabilities()))
				r := router.NewAccountProviderRouter(backend, nil, true)
				if _, err := r.ConnectAccount(ctx, appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
					t.Fatalf("ConnectAccount: %v", err)
				}
				err := call(r, tc.withFrom)
				if name == "RecoverServerDraftCreation" && errors.Is(err, appmail.ErrDraftCreationNotFound) {
					err = nil // the fake backend answers "no match", which proves the call reached it
				}
				if !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
					t.Fatalf("%s error = %v, want %v", name, err, tc.wantErr)
				}
				if got := backend.MailProvider.Count(name); got != tc.wantSent {
					t.Fatalf("backend saw %d %s calls, want %d", got, name, tc.wantSent)
				}
			})
		}
	}

	t.Run("a draft of another account never reaches the backend", func(t *testing.T) {
		t.Parallel()
		backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
			domainaccount.NewCapabilities(domainaccount.FullMailCapabilities(), domainaccount.ViewOnlyCalendarCapabilities()))
		r := router.NewAccountProviderRouter(backend, nil, true)
		if _, err := r.ConnectAccount(ctx, appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Fatalf("ConnectAccount: %v", err)
		}
		if _, err := r.UpdateServerDraft(ctx, accountID, updateFor(otherID, false)); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Errorf("UpdateServerDraft error = %v, want ErrAccountMismatch", err)
		}
		if err := r.SendSavedDraft(ctx, accountID, draftFor(otherID, false)); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Errorf("SendSavedDraft error = %v, want ErrAccountMismatch", err)
		}
		if _, err := r.LoadServerDraft(ctx, otherID, messageID); !errors.Is(err, appshared.ErrAccountMismatch) {
			t.Errorf("LoadServerDraft error = %v, want ErrAccountMismatch", err)
		}
		for _, name := range []string{"UpdateServerDraft", "SendSavedDraft", "LoadServerDraft"} {
			if got := backend.MailProvider.Count(name); got != 0 {
				t.Errorf("backend saw %d %s calls, want 0", got, name)
			}
		}
	})
}

func TestRouter_HTMLDraftsNeedSendHTMLBeforeDispatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("draft-acct")
	to := applicationtest.Must(domainmail.ParseRecipient("bob@example.test"))
	plain := applicationtest.Must(domainmail.NewDraftContent([]domainmail.Recipient{to}, nil, nil, "Subject",
		domainmail.NewPlainOutgoingBody("body"), domainshared.None[domainmail.Recipient]()))
	html := plain.WithBody(applicationtest.Must(domainmail.NewHTMLOutgoingBody("<p>body</p>", "body")))
	held := applicationtest.ServerDraft(accountID, applicationtest.MessageID("draft-1"), "v1", plain)
	calls := map[string]func(r *router.AccountProviderRouter) error{
		"CreateServerDraft": func(r *router.AccountProviderRouter) error {
			_, err := r.CreateServerDraft(ctx, accountID, domainmail.NewDraftOperationID(), html, nil)
			return err
		},
		"UpdateServerDraft": func(r *router.AccountProviderRouter) error {
			_, err := r.UpdateServerDraft(ctx, accountID, applicationtest.Must(domainmail.NewDraftUpdate(held, html)))
			return err
		},
	}
	base := []domainaccount.MailAction{domainaccount.MailActionSaveDraft, domainaccount.MailActionSend}
	for name, call := range calls {
		for label, tc := range map[string]struct {
			actions  []domainaccount.MailAction
			wantErr  error
			wantSent int
		}{
			"without SendHTML": {actions: base, wantErr: appshared.ErrUnsupportedOperation},
			"with SendHTML":    {actions: append(base[:2:2], domainaccount.MailActionSendHTML), wantSent: 1},
		} {
			t.Run(name+"/"+label, func(t *testing.T) {
				t.Parallel()
				backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
					domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(tc.actions...), domainaccount.ViewOnlyCalendarCapabilities()))
				r := router.NewAccountProviderRouter(backend, nil, true)
				if _, err := r.ConnectAccount(ctx, appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
					t.Fatalf("ConnectAccount: %v", err)
				}
				if err := call(r); !errors.Is(err, tc.wantErr) || (tc.wantErr == nil && err != nil) {
					t.Fatalf("error = %v, want %v", err, tc.wantErr)
				}
				if got := backend.MailProvider.Count(name); got != tc.wantSent {
					t.Fatalf("backend saw %d calls, want %d", got, tc.wantSent)
				}
			})
		}
	}
}

func TestRouter_DraftFilesNeedSendAttachmentsAndValidFilesBeforeDispatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	accountID := applicationtest.AccountID("draft-acct")
	to := applicationtest.Must(domainmail.ParseRecipient("bob@example.test"))
	content := applicationtest.Must(domainmail.NewDraftContent([]domainmail.Recipient{to}, nil, nil, "Subject", domainmail.NewPlainOutgoingBody("body"), domainshared.None[domainmail.Recipient]()))
	file := applicationtest.Must(domainmail.NewOutgoingAttachment("a.txt", "text/plain", []byte("12345")))
	attachmentID := applicationtest.Must(domainmail.NewAttachmentID("f1"))
	held := applicationtest.Must(applicationtest.ServerDraft(accountID, applicationtest.MessageID("draft-1"), "v1", content).WithAttachments([]domainmail.Attachment{
		applicationtest.Must(domainmail.NewAttachment(attachmentID, "old.txt", "text/plain", domainshared.Some(int64(3)), domainmail.AttachmentKindFile, false)),
	}))
	save, attach := domainaccount.MailActionSaveDraft, domainaccount.MailActionSendAttachments

	connect := func(t *testing.T, actions ...domainaccount.MailAction) (*router.AccountProviderRouter, *fakeBackend) {
		t.Helper()
		backend := newFakeBackend(appaccount.ProviderMicrosoftGraph, accountID,
			domainaccount.NewCapabilities(domainaccount.NewMailCapabilities(actions...), domainaccount.ViewOnlyCalendarCapabilities()))
		r := router.NewAccountProviderRouter(backend, nil, true)
		if _, err := r.ConnectAccount(ctx, appaccount.Microsoft365ConnectionRequest(), nil); err != nil {
			t.Fatalf("ConnectAccount: %v", err)
		}
		return r, backend
	}
	create := func(r *router.AccountProviderRouter, files []domainmail.OutgoingAttachment) error {
		_, err := r.CreateServerDraft(ctx, accountID, domainmail.NewDraftOperationID(), content, files)
		return err
	}
	filesUpdate := func(additions []domainmail.OutgoingAttachment, removals []domainmail.AttachmentID) domainmail.DraftUpdate {
		return applicationtest.Must(domainmail.NewDraftFilesUpdate(held, content, additions, removals))
	}

	t.Run("a create with files needs the attachment capability", func(t *testing.T) {
		t.Parallel()
		r, backend := connect(t, save)
		if err := create(r, []domainmail.OutgoingAttachment{file}); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("error = %v, want ErrUnsupportedOperation", err)
		}
		if backend.MailProvider.Count("CreateServerDraft") != 0 {
			t.Fatal("the create reached the backend")
		}
	})
	t.Run("a create with files reaches the backend with the capability", func(t *testing.T) {
		t.Parallel()
		r, backend := connect(t, save, attach)
		if err := create(r, []domainmail.OutgoingAttachment{file}); err != nil {
			t.Fatalf("error = %v", err)
		}
		if backend.MailProvider.Count("CreateServerDraft") != 1 {
			t.Fatal("the create did not reach the backend")
		}
	})
	t.Run("a create with no files needs no attachment capability", func(t *testing.T) {
		t.Parallel()
		r, _ := connect(t, save)
		if err := create(r, nil); err != nil {
			t.Fatalf("error = %v", err)
		}
	})
	t.Run("an update that changes files needs the attachment capability", func(t *testing.T) {
		t.Parallel()
		r, backend := connect(t, save)
		for name, update := range map[string]domainmail.DraftUpdate{
			"an addition": filesUpdate([]domainmail.OutgoingAttachment{file}, nil),
			"a removal":   filesUpdate(nil, []domainmail.AttachmentID{attachmentID}),
		} {
			if _, err := r.UpdateServerDraft(ctx, accountID, update); !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Errorf("%s: error = %v, want ErrUnsupportedOperation", name, err)
			}
		}
		if backend.MailProvider.Count("UpdateServerDraft") != 0 {
			t.Fatal("an update reached the backend")
		}
	})
	t.Run("an update that fills the file bounds reaches the backend", func(t *testing.T) {
		t.Parallel()
		r, backend := connect(t, save, attach)
		kept := make([]domainmail.Attachment, 0, domainmail.MaxOutgoingAttachments-1)
		for i := range domainmail.MaxOutgoingAttachments - 1 {
			kept = append(kept, applicationtest.Must(domainmail.NewAttachment(
				applicationtest.Must(domainmail.NewAttachmentID(fmt.Sprintf("k%d", i))), "k.txt", "text/plain", domainshared.Some(int64(1)), domainmail.AttachmentKindFile, false)))
		}
		full := applicationtest.Must(applicationtest.ServerDraft(accountID, applicationtest.MessageID("draft-2"), "v1", content).WithAttachments(kept))
		update := applicationtest.Must(domainmail.NewDraftFilesUpdate(full, content, []domainmail.OutgoingAttachment{file}, nil))
		if _, err := r.UpdateServerDraft(ctx, accountID, update); err != nil {
			t.Fatalf("error = %v", err)
		}
		if backend.MailProvider.Count("UpdateServerDraft") != 1 {
			t.Fatal("the update did not reach the backend")
		}
	})
	t.Run("an update with the capability reaches the backend", func(t *testing.T) {
		t.Parallel()
		r, backend := connect(t, save, attach)
		if _, err := r.UpdateServerDraft(ctx, accountID, filesUpdate(nil, []domainmail.AttachmentID{attachmentID})); err != nil {
			t.Fatalf("error = %v", err)
		}
		if backend.MailProvider.Count("UpdateServerDraft") != 1 {
			t.Fatal("the update did not reach the backend")
		}
	})
}
