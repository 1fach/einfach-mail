package mail_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func draftContent(t *testing.T, to []string, subject, body string) mail.DraftContent {
	t.Helper()
	list := make([]mail.Recipient, 0, len(to))
	for _, address := range to {
		list = append(list, recipient(t, address))
	}
	content, err := mail.NewDraftContent(list, nil, nil, subject, mail.NewPlainOutgoingBody(body), shared.None[mail.Recipient]())
	if err != nil {
		t.Fatalf("synthetic draft content: %v", err)
	}
	return content
}

func draftVersion(t *testing.T, value string) mail.DraftVersion {
	t.Helper()
	version, err := mail.NewDraftVersion(value)
	if err != nil {
		t.Fatalf("synthetic draft version %q: %v", value, err)
	}
	return version
}

func TestNewDraftVersionValidates(t *testing.T) {
	t.Parallel()
	version, err := mail.NewDraftVersion("  CK-1  ")
	if err != nil || version.Value() != "CK-1" {
		t.Fatalf("NewDraftVersion trimmed = (%q, %v), want CK-1", version.Value(), err)
	}
	if _, err := mail.NewDraftVersion(strings.Repeat("k", mail.MaxDraftVersionBytes)); err != nil {
		t.Errorf("a version of exactly %d bytes was refused: %v", mail.MaxDraftVersionBytes, err)
	}
	for name, value := range map[string]string{
		"empty":      "",
		"blank":      " \t ",
		"too long":   strings.Repeat("k", mail.MaxDraftVersionBytes+1),
		"line break": "a\nb",
		"carriage":   "a\rb",
		"control":    "a\x00b",
		"bad utf8":   "a\xffb",
	} {
		if _, err := mail.NewDraftVersion(value); !errors.Is(err, mail.ErrInvalidDraftVersion) {
			t.Errorf("%s: err = %v, want ErrInvalidDraftVersion", name, err)
		}
	}
}

func TestDraftVersionEqual(t *testing.T) {
	t.Parallel()
	if !draftVersion(t, "a").Equal(draftVersion(t, "a")) || draftVersion(t, "a").Equal(draftVersion(t, "b")) {
		t.Error("Equal does not compare the change key")
	}
}

func TestNewDraftContentRules(t *testing.T) {
	t.Parallel()
	content, err := mail.NewDraftContent(
		[]mail.Recipient{recipient(t, "a@example.test"), recipient(t, "A@Example.test"), recipient(t, "b@example.test")},
		[]mail.Recipient{recipient(t, "a@example.test")},
		nil,
		"  Subject  ",
		mail.NewPlainOutgoingBody("body"),
		shared.None[mail.Recipient](),
	)
	if err != nil {
		t.Fatalf("NewDraftContent: %v", err)
	}
	if got := content.To(); len(got) != 2 || got[0].Value() != "a@example.test" || got[1].Value() != "b@example.test" {
		t.Errorf("To = %v, want first occurrences only", got)
	}
	if len(content.Cc()) != 1 || len(content.Bcc()) != 0 {
		t.Errorf("Cc/Bcc = %d/%d, want 1/0: each list de-duplicates on its own", len(content.Cc()), len(content.Bcc()))
	}
	if content.Subject() != "Subject" {
		t.Errorf("Subject = %q, want it trimmed", content.Subject())
	}
	if got := len(content.AllRecipients()); got != 3 {
		t.Errorf("AllRecipients = %d, want 3", got)
	}
	if !content.HasRecipients() {
		t.Error("HasRecipients = false with recipients")
	}
	empty := draftContent(t, nil, "", "")
	if empty.HasRecipients() || empty.Subject() != "" {
		t.Error("an empty draft must be representable: no recipients and an empty subject")
	}
	copyOfTo := content.To()
	copyOfTo[0] = recipient(t, "z@example.test")
	if content.To()[0].Value() != "a@example.test" {
		t.Error("To returned internal storage")
	}
}

func TestNewDraftContentRejects(t *testing.T) {
	t.Parallel()
	for name, subject := range map[string]string{"line feed": "a\nb", "carriage return": "a\rb", "control": "a\x07b", "bad utf8": "a\xffb"} {
		_, err := mail.NewDraftContent(nil, nil, nil, subject, mail.NewPlainOutgoingBody(""), shared.None[mail.Recipient]())
		if !errors.Is(err, mail.ErrInvalidDraftSubject) {
			t.Errorf("%s: err = %v, want ErrInvalidDraftSubject", name, err)
		}
	}
	many := func(prefix string, count int) []mail.Recipient {
		list := make([]mail.Recipient, 0, count)
		for index := range count {
			list = append(list, recipient(t, fmt.Sprintf("%s%d@example.test", prefix, index)))
		}
		return list
	}
	if _, err := mail.NewDraftContent(many("t", 250), many("c", 150), many("b", 100), "", mail.NewPlainOutgoingBody(""), shared.None[mail.Recipient]()); err != nil {
		t.Errorf("exactly %d recipients were refused: %v", mail.MaxDraftRecipients, err)
	}
	if _, err := mail.NewDraftContent(many("t", 250), many("c", 150), many("b", 101), "", mail.NewPlainOutgoingBody(""), shared.None[mail.Recipient]()); !errors.Is(err, mail.ErrTooManyDraftRecipients) {
		t.Errorf("err = %v, want ErrTooManyDraftRecipients across To, Cc and Bcc together", err)
	}
}

func TestDraftContentEqualComparesEveryPart(t *testing.T) {
	t.Parallel()
	base := draftContent(t, []string{"a@example.test"}, "s", "b")
	if !base.Equal(draftContent(t, []string{"a@example.test"}, "s", "b")) {
		t.Fatal("identical content is not equal")
	}
	alias := recipient(t, "alias@example.test")
	build := func(to, cc, bcc []mail.Recipient, subject, body string, from shared.Option[mail.Recipient]) mail.DraftContent {
		content, err := mail.NewDraftContent(to, cc, bcc, subject, mail.NewPlainOutgoingBody(body), from)
		if err != nil {
			t.Fatal(err)
		}
		return content
	}
	a := recipient(t, "a@example.test")
	b := recipient(t, "b@example.test")
	none := shared.None[mail.Recipient]()
	for name, other := range map[string]mail.DraftContent{
		"to":      build([]mail.Recipient{b}, nil, nil, "s", "b", none),
		"cc":      build([]mail.Recipient{a}, []mail.Recipient{b}, nil, "s", "b", none),
		"bcc":     build([]mail.Recipient{a}, nil, []mail.Recipient{b}, "s", "b", none),
		"subject": build([]mail.Recipient{a}, nil, nil, "t", "b", none),
		"body":    build([]mail.Recipient{a}, nil, nil, "s", "c", none),
		"from":    build([]mail.Recipient{a}, nil, nil, "s", "b", shared.Some(alias)),
		"format":  base.WithBody(htmlBody(t, "b", "b")),
	} {
		if base.Equal(other) {
			t.Errorf("content differing in %s compares equal", name)
		}
	}
}

func htmlBody(t *testing.T, html, plain string) mail.OutgoingBody {
	t.Helper()
	body, err := mail.NewHTMLOutgoingBody(html, plain)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestDraftContentWithHTMLBodyKeepsTheRestAndComparesTheHTML(t *testing.T) {
	t.Parallel()
	base := draftContent(t, []string{"a@example.test"}, "s", "b")
	html := htmlBody(t, "<p>b</p>", "b")
	got := base.WithBody(html)
	if got.Body() != html || got.Subject() != "s" || len(got.To()) != 1 {
		t.Fatal("WithBody must replace the body and keep the rest")
	}
	if !got.Equal(base.WithBody(htmlBody(t, "<p>b</p>", "b"))) || got.Equal(base.WithBody(htmlBody(t, "<p><b>b</b></p>", "b"))) {
		t.Error("Equal must compare the HTML")
	}
}

func TestNewVersionedServerDraftRequiresIdentity(t *testing.T) {
	t.Parallel()
	content := draftContent(t, nil, "", "")
	draft, err := mail.NewVersionedServerDraft(accountID(t, "acct"), messageID(t, "m1"), draftVersion(t, "v1"), content)
	if err != nil {
		t.Fatalf("NewVersionedServerDraft: %v", err)
	}
	if draft.AccountID() != accountID(t, "acct") || draft.MessageID() != messageID(t, "m1") || !draft.Version().Equal(draftVersion(t, "v1")) || !draft.Content().Equal(content) {
		t.Error("getters do not return the constructor values")
	}
	if _, err := mail.NewVersionedServerDraft(shared.AccountID{}, messageID(t, "m1"), draftVersion(t, "v1"), content); !errors.Is(err, shared.ErrEmptyIdentifier) {
		t.Errorf("zero account: err = %v", err)
	}
	if _, err := mail.NewVersionedServerDraft(accountID(t, "acct"), shared.MessageID{}, draftVersion(t, "v1"), content); !errors.Is(err, shared.ErrEmptyIdentifier) {
		t.Errorf("zero message: err = %v", err)
	}
	if _, err := mail.NewVersionedServerDraft(accountID(t, "acct"), messageID(t, "m1"), mail.DraftVersion{}, content); !errors.Is(err, mail.ErrInvalidDraftVersion) {
		t.Errorf("zero version: err = %v", err)
	}
}

func TestNewDraftUpdateRejectsNoOp(t *testing.T) {
	t.Parallel()
	content := draftContent(t, []string{"a@example.test"}, "s", "b")
	source, err := mail.NewVersionedServerDraft(accountID(t, "acct"), messageID(t, "m1"), draftVersion(t, "v1"), content)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mail.NewDraftUpdate(source, content); !errors.Is(err, mail.ErrDraftUnchanged) {
		t.Errorf("no-op update: err = %v, want ErrDraftUnchanged", err)
	}
	changed := draftContent(t, []string{"a@example.test"}, "s2", "b")
	update, err := mail.NewDraftUpdate(source, changed)
	if err != nil {
		t.Fatalf("NewDraftUpdate: %v", err)
	}
	if !update.Updated().Equal(changed) || update.Source().MessageID() != messageID(t, "m1") {
		t.Error("getters do not return the constructor values")
	}
}

func TestPendingDraftCreationKeepsNoBody(t *testing.T) {
	t.Parallel()
	local := time.Date(2026, 5, 1, 12, 0, 0, 5, time.FixedZone("x", 3600))
	operation := mail.NewDraftOperationID()
	pending := mail.NewPendingDraftCreation(accountID(t, "acct"), operation, shared.Some("Synthetic subject"), local)
	if pending.CreatedAt().Location() != time.UTC || !pending.CreatedAt().Equal(local) {
		t.Errorf("CreatedAt = %v, want the same instant in UTC", pending.CreatedAt())
	}
	if pending.AccountID() != accountID(t, "acct") || pending.OperationID() != operation {
		t.Error("getters do not return the constructor values")
	}
	if subject, ok := pending.Subject().Get(); !ok || subject != "Synthetic subject" {
		t.Errorf("Subject = %v", pending.Subject())
	}
	restored := mail.DraftOperationIDFromUUID(operation.UUID())
	if restored != operation || !strings.Contains(restored.String(), operation.UUID().String()) {
		t.Error("DraftOperationIDFromUUID does not restore the identifier")
	}
	if mail.NewDraftOperationID() == mail.NewDraftOperationID() {
		t.Error("two new operation IDs are equal")
	}
}

func TestServerDraftValuesHidePrivateText(t *testing.T) {
	t.Parallel()
	content, err := mail.NewDraftContent(
		[]mail.Recipient{recipient(t, "private-to@example.test")}, nil, nil,
		"Private subject text", mail.NewPlainOutgoingBody("Private body text"),
		shared.Some(recipient(t, "private-alias@example.test")),
	)
	if err != nil {
		t.Fatal(err)
	}
	version := draftVersion(t, "private-change-key")
	draft, err := mail.NewVersionedServerDraft(accountID(t, "private-account"), messageID(t, "private-message"), version, content)
	if err != nil {
		t.Fatal(err)
	}
	update, err := mail.NewDraftUpdate(draft, draftContent(t, nil, "Another private subject", ""))
	if err != nil {
		t.Fatal(err)
	}
	pending := mail.NewPendingDraftCreation(accountID(t, "private-account"), mail.NewDraftOperationID(), shared.Some("Private subject text"), time.Now())
	markers := []string{"private-", "Private", "Another"}
	for name, value := range map[string]any{"version": version, "content": content, "draft": draft, "update": update, "pending": pending} {
		t.Run(name, func(t *testing.T) {
			redacttest.AssertHides(t, value, markers...)
			redacttest.AssertHides(t, &value, markers...)
		})
	}
}

func TestSavedDraftPendingSend(t *testing.T) {
	t.Parallel()
	attempt := mail.SendAttempt{OperationID: mail.NewSendOperationID(), CreatedAt: time.Now()}
	account := accountID(t, "acct")
	draftID := messageID(t, "draft-1")
	recipients := []mail.Recipient{recipient(t, "a@example.test"), recipient(t, "b@example.test")}

	pending, err := mail.NewPendingSavedDraft(account, draftID, attempt, recipients, shared.Some("s"))
	if err != nil {
		t.Fatalf("NewPendingSavedDraft: %v", err)
	}
	if pending.Target().Kind() != mail.SendTargetSavedDraft || pending.Target().Kind().String() != "SavedDraft" {
		t.Errorf("kind = %v", pending.Target().Kind())
	}
	if pending.Phase().Kind() != mail.PhaseSendMayHaveDispatched {
		t.Errorf("phase = %v, want SendMayHaveDispatched", pending.Phase().Kind())
	}
	if id, ok := pending.Phase().DraftID().Get(); !ok || id != draftID {
		t.Errorf("draft ID = %v", pending.Phase().DraftID())
	}
	if got := pending.Target().Recipients(); len(got) != 2 || got[1].Value() != "b@example.test" {
		t.Errorf("recipients = %v", got)
	}
	if pending.Target().Recipient().IsSome() {
		t.Error("a saved draft has no single new-message recipient")
	}
	if pending.Target().ReplySource().IsSome() {
		t.Error("a saved draft has no reply source")
	}
	recipients[0] = recipient(t, "z@example.test")
	if pending.Target().Recipients()[0].Value() != "a@example.test" {
		t.Error("the marker shares the caller's recipient slice")
	}

	if _, err := mail.NewPendingSavedDraft(account, draftID, attempt, nil, shared.None[string]()); !errors.Is(err, mail.ErrEmptyRecipients) {
		t.Errorf("no recipients: err = %v, want ErrEmptyRecipients", err)
	}
	if _, err := mail.NewPendingSavedDraft(account, shared.MessageID{}, attempt, recipients, shared.None[string]()); !errors.Is(err, shared.ErrEmptyIdentifier) {
		t.Errorf("no draft ID: err = %v, want ErrEmptyIdentifier", err)
	}
}

func TestSavedDraftAcceptsOnlyTheSendPhaseWithADraftID(t *testing.T) {
	t.Parallel()
	attempt := mail.SendAttempt{OperationID: mail.NewSendOperationID(), CreatedAt: time.Now()}
	pending, err := mail.NewPendingSavedDraft(accountID(t, "acct"), messageID(t, "d"), attempt, []mail.Recipient{recipient(t, "a@example.test")}, shared.None[string]())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pending.WithRecoveredPhase(mail.SendMayHaveDispatched(messageID(t, "d"))); err != nil {
		t.Errorf("send phase refused: %v", err)
	}
	for name, phase := range map[string]mail.SendPhase{
		"single request": mail.SingleRequestMayHaveDispatched(),
		"create":         mail.CreateMayHaveDispatched(),
		"draft ready":    mail.DraftReady(messageID(t, "d")),
		"no draft id":    mail.SendMayHaveDispatched(shared.MessageID{}),
	} {
		if _, err := pending.WithRecoveredPhase(phase); !errors.Is(err, mail.ErrSendPhaseTransition) {
			t.Errorf("%s: err = %v, want ErrSendPhaseTransition", name, err)
		}
	}
	if _, err := pending.WithCreatedDraft(messageID(t, "d")); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("WithCreatedDraft on a saved draft: err = %v", err)
	}
	if _, err := pending.BeforeDraftSend(); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("BeforeDraftSend on a saved draft: err = %v", err)
	}
	if _, err := pending.AfterRejectedDraftSend(); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("AfterRejectedDraftSend on a saved draft: err = %v: a rejected saved-draft send clears the marker, it never moves to draft-ready", err)
	}
	newMessage := mail.NewPendingNewMessage(accountID(t, "acct"), attempt, recipient(t, "a@example.test"), mustSubject(t, "s"))
	if _, err := newMessage.WithRecoveredPhase(mail.SendMayHaveDispatched(messageID(t, "d"))); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("a new message accepted the send phase: %v", err)
	}
}

func mustSubject(t *testing.T, value string) mail.Subject {
	t.Helper()
	subject, err := mail.ParseSubject(value)
	if err != nil {
		t.Fatal(err)
	}
	return subject
}
