package mail_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

const (
	focused = domainmail.InferenceClassificationFocused
	other   = domainmail.InferenceClassificationOther
)

// classified caches an Inbox message from from@example.test, with the sender
// mailbox sender@example.test, that the server classified as current.
func (f *mailFixture) classified(id string, current domainshared.Option[domainmail.InferenceClassification]) domainshared.MessageID {
	return f.classifiedFrom(f.inbox, id, current,
		domainshared.Some(mustMailbox("from@example.test", domainshared.Some("Synthetic Sender"))),
		domainshared.Some(mustMailbox("sender@example.test", domainshared.None[string]())),
	)
}

func (f *mailFixture) classifiedFrom(
	folder domainmail.FolderReference,
	id string,
	current domainshared.Option[domainmail.InferenceClassification],
	from, sender domainshared.Option[domainmail.Mailbox],
) domainshared.MessageID {
	messageID := applicationtest.MessageID(id)
	metadata := domainmail.NewMessageMetadata(
		domainmail.NewMessageOrigin(from, sender),
		time.Date(2030, 1, 7, 9, 0, 0, 0, time.UTC),
		domainmail.ReadStateUnread,
	).WithSubject(domainshared.Some("Synthetic subject")).WithInferenceClassification(current)
	f.cache.SeedMessage(domainmail.NewMessage(folder, messageID, metadata), domainshared.None[domainmail.MessageBody]())
	return messageID
}

func mustMailbox(address string, name domainshared.Option[string]) domainmail.Mailbox {
	return applicationtest.Must(domainmail.NewMailbox(address, name))
}

func (f *mailFixture) classificationOf(t *testing.T, folder domainmail.FolderReference, id domainshared.MessageID) domainshared.Option[domainmail.InferenceClassification] {
	t.Helper()
	return f.cached(t, folder, id).Metadata().InferenceClassification()
}

func (f *mailFixture) countCalls(name string) int {
	count := 0
	for _, call := range f.provider.Calls() {
		if call == name {
			count++
		}
	}
	return count
}

func TestSetMessageInferenceClassificationCommitsTheMarkerBeforeDispatchThenStoresTheConfirmedValue(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	var markerAtDispatch bool
	var classificationAtDispatch domainshared.Option[domainmail.InferenceClassification]
	f.provider.OnWrite = func(method string) {
		if method != "SetMessageInferenceClassification" {
			return
		}
		markerAtDispatch = f.cache.WriteMarker(f.inbox)
		classificationAtDispatch = f.classificationOf(t, f.inbox, id)
	}

	outcome, err := f.workflow.SetMessageInferenceClassification(context.Background(), f.inbox, id, other)
	if err != nil || outcome.CacheErr != nil || outcome.Classification != other {
		t.Fatalf("SetMessageInferenceClassification() = %+v, %v", outcome, err)
	}
	if !markerAtDispatch {
		t.Fatal("the recovery marker was not committed before the provider request")
	}
	if got, _ := classificationAtDispatch.Get(); got != focused {
		t.Fatalf("the cache changed to %v before the server confirmed", got)
	}
	if got, ok := f.classificationOf(t, f.inbox, id).Get(); !ok || got != other {
		t.Fatalf("cached classification = %v, %v; want Other", got, ok)
	}
	if f.cache.WriteMarker(f.inbox) {
		t.Fatal("a confirmed update left the folder marker behind")
	}
	if got := f.countCalls("SetMessageInferenceClassification"); got != 1 {
		t.Fatalf("provider requests = %d, want 1", got)
	}
	if got := f.countCalls("SetSenderInferenceClassificationOverride"); got != 0 {
		t.Fatalf("a single-message move changed a sender rule %d times", got)
	}
}

func TestSetMessageInferenceClassificationClassifiesAnUnclassifiedMessage(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.None[domainmail.InferenceClassification]())

	if _, err := f.workflow.SetMessageInferenceClassification(context.Background(), f.inbox, id, focused); err != nil {
		t.Fatal(err)
	}
	if got, ok := f.classificationOf(t, f.inbox, id).Get(); !ok || got != focused {
		t.Fatalf("cached classification = %v, %v; want Focused", got, ok)
	}
}

func TestSetMessageInferenceClassificationRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		want error
		do   func(f *mailFixture) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *mailFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState)
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.inbox, f.classified("c1", domainshared.Some(focused)), other)
			return err
		}},
		"zero classification": {domainmail.ErrInvalidInferenceClassification, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.inbox, f.classified("c1", domainshared.Some(focused)), 0)
			return err
		}},
		"unknown classification": {domainmail.ErrInvalidInferenceClassification, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.inbox, f.classified("c1", domainshared.Some(focused)), other+1)
			return err
		}},
		"archive folder": {appmail.ErrInferenceClassificationScope, func(f *mailFixture) error {
			id := f.classifiedFrom(f.archive, "c1", domainshared.Some(focused), domainshared.None[domainmail.Mailbox](), domainshared.None[domainmail.Mailbox]())
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.archive, id, other)
			return err
		}},
		"deleted items folder": {appmail.ErrInferenceClassificationScope, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.deleted, f.inDeletedItems(), other)
			return err
		}},
		"ordinary folder": {appmail.ErrInferenceClassificationScope, func(f *mailFixture) error {
			id := f.classifiedFrom(f.custom, "c1", domainshared.Some(focused), domainshared.None[domainmail.Mailbox](), domainshared.None[domainmail.Mailbox]())
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.custom, id, other)
			return err
		}},
		"folder missing from the cache": {appmail.ErrInferenceClassificationScope, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageInferenceClassification(ctx, applicationtest.FolderRef(f.account, "absent"), applicationtest.MessageID("x"), other)
			return err
		}},
		"message not cached (server search hit)": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.inbox, applicationtest.MessageID("search-hit"), other)
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *mailFixture) error {
			foreign := applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox")
			_, err := f.workflow.SetMessageInferenceClassification(ctx, foreign, applicationtest.MessageID("x"), other)
			return err
		}},
		"folder already blocked by a marker": {appmail.ErrFolderSyncRequired, func(f *mailFixture) error {
			id := f.classified("c1", domainshared.Some(focused))
			if err := f.cache.RequireFolderWriteSync(ctx, f.inbox); err != nil {
				t.Fatal(err)
			}
			_, err := f.workflow.SetMessageInferenceClassification(ctx, f.inbox, id, other)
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
			if got := f.writes(); got != 0 {
				t.Fatalf("a refused update reached the provider %d times", got)
			}
			if name != "folder already blocked by a marker" && f.cache.WriteMarker(f.inbox) {
				t.Fatal("a refused update committed a recovery marker")
			}
		})
	}
}

func TestSetMessageInferenceClassificationRefusesBeforeTheAccountHasSynced(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t)
	_, err := f.workflow.SetMessageInferenceClassification(context.Background(), f.inbox, f.message, other)
	if !errors.Is(err, appmail.ErrAccountSyncRequired) {
		t.Fatalf("error = %v, want ErrAccountSyncRequired", err)
	}
	if f.writes() != 0 {
		t.Fatal("an unsynced account reached the provider")
	}
}

func TestSetMessageInferenceClassificationDefiniteFailureClearsTheMarkerAndKeepsTheValue(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	f.provider.SetClassificationFn = func(domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
		return 0, appshared.ErrAccessDenied
	}

	_, err := f.workflow.SetMessageInferenceClassification(context.Background(), f.inbox, id, other)
	if !errors.Is(err, appshared.ErrAccessDenied) {
		t.Fatalf("error = %v, want access denied", err)
	}
	if f.cache.WriteMarker(f.inbox) {
		t.Fatal("a definite failure left the folder blocked")
	}
	if got, _ := f.classificationOf(t, f.inbox, id).Get(); got != focused {
		t.Fatalf("a failed update changed the cache to %v", got)
	}
}

func TestSetMessageInferenceClassificationUncertainOutcomesKeepTheMarkerAndSendOnce(t *testing.T) {
	t.Parallel()
	for name, providerErr := range map[string]error{
		"unknown":  appmail.ErrMessageUpdateOutcomeUnknown,
		"canceled": context.Canceled,
		"deadline": context.DeadlineExceeded,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			id := f.classified("c1", domainshared.Some(focused))
			f.provider.SetClassificationFn = func(domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
				return 0, providerErr
			}

			_, err := f.workflow.SetMessageInferenceClassification(context.Background(), f.inbox, id, other)
			if !errors.Is(err, providerErr) {
				t.Fatalf("error = %v, want %v", err, providerErr)
			}
			if !f.cache.WriteMarker(f.inbox) {
				t.Fatal("an uncertain outcome cleared the recovery marker")
			}
			if got := f.countCalls("SetMessageInferenceClassification"); got != 1 {
				t.Fatalf("provider requests = %d, want exactly 1 (no automatic retry)", got)
			}
			if got, _ := f.classificationOf(t, f.inbox, id).Get(); got != focused {
				t.Fatalf("an uncertain update changed the cache to %v", got)
			}
		})
	}
}

func TestSetMessageInferenceClassificationRejectsAConfirmationOfAnotherValue(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	f.provider.SetClassificationFn = func(domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
		return focused, nil
	}

	_, err := f.workflow.SetMessageInferenceClassification(context.Background(), f.inbox, id, other)
	if !errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown) {
		t.Fatalf("error = %v, want outcome unknown", err)
	}
	if !f.cache.WriteMarker(f.inbox) {
		t.Fatal("a mismatched confirmation cleared the recovery marker")
	}
	if got, _ := f.classificationOf(t, f.inbox, id).Get(); got != focused {
		t.Fatalf("a mismatched confirmation changed the cache to %v", got)
	}
}

func TestSetMessageInferenceClassificationCacheFailureAfterConfirmationKeepsTheFolderBlocked(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	cacheErr := errors.New("synthetic cache failure")
	f.cache.Fail("SetMessageInferenceClassification", cacheErr)

	outcome, err := f.workflow.SetMessageInferenceClassification(context.Background(), f.inbox, id, other)
	if err != nil {
		t.Fatalf("a confirmed write must not fail: %v", err)
	}
	if !errors.Is(outcome.CacheErr, cacheErr) || outcome.Classification != other {
		t.Fatalf("outcome = %+v, want the confirmed value with the cache error", outcome)
	}
	if !f.cache.WriteMarker(f.inbox) {
		t.Fatal("the marker was cleared although the cache never stored the value")
	}
}

func TestReclassifySenderMovesTheMessageThenSavesTheRule(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	var order []string
	var markerAtMessageWrite, markerAtOverride bool
	f.provider.OnWrite = func(method string) {
		order = append(order, method)
		switch method {
		case "SetMessageInferenceClassification":
			markerAtMessageWrite = f.cache.WriteMarker(f.inbox)
		case "SetSenderInferenceClassificationOverride":
			markerAtOverride = f.cache.WriteMarker(f.inbox)
		}
	}

	outcome, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other)
	if err != nil {
		t.Fatalf("ReclassifySender() error = %v", err)
	}
	if outcome != (appmail.ReclassifySenderOutcome{Classification: other, MessageUpdated: true, OverrideSaved: true}) {
		t.Fatalf("outcome = %+v", outcome)
	}
	if strings.Join(order, ",") != "SetMessageInferenceClassification,SetSenderInferenceClassificationOverride" {
		t.Fatalf("write order = %v", order)
	}
	if !markerAtMessageWrite {
		t.Fatal("the message write was dispatched without a recovery marker")
	}
	if markerAtOverride {
		t.Fatal("the sender rule held the folder marker; it changes no cached folder item")
	}
	if got, _ := f.classificationOf(t, f.inbox, id).Get(); got != other {
		t.Fatalf("cached classification = %v, want Other", got)
	}
	rules := f.provider.SenderOverrides()
	if len(rules) != 1 {
		t.Fatalf("sender rules sent = %d, want 1", len(rules))
	}
	if rules[0].Sender().Value() != "from@example.test" || rules[0].ClassifyAs() != other {
		t.Fatalf("rule = %v / %v; the from mailbox must win over sender", rules[0].Sender().Value(), rules[0].ClassifyAs())
	}
	if name, ok := rules[0].DisplayName().Get(); !ok || name != "Synthetic Sender" {
		t.Fatalf("rule display name = %q, %v", name, ok)
	}
	if f.cache.WriteMarker(f.inbox) {
		t.Fatal("a fully confirmed reclassification left the folder marker behind")
	}
}

func TestReclassifySenderUsesTheSenderMailboxWhenThereIsNoFrom(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classifiedFrom(f.inbox, "c1", domainshared.Some(focused),
		domainshared.None[domainmail.Mailbox](),
		domainshared.Some(mustMailbox("sender@example.test", domainshared.None[string]())),
	)

	if _, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other); err != nil {
		t.Fatal(err)
	}
	rules := f.provider.SenderOverrides()
	if len(rules) != 1 || rules[0].Sender().Value() != "sender@example.test" || rules[0].DisplayName().IsSome() {
		t.Fatalf("rules = %v", rules)
	}
}

func TestReclassifySenderSkipsTheMessageWriteWhenItAlreadyMatches(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(other))

	outcome, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != (appmail.ReclassifySenderOutcome{Classification: other, OverrideSaved: true}) {
		t.Fatalf("outcome = %+v", outcome)
	}
	if got := f.countCalls("SetMessageInferenceClassification"); got != 0 {
		t.Fatalf("an already matching message was written %d times", got)
	}
	if f.cache.Count("RequireFolderWriteSync") != 0 {
		t.Fatal("a rule-only write staged a folder marker")
	}
	if f.countCalls("SetSenderInferenceClassificationOverride") != 1 {
		t.Fatal("the sender rule was not sent exactly once")
	}
}

func TestReclassifySenderRefusesBeforeAnyMarkerOrRequest(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		want error
		do   func(f *mailFixture) error
	}{
		"capability missing": {appshared.ErrUnsupportedOperation, func(f *mailFixture) error {
			f.provider.Capabilities = domainaccount.NewMailCapabilities(domainaccount.MailActionSetReadState)
			_, err := f.workflow.ReclassifySender(ctx, f.inbox, f.classified("c1", domainshared.Some(focused)), other)
			return err
		}},
		"zero classification": {domainmail.ErrInvalidInferenceClassification, func(f *mailFixture) error {
			_, err := f.workflow.ReclassifySender(ctx, f.inbox, f.classified("c1", domainshared.Some(focused)), 0)
			return err
		}},
		"archive folder": {appmail.ErrInferenceClassificationScope, func(f *mailFixture) error {
			id := f.classifiedFrom(f.archive, "c1", domainshared.Some(focused),
				domainshared.Some(mustMailbox("from@example.test", domainshared.None[string]())), domainshared.None[domainmail.Mailbox]())
			_, err := f.workflow.ReclassifySender(ctx, f.archive, id, other)
			return err
		}},
		"message not cached (server search hit)": {appmail.ErrMessageNotCached, func(f *mailFixture) error {
			_, err := f.workflow.ReclassifySender(ctx, f.inbox, applicationtest.MessageID("search-hit"), other)
			return err
		}},
		"no from and no sender": {appmail.ErrSenderNotReclassifiable, func(f *mailFixture) error {
			id := f.classifiedFrom(f.inbox, "c1", domainshared.Some(focused), domainshared.None[domainmail.Mailbox](), domainshared.None[domainmail.Mailbox]())
			_, err := f.workflow.ReclassifySender(ctx, f.inbox, id, other)
			return err
		}},
		"from is not an SMTP address": {appmail.ErrSenderNotReclassifiable, func(f *mailFixture) error {
			id := f.classifiedFrom(f.inbox, "c1", domainshared.Some(focused),
				domainshared.Some(mustMailbox("/O=SYNTHETIC/CN=RECIPIENTS/CN=PRIVATEUSER", domainshared.None[string]())), domainshared.None[domainmail.Mailbox]())
			_, err := f.workflow.ReclassifySender(ctx, f.inbox, id, other)
			return err
		}},
		"another account": {appshared.ErrAccountMismatch, func(f *mailFixture) error {
			foreign := applicationtest.FolderRef(applicationtest.AccountID("other"), "inbox")
			_, err := f.workflow.ReclassifySender(ctx, foreign, applicationtest.MessageID("x"), other)
			return err
		}},
		"folder already blocked by a marker": {appmail.ErrFolderSyncRequired, func(f *mailFixture) error {
			id := f.classified("c1", domainshared.Some(focused))
			if err := f.cache.RequireFolderWriteSync(ctx, f.inbox); err != nil {
				t.Fatal(err)
			}
			_, err := f.workflow.ReclassifySender(ctx, f.inbox, id, other)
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
			if got := f.writes(); got != 0 {
				t.Fatalf("a refused reclassification reached the provider %d times", got)
			}
			if name != "folder already blocked by a marker" && f.cache.WriteMarker(f.inbox) {
				t.Fatal("a refused reclassification committed a recovery marker")
			}
			for _, private := range []string{"PRIVATEUSER", "example.test"} {
				if strings.Contains(err.Error(), private) {
					t.Fatalf("error %q leaks the sender address", err)
				}
			}
		})
	}
}

func TestReclassifySenderStopsBeforeTheRuleWhenTheMessageWriteFails(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		err        error
		wantMarker bool
	}{
		"definite failure":  {appshared.ErrAccessDenied, false},
		"uncertain outcome": {appmail.ErrMessageUpdateOutcomeUnknown, true},
		"canceled":          {context.Canceled, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			id := f.classified("c1", domainshared.Some(focused))
			f.provider.SetClassificationFn = func(domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
				return 0, tc.err
			}

			outcome, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other)
			if !errors.Is(err, tc.err) {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
			if outcome != (appmail.ReclassifySenderOutcome{}) {
				t.Fatalf("outcome = %+v, want zero", outcome)
			}
			if got := f.countCalls("SetSenderInferenceClassificationOverride"); got != 0 {
				t.Fatalf("a rule was sent although the message write failed: %d", got)
			}
			if got := f.countCalls("SetMessageInferenceClassification"); got != 1 {
				t.Fatalf("message requests = %d, want 1", got)
			}
			if f.cache.WriteMarker(f.inbox) != tc.wantMarker {
				t.Fatalf("marker = %v, want %v", f.cache.WriteMarker(f.inbox), tc.wantMarker)
			}
		})
	}
}

func TestReclassifySenderRejectsAMessageConfirmationOfAnotherValue(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	f.provider.SetClassificationFn = func(domainmail.InferenceClassification) (domainmail.InferenceClassification, error) {
		return focused, nil
	}

	_, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other)
	if !errors.Is(err, appmail.ErrMessageUpdateOutcomeUnknown) {
		t.Fatalf("error = %v", err)
	}
	if f.countCalls("SetSenderInferenceClassificationOverride") != 0 || !f.cache.WriteMarker(f.inbox) {
		t.Fatal("an unconfirmed message write must stop the flow and keep the marker")
	}
}

func TestReclassifySenderReportsTheMovedMessageWhenTheRuleFails(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		providerErr error
		want        error
	}{
		"access denied":   {appshared.ErrAccessDenied, appshared.ErrAccessDenied},
		"rate limited":    {appshared.ErrRateLimited, appshared.ErrRateLimited},
		"service":         {appshared.ErrServiceUnavailable, appshared.ErrServiceUnavailable},
		"outcome":         {appmail.ErrSenderClassificationOutcomeUnknown, appmail.ErrSenderClassificationOutcomeUnknown},
		"canceled":        {context.Canceled, appmail.ErrSenderClassificationOutcomeUnknown},
		"deadline":        {context.DeadlineExceeded, appmail.ErrSenderClassificationOutcomeUnknown},
		"wrapped unknown": {errors.Join(errors.New("synthetic"), appmail.ErrSenderClassificationOutcomeUnknown), appmail.ErrSenderClassificationOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			id := f.classified("c1", domainshared.Some(focused))
			f.provider.SetSenderOverrideFn = func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
				return 0, tc.providerErr
			}

			outcome, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other)
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if !outcome.MessageUpdated || outcome.OverrideSaved || outcome.Classification != other || outcome.MessageCacheErr != nil {
				t.Fatalf("outcome = %+v, want a moved message and no saved rule", outcome)
			}
			if got, _ := f.classificationOf(t, f.inbox, id).Get(); got != other {
				t.Fatalf("cached classification = %v, want Other", got)
			}
			if got := f.countCalls("SetSenderInferenceClassificationOverride"); got != 1 {
				t.Fatalf("rule requests = %d, want exactly 1 (no automatic retry)", got)
			}
			if f.cache.WriteMarker(f.inbox) {
				t.Fatal("a failed sender rule left the folder blocked")
			}
		})
	}
}

func TestReclassifySenderRejectsARuleConfirmationOfAnotherValue(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	f.provider.SetSenderOverrideFn = func(domainmail.SenderClassificationOverride) (domainmail.InferenceClassification, error) {
		return focused, nil
	}

	outcome, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other)
	if !errors.Is(err, appmail.ErrSenderClassificationOutcomeUnknown) {
		t.Fatalf("error = %v", err)
	}
	if !outcome.MessageUpdated || outcome.OverrideSaved {
		t.Fatalf("outcome = %+v", outcome)
	}
}

func TestReclassifySenderKeepsTheMessageCacheErrorAlongsideTheRuleResult(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	id := f.classified("c1", domainshared.Some(focused))
	cacheErr := errors.New("synthetic cache failure")
	f.cache.Fail("SetMessageInferenceClassification", cacheErr)

	outcome, err := f.workflow.ReclassifySender(context.Background(), f.inbox, id, other)
	if err != nil {
		t.Fatalf("error = %v", err)
	}
	if !errors.Is(outcome.MessageCacheErr, cacheErr) || !outcome.MessageUpdated || !outcome.OverrideSaved {
		t.Fatalf("outcome = %+v", outcome)
	}
	if !f.cache.WriteMarker(f.inbox) {
		t.Fatal("the marker was cleared although the cache never stored the value")
	}
}

func TestInferenceClassificationErrorsAreDistinctAndUserSafe(t *testing.T) {
	t.Parallel()
	all := []error{
		appmail.ErrSenderClassificationOutcomeUnknown,
		appmail.ErrInferenceClassificationScope,
		appmail.ErrSenderNotReclassifiable,
	}
	for i, a := range all {
		for j, b := range all {
			if i != j && errors.Is(a, b) {
				t.Fatalf("%v matches %v", a, b)
			}
		}
		if strings.Contains(a.Error(), "@") {
			t.Fatalf("%q contains an address", a)
		}
	}
}
