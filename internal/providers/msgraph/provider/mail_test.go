package provider_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/provider"
)

func connectWithMux(t *testing.T, handler func(w http.ResponseWriter, r *http.Request), clock func() time.Time) (*provider.Provider, shared.AccountID) {
	t.Helper()
	var tokenCalls atomic.Int32
	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := tokenCalls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			tok := "access-1"
			if n > 1 {
				tok = "access-refreshed"
			}
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"` + tok + `","refresh_token":"refresh-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"account-mail","displayName":"Mail User"}`))
		default:
			handler(w, r)
		}
	}), testProviderOpts{
		browser: completeCallbackBrowser("code-mail", nil),
		clock:   clock,
	})
	acc := connectTestAccount(t, p)
	return p, acc.Profile.ID()
}

func TestProvider_MailReadsFoldersDeltaAndMessages(t *testing.T) {
	t.Parallel()

	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders":
			if r.URL.RawQuery == "includeHiddenFolders=true" {
				_, _ = w.Write([]byte(`{"value":[{"id":"inbox-id","parentFolderId":"msgroot","isHidden":false},{"id":"search-id","parentFolderId":"msgroot","isHidden":true,"@odata.type":"#microsoft.graph.mailSearchFolder"}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"value":[{"id":"inbox-id","displayName":"Inbox","isHidden":false,"unreadItemCount":3}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/inbox-id/childFolders":
			_, _ = w.Write([]byte(`{"value":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/search-id/childFolders":
			_, _ = w.Write([]byte(`{"value":[]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/inbox":
			_, _ = w.Write([]byte(`{"id":"inbox-id","displayName":"Inbox","isHidden":false}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/archive":
			w.WriteHeader(http.StatusNotFound)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1.0/me/mailFolders/") && strings.HasSuffix(r.URL.Path, "/messages/delta"):
			if r.URL.Query().Get("$deltatoken") == "expired" {
				w.Header().Set("Location", "https://"+r.Host+"/v1.0/me/mailFolders/inbox-id/messages/delta?$deltatoken=&$select=id,subject,from,sender,receivedDateTime,isRead,flag,bodyPreview,hasAttachments,importance")
				w.WriteHeader(http.StatusGone)
				return
			}
			deltaLink := "https://" + r.Host + "/v1.0/me/mailFolders/inbox-id/messages/delta?$deltatoken=tok2"
			_, _ = w.Write([]byte(`{"value":[{"id":"msg-1","subject":"Hello","receivedDateTime":"2030-01-07T10:00:00Z","isRead":false}],"@odata.deltaLink":"` + deltaLink + `"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/messages/msg-1":
			if strings.Contains(r.URL.RawQuery, "sentDateTime") {
				w.Header().Set("Preference-Applied", `IdType="ImmutableId", outlook.body-content-type="text"`)
				_, _ = w.Write([]byte(`{"id":"msg-1","subject":"Hello","sentDateTime":"2030-01-07T09:00:00Z","body":{"contentType":"text","content":"Original plain body"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"body":{"contentType":"html","content":"<p>Hello</p>"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)

	folders, err := p.ListFolders(context.Background(), accountID)
	if err != nil || len(folders) != 1 || folders[0].DisplayName() != "Inbox" {
		t.Fatalf("ListFolders = (%v, %v)", folders, err)
	}

	hierarchy, err := p.FreshFolderHierarchy(context.Background(), accountID)
	if err != nil || len(hierarchy.Entries()) != 2 {
		t.Fatalf("FreshFolderHierarchy = (%v, %v)", hierarchy, err)
	}

	inboxID, _ := shared.NewFolderID("inbox-id")
	inboxRef := domainmail.NewFolderReference(accountID, inboxID)

	wkInbox, found, err := p.WellKnownFolder(context.Background(), accountID, domainmail.FolderKindInbox)
	if err != nil || !found || wkInbox != inboxRef {
		t.Fatalf("WellKnownFolder(Inbox) = (%v, %t, %v)", wkInbox, found, err)
	}
	if _, found, err := p.WellKnownFolder(context.Background(), accountID, domainmail.FolderKindArchive); err != nil || found {
		t.Fatalf("WellKnownFolder(Archive) = (%t, %v), want (false, nil)", found, err)
	}

	kinds, err := p.FolderKinds(context.Background(), accountID)
	if err != nil {
		t.Fatalf("FolderKinds: %v", err)
	}
	var gotInboxID shared.FolderID
	var hasInbox bool
	for k, id := range kinds.Assignments() {
		if k == domainmail.FolderKindInbox {
			gotInboxID = id
			hasInbox = true
		}
	}
	if !hasInbox || gotInboxID != inboxID {
		t.Fatalf("FolderKinds inbox = (%v, %t)", gotInboxID, hasInbox)
	}

	deltaResp, err := p.MessageDeltaPage(context.Background(), inboxRef, shared.None[domainmail.DeltaLink]())
	if err != nil {
		t.Fatalf("MessageDeltaPage: %v", err)
	}
	page, _, isPage := deltaResp.Page()
	if !isPage || len(page.Changes()) != 1 {
		t.Fatalf("unexpected delta page: %+v", deltaResp)
	}

	// Expired continuation returns Reset.
	expiredLink := domainmail.NewDeltaLink(page.Progress().Link().Value()[:strings.Index(page.Progress().Link().Value(), "$deltatoken=")] + "$deltatoken=expired")
	resetResp, err := p.MessageDeltaPage(context.Background(), inboxRef, shared.Some(expiredLink))
	if err != nil {
		t.Fatalf("MessageDeltaPage(expired) err = %v", err)
	}
	if _, isReset := resetResp.Reset(); !isReset {
		t.Fatalf("expected delta reset response, got %+v", resetResp)
	}

	msgID, _ := shared.NewMessageID("msg-1")
	body, err := p.FetchMessageBody(context.Background(), inboxRef, msgID)
	if err != nil || body.Content() != "<p>Hello</p>" {
		t.Fatalf("FetchMessageBody = (%v, %v)", body, err)
	}

	src := domainmail.NewReplySource(inboxRef, msgID)
	fwdSrc, err := p.ReadForwardSourceText(context.Background(), accountID, src)
	if err != nil || fwdSrc.Body().Value() != "Original plain body" {
		t.Fatalf("ReadForwardSourceText = (%v, %v)", fwdSrc, err)
	}
}

func TestProvider_MailWritesFolderCapabilitiesAndZeroRetry(t *testing.T) {
	t.Parallel()

	var writeHits atomic.Int32
	var forceRateLimit atomic.Bool

	p, accountID := connectWithMux(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method != http.MethodGet {
			writeHits.Add(1)
			if forceRateLimit.Load() {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
		}

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/mailFolders":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"created-folder","displayName":"Projects"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/v1.0/me/messages/msg-1":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, hasIsRead := body["isRead"]; hasIsRead {
				_, _ = w.Write([]byte(`{"isRead":true}`))
				return
			}
			_, _ = w.Write([]byte(`{"flag":{"flagStatus":"flagged"}}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/move":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"msg-1","parentFolderId":"dest-folder"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/copy":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"msg-copy-2","parentFolderId":"dest-folder"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/src-folder/messages":
			_, _ = w.Write([]byte(`{"value":[{"id":"msg-u1","isReadReceiptRequested":false}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/$batch":
			_, _ = w.Write([]byte(`{"responses":[{"id":"1","status":200,"body":{"isRead":true}}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/sendMail":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/reply":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/createReplyAll":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-ra"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/msg-1/createForward":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"draft-fwd"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/messages/draft-ra/send":
			w.WriteHeader(http.StatusAccepted)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}, nil)

	srcID, _ := shared.NewFolderID("src-folder")
	destID, _ := shared.NewFolderID("dest-folder")
	srcRef := domainmail.NewFolderReference(accountID, srcID)
	destRef := domainmail.NewFolderReference(accountID, destID)
	msgID, _ := shared.NewMessageID("msg-1")

	// RenameFolder & MoveFolder stay unsupported without hitting HTTP.
	mailCaps, err := p.MailCapabilities(context.Background(), accountID)
	if err != nil || !mailCaps.Supports(domainaccount.MailActionSend) || !mailCaps.Supports(domainaccount.MailActionMarkFolderRead) ||
		mailCaps.Supports(domainaccount.MailActionRenameFolder) {
		t.Fatalf("unexpected MailCapabilities: %v, err=%v", mailCaps, err)
	}
	folderName, _ := domainmail.NewFolderDisplayName("Projects")
	if _, err := p.RenameFolder(context.Background(), accountID, appmail.FolderRenameRequest{Folder: srcRef, DisplayName: folderName}, srcRef); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("RenameFolder err = %v, want ErrUnsupportedOperation", err)
	}
	if _, err := p.MoveFolder(context.Background(), accountID, appmail.FolderMoveRequest{Folder: srcRef, Destination: destRef}); !errors.Is(err, appshared.ErrUnsupportedOperation) {
		t.Fatalf("MoveFolder err = %v, want ErrUnsupportedOperation", err)
	}
	if writeHits.Load() != 0 {
		t.Fatalf("unsupported folder writes hit server %d times", writeHits.Load())
	}

	// CreateFolder succeeds.
	createdRef, err := p.CreateFolder(context.Background(), accountID, appmail.FolderCreateRequest{DisplayName: folderName})
	if err != nil || createdRef.FolderID().Value() != "created-folder" {
		t.Fatalf("CreateFolder = (%v, %v)", createdRef, err)
	}

	// Message updates, move, copy, junk, mark-folder-read, send, reply, reply-all, forward, send draft.
	if state, err := p.SetMessageReadState(context.Background(), srcRef, msgID, domainmail.ReadStateRead); err != nil || state != domainmail.ReadStateRead {
		t.Fatalf("SetMessageReadState = (%v, %v)", state, err)
	}
	if flag, err := p.SetMessageFollowUpFlagStatus(context.Background(), srcRef, msgID, domainmail.FollowUpFlagged); err != nil || flag != domainmail.FollowUpFlagged {
		t.Fatalf("SetMessageFollowUpFlagStatus = (%v, %v)", flag, err)
	}
	if movedID, err := p.MoveMessage(context.Background(), srcRef, msgID, destRef); err != nil || movedID != msgID {
		t.Fatalf("MoveMessage = (%v, %v)", movedID, err)
	}
	if copiedID, err := p.CopyMessage(context.Background(), srcRef, msgID, destRef); err != nil || copiedID.Value() != "msg-copy-2" {
		t.Fatalf("CopyMessage = (%v, %v)", copiedID, err)
	}
	if junkID, err := p.SetJunkStatus(context.Background(), srcRef, msgID, domainmail.JunkStatusJunk, destID); err != nil || junkID != msgID {
		t.Fatalf("SetJunkStatus = (%v, %v)", junkID, err)
	}
	report, err := p.MarkFolderRead(context.Background(), srcRef)
	if err != nil || report.Kind() != appmail.MarkFolderReadItems || report.Counts().Breakdown().Confirmed != 1 {
		t.Fatalf("MarkFolderRead = (%+v, %v)", report, err)
	}

	recip, _ := domainmail.ParseRecipient("to@example.test")
	subj, _ := domainmail.ParseSubject("Test Subject")
	draft := domainmail.NewDraft(recip, subj, "Hello body")
	if err := p.SendMail(context.Background(), accountID, draft); err != nil {
		t.Fatalf("SendMail: %v", err)
	}
	replySrc := domainmail.NewReplySource(srcRef, msgID)
	replyDraft := domainmail.NewReplyDraft(replySrc, "Thanks")
	if err := p.ReplyToMessage(context.Background(), accountID, replyDraft); err != nil {
		t.Fatalf("ReplyToMessage: %v", err)
	}
	replyAllDraft := domainmail.NewReplyAllDraft(replySrc, mustReplyAllRecipients(t, "bob@example.test"), domainmail.NewPlainTextBody("Thanks all"))
	draftRAID, err := p.CreateReplyAllDraft(context.Background(), accountID, replyAllDraft)
	if err != nil || draftRAID.Value() != "draft-ra" {
		t.Fatalf("CreateReplyAllDraft = (%v, %v)", draftRAID, err)
	}
	if err := p.SendDraft(context.Background(), accountID, draftRAID); err != nil {
		t.Fatalf("SendDraft: %v", err)
	}

	recips, _ := domainmail.NewRecipients([]domainmail.Recipient{recip})
	fwdDraft := domainmail.NewForwardDraft(replySrc, recips, domainmail.NewPlainTextBody("FYI"))
	fwdSrcText := domainmail.NewForwardSourceText(domainmail.ForwardHeaders{}, domainmail.NewPlainTextBody("src"))
	fwdID, err := p.CreateForwardDraft(context.Background(), accountID, fwdDraft.Compose(fwdSrcText))
	if err != nil || fwdID.Value() != "draft-fwd" {
		t.Fatalf("CreateForwardDraft = (%v, %v)", fwdID, err)
	}

	// Zero-retry verification on 429 for writes.
	forceRateLimit.Store(true)
	writeOps := []struct {
		name string
		fn   func() error
	}{
		{"SendMail", func() error { return p.SendMail(context.Background(), accountID, draft) }},
		{"ReplyToMessage", func() error { return p.ReplyToMessage(context.Background(), accountID, replyDraft) }},
		{"CreateReplyAllDraft", func() error { _, e := p.CreateReplyAllDraft(context.Background(), accountID, replyAllDraft); return e }},
		{"SendDraft", func() error { return p.SendDraft(context.Background(), accountID, draftRAID) }},
		{"MoveMessage", func() error { _, e := p.MoveMessage(context.Background(), srcRef, msgID, destRef); return e }},
		{"CopyMessage", func() error { _, e := p.CopyMessage(context.Background(), srcRef, msgID, destRef); return e }},
		{"SetMessageReadState", func() error {
			_, e := p.SetMessageReadState(context.Background(), srcRef, msgID, domainmail.ReadStateRead)
			return e
		}},
		{"CreateFolder", func() error {
			_, e := p.CreateFolder(context.Background(), accountID, appmail.FolderCreateRequest{DisplayName: folderName})
			return e
		}},
		{"MarkFolderRead", func() error { _, e := p.MarkFolderRead(context.Background(), srcRef); return e }},
	}
	for _, op := range writeOps {
		before := writeHits.Load()
		_ = op.fn()
		if after := writeHits.Load(); after-before != 1 {
			t.Fatalf("%s made %d write requests on 429, want strictly 1", op.name, after-before)
		}
	}
}

func TestProvider_401InvalidatesAndRefreshesWhile403PreservesToken(t *testing.T) {
	t.Parallel()

	var tokenCalls atomic.Int32
	var listStatus atomic.Int32
	listStatus.Store(http.StatusForbidden)
	var createFolderStatus atomic.Int32
	createFolderStatus.Store(http.StatusForbidden)

	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := tokenCalls.Add(1)
			tok := "access-v" + string(rune('0'+n))
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"` + tok + `","refresh_token":"refresh-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"account-auth","displayName":"Auth User"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders":
			st := int(listStatus.Load())
			if st != http.StatusOK {
				w.WriteHeader(st)
				return
			}
			_, _ = w.Write([]byte(`{"value":[]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/mailFolders":
			w.WriteHeader(int(createFolderStatus.Load()))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/me/sendMail":
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-auth", nil)})

	acc := connectTestAccount(t, p)
	accountID := acc.Profile.ID()

	// 403 on read returns ErrAccessDenied and does NOT invalidate cached token.
	if _, err := p.ListFolders(context.Background(), accountID); !errors.Is(err, appshared.ErrAccessDenied) {
		t.Fatalf("403 ListFolders err = %v, want ErrAccessDenied", err)
	}
	// 403 on SendMail returns ErrSendPermissionRequired and does NOT invalidate cached token.
	recip, _ := domainmail.ParseRecipient("to@example.test")
	subj, _ := domainmail.ParseSubject("Subj")
	draft := domainmail.NewDraft(recip, subj, "Body")
	if err := p.SendMail(context.Background(), accountID, draft); !errors.Is(err, appmail.ErrSendPermissionRequired) {
		t.Fatalf("403 SendMail err = %v, want ErrSendPermissionRequired", err)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("403 triggered unexpected refresh; tokenCalls=%d", tokenCalls.Load())
	}

	// 401 on read returns ErrSignInRequired AND invalidates token so next call refreshes.
	listStatus.Store(http.StatusUnauthorized)
	if _, err := p.ListFolders(context.Background(), accountID); !errors.Is(err, appshared.ErrSignInRequired) {
		t.Fatalf("401 ListFolders err = %v, want ErrSignInRequired", err)
	}
	listStatus.Store(http.StatusOK)
	if _, err := p.ListFolders(context.Background(), accountID); err != nil {
		t.Fatalf("ListFolders after 401 refresh err = %v", err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected 1 refresh after 401, got tokenCalls=%d", tokenCalls.Load())
	}

	// CreateFolder 403 preserves ErrFolderWriteOutcomeUnknown AND invalidates token so next call refreshes.
	name, _ := domainmail.NewFolderDisplayName("Temp")
	if _, err := p.CreateFolder(context.Background(), accountID, appmail.FolderCreateRequest{DisplayName: name}); !errors.Is(err, appmail.ErrFolderWriteOutcomeUnknown) {
		t.Fatalf("403 CreateFolder err = %v, want ErrFolderWriteOutcomeUnknown", err)
	}
	if _, err := p.ListFolders(context.Background(), accountID); err != nil {
		t.Fatalf("ListFolders after CreateFolder 403 invalidation err = %v", err)
	}
	if tokenCalls.Load() != 3 {
		t.Fatalf("expected refresh after CreateFolder 403 invalidation, got tokenCalls=%d", tokenCalls.Load())
	}
}

func TestProvider_MarkFolderReadReceiptRiskAndBatchAuthInvalidation(t *testing.T) {
	t.Parallel()

	var batchHits atomic.Int32
	var tokenCalls atomic.Int32
	var receiptFlag atomic.Bool
	receiptFlag.Store(true)

	_, p := newTestProvider(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/organizations/oauth2/v2.0/token":
			n := tokenCalls.Add(1)
			_, _ = w.Write([]byte(`{"token_type":"Bearer","expires_in":3600,"access_token":"tok-` + string(rune('0'+n)) + `","refresh_token":"rt-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me":
			_, _ = w.Write([]byte(`{"id":"account-mfr","displayName":"MFR User"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders/f1/messages":
			if receiptFlag.Load() {
				_, _ = w.Write([]byte(`{"value":[{"id":"u1","isReadReceiptRequested":true}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"value":[{"id":"u1","isReadReceiptRequested":false}]}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1.0/$batch":
			batchHits.Add(1)
			w.WriteHeader(http.StatusUnauthorized)
		case r.Method == http.MethodGet && r.URL.Path == "/v1.0/me/mailFolders":
			_, _ = w.Write([]byte(`{"value":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}), testProviderOpts{browser: completeCallbackBrowser("code-mfr", nil)})

	acc := connectTestAccount(t, p)
	accountID := acc.Profile.ID()
	fID, _ := shared.NewFolderID("f1")
	folder := domainmail.NewFolderReference(accountID, fID)

	if _, err := p.MarkFolderRead(context.Background(), folder); !errors.Is(err, appmail.ErrReadReceiptRisk) {
		t.Fatalf("MarkFolderRead(receipt risk) err = %v, want ErrReadReceiptRisk", err)
	}
	if batchHits.Load() != 0 {
		t.Fatalf("read receipt risk sent %d batch requests, want 0", batchHits.Load())
	}

	// 401 on $batch reports uncertain counts AND invalidates cached token.
	receiptFlag.Store(false)
	report, err := p.MarkFolderRead(context.Background(), folder)
	if err != nil {
		t.Fatalf("MarkFolderRead(401 batch) err = %v, want uncertain report", err)
	}
	if report.Kind() != appmail.MarkFolderReadItems || report.Counts().Breakdown().Uncertain != 1 {
		t.Fatalf("unexpected MarkFolderRead report on 401 batch: %+v", report)
	}
	if _, err := p.ListFolders(context.Background(), accountID); err != nil {
		t.Fatalf("ListFolders after batch 401 invalidation err = %v", err)
	}
	if tokenCalls.Load() != 2 {
		t.Fatalf("expected refresh after batch 401 invalidation, got tokenCalls=%d", tokenCalls.Load())
	}
}

func mustReplyAllRecipients(t *testing.T, address string) domainmail.ReplyAllRecipients {
	t.Helper()
	recipient, err := domainmail.ParseRecipient(address)
	if err != nil {
		t.Fatal(err)
	}
	recipients, err := domainmail.NewReplyAllRecipients([]domainmail.Recipient{recipient}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return recipients
}
