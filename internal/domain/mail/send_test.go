package mail_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/domain/shared/redacttest"
)

func epochAttempt() mail.SendAttempt {
	return mail.SendAttempt{OperationID: mail.NewSendOperationID(), CreatedAt: time.Unix(0, 0)}
}

func TestParseRecipientAcceptsOneBareAddressAndTrimsOuterWhitespace(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"  ada+project@example.test  ": "ada+project@example.test",
		"\u00A0ada@example.test\u3000": "ada@example.test",
		"a.b.c@sub.example.test":       "a.b.c@sub.example.test",
		"!#$%&'*+-/=?^_`{|}~@x":        "!#$%&'*+-/=?^_`{|}~@x",
		"déjà@exañple.test":            "déjà@exañple.test",
		`"ada"@example.test`:           "ada@example.test",
		`"a.b"@example.test`:           "a.b@example.test",
		`"a\ b"@example.test`:          `"a\ b"@example.test`,
		`"a\"b"@example.test`:          `"a\"b"@example.test`,
		`"a\\b"@example.test`:          `"a\\b"@example.test`,
		`"a..b"@example.test`:          `"a..b"@example.test`,
		`"a@b"@example.test`:           `"a@b"@example.test`,
		`"a\	b"@example.test`:          `"a\	b"@example.test`,
		`""@example.test`:              `""@example.test`,
		"label@123":                    "label@123",
		"x@localhost":                  "x@localhost",
	}
	for input, want := range cases {
		got, err := mail.ParseRecipient(input)
		if err != nil {
			t.Errorf("ParseRecipient(%q): %v", input, err)
			continue
		}
		if got.Value() != want {
			t.Errorf("ParseRecipient(%q) = %q, want %q", input, got.Value(), want)
		}
	}
}

func TestParseRecipientRejectsDisplayNamesListsAndMalformedAddresses(t *testing.T) {
	t.Parallel()
	inputs := []string{
		"",
		"   ",
		"Ada Example <ada@example.test>",
		"<ada@example.test>",
		"ada@example.test, grace@example.test",
		"not an address",
		"ada",
		"@example.test",
		"ada@",
		".ada@example.test",
		"ada.@example.test",
		"a..da@example.test",
		"ada@.example.test",
		"ada@example..test",
		"ada@example.test.",
		"ada@@example.test",
		"ada@exa mple.test",
		"ada@[192.0.2.1]",
		"ada (comment)@example.test",
		"ada@example.test (comment)",
		"a\tda@example.test",
		"ada\r\n@example.test",
		`"unterminated@example.test`,
		`"a"b@example.test`,
		`"a b@example.test`,
		`"a b"@example.test`,
		"\"a\x01b\"@example.test",
		"\"a\\\x01b\"@example.test",
		`"a\`,
		"\"a\tb\"@example.test",
		"ada@example.test\x7f",
		"ada@exa\xffmple.test",
	}
	for _, input := range inputs {
		if got, err := mail.ParseRecipient(input); !errors.Is(err, mail.ErrInvalidRecipient) {
			t.Errorf("ParseRecipient(%q) = %q, %v; want ErrInvalidRecipient", input, got.Value(), err)
		}
	}
}

func TestParseSubjectRejectsEmptyAndMultilineSubjects(t *testing.T) {
	t.Parallel()
	for _, input := range []string{"", " \t ", "\u00A0"} {
		if _, err := mail.ParseSubject(input); !errors.Is(err, mail.ErrEmptySubject) {
			t.Errorf("ParseSubject(%q) error = %v, want ErrEmptySubject", input, err)
		}
	}
	for _, input := range []string{"Synthetic\nsubject", "Synthetic\rsubject"} {
		if _, err := mail.ParseSubject(input); !errors.Is(err, mail.ErrMultilineSubject) {
			t.Errorf("ParseSubject(%q) error = %v, want ErrMultilineSubject", input, err)
		}
	}
	subject, err := mail.ParseSubject("  Synthetic\tsubject \n")
	if err != nil || subject.Value() != "Synthetic\tsubject" {
		t.Errorf("ParseSubject trimmed to %q, %v", subject.Value(), err)
	}
}

func TestRecipientsMustBeNonEmptyAndKeepTheirOrder(t *testing.T) {
	t.Parallel()
	if _, err := mail.NewRecipients(nil); !errors.Is(err, mail.ErrEmptyRecipients) {
		t.Errorf("empty list error = %v", err)
	}
	input := []mail.Recipient{recipient(t, "a@example.test"), recipient(t, "b@example.test")}
	list, err := mail.NewRecipients(input)
	if err != nil {
		t.Fatal(err)
	}
	input[0] = recipient(t, "changed@example.test")
	got := list.List()
	got[1] = recipient(t, "changed@example.test")
	again := list.List()
	if again[0].Value() != "a@example.test" || again[1].Value() != "b@example.test" {
		t.Errorf("recipient list shares storage with callers: %q, %q", again[0].Value(), again[1].Value())
	}
}

func TestRecipientsDropCaseInsensitiveDuplicatesKeepingTheFirst(t *testing.T) {
	t.Parallel()
	list, err := mail.NewRecipients([]mail.Recipient{
		recipient(t, "a@example.test"),
		recipient(t, "B@Example.Test"),
		recipient(t, "A@EXAMPLE.test"),
		recipient(t, "b@example.test"),
		recipient(t, "c@example.test"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range list.List() {
		got = append(got, r.Value())
	}
	want := []string{"a@example.test", "B@Example.Test", "c@example.test"}
	if !slices.Equal(got, want) {
		t.Errorf("recipients = %q, want %q", got, want)
	}
}

func TestMessageFormattingRedactsRecipientSubjectAndBody(t *testing.T) {
	t.Parallel()
	subject, err := mail.ParseSubject("Synthetic subject")
	if err != nil {
		t.Fatal(err)
	}
	draft := mail.NewDraft(recipient(t, "ada@example.test"), subject, "Synthetic body")
	pending := draft.PendingSend(accountID(t, "pending-account-id-marker"), epochAttempt())
	markers := []string{"ada@example.test", "Synthetic subject", "Synthetic body", "pending-account-id-marker"}
	for _, value := range []any{draft, pending, pending.Target(), subject} {
		redacttest.AssertHides(t, value, markers...)
	}
	if draft.Body() != "Synthetic body" || draft.Subject().Value() != "Synthetic subject" {
		t.Error("draft lost its body or subject")
	}
}

func TestNewMessageMarkerKeepsBodyFreeTargetDetails(t *testing.T) {
	t.Parallel()
	subject, err := mail.ParseSubject("Synthetic subject")
	if err != nil {
		t.Fatal(err)
	}
	operation := mail.NewSendOperationID()
	created := time.Date(2030, time.January, 7, 10, 0, 0, 0, time.FixedZone("synthetic", 3600))
	pending := mail.NewDraft(recipient(t, "ada@example.test"), subject, "body").
		PendingSend(accountID(t, "account-1"), mail.SendAttempt{OperationID: operation, CreatedAt: created})

	target := pending.Target()
	if target.Kind() != mail.SendTargetNewMessage {
		t.Errorf("Kind() = %v", target.Kind())
	}
	if got, _ := target.Recipient().Get(); got.Value() != "ada@example.test" {
		t.Errorf("Recipient() = %q", got.Value())
	}
	if got := target.Recipients(); len(got) != 1 || got[0].Value() != "ada@example.test" {
		t.Errorf("Recipients() = %v", got)
	}
	if got, _ := target.Subject().Get(); got != "Synthetic subject" {
		t.Errorf("Subject() = %q", got)
	}
	if target.ReplySource().IsSome() {
		t.Error("a new message has a reply source")
	}
	if pending.Phase() != mail.SingleRequestMayHaveDispatched() {
		t.Errorf("Phase() = %v", pending.Phase())
	}
	if pending.OperationID() != operation || pending.AccountID() != accountID(t, "account-1") {
		t.Error("marker lost its operation or account")
	}
	if !pending.CreatedAt().Equal(created) || pending.CreatedAt().Location() != time.UTC {
		t.Errorf("CreatedAt() = %v", pending.CreatedAt())
	}
}

func TestReplyFormattingRedactsSourceAndBody(t *testing.T) {
	t.Parallel()
	source := replySource(t, "synthetic-account", "private-folder-id", "private-message-id")
	draft := mail.NewReplyDraft(source, "Synthetic private reply")
	pending := draft.PendingSend(epochAttempt(), shared.Some("Synthetic source subject"))
	markers := []string{"private-folder-id", "private-message-id", "Synthetic private reply", "Synthetic source subject"}
	redacttest.AssertHides(t, draft, markers...)
	redacttest.AssertHides(t, pending, markers...)

	target := pending.Target()
	if target.Kind() != mail.SendTargetReply || target.Recipient().IsSome() || len(target.Recipients()) != 0 {
		t.Error("reply target retained recipients")
	}
	if got, _ := target.ReplySource().Get(); got != source {
		t.Error("reply target lost its source")
	}
	if pending.AccountID() != source.AccountID() {
		t.Error("reply marker is not scoped to the source account")
	}
	if pending.Phase() != mail.SingleRequestMayHaveDispatched() {
		t.Errorf("Phase() = %v", pending.Phase())
	}
}

func TestReplyAllAndForwardFormattingRedactsPrivateValues(t *testing.T) {
	t.Parallel()
	source := replySource(t, "private-account-id", "private-folder-id", "private-message-id")
	privateBody := "Synthetic private forward text"
	replyAll := mail.NewReplyAllDraft(source, replyAllTo(t, "reply-all-recipient@example.test"), mail.NewPlainTextBody(privateBody))
	forward := mail.NewForwardDraft(source, recipients(t, "forward-recipient@example.test"), mail.NewPlainTextBody(privateBody))
	pending := forward.PendingSend(epochAttempt(), shared.Some("Synthetic private source subject"))
	ready, err := pending.WithCreatedDraft(messageID(t, "private-draft-id"))
	if err != nil {
		t.Fatal(err)
	}
	sending, err := ready.BeforeDraftSend()
	if err != nil {
		t.Fatal(err)
	}
	submission := forward.Compose(mail.NewForwardSourceText(
		mail.ForwardHeaders{}.WithFrom("private-source@example.test"),
		mail.NewPlainTextBody("private forwarded body"),
	))
	values := []any{
		replyAll, replyAll.Recipients(), forward, submission, pending.Target(), pending.Phase(), pending,
		ready.Phase(), sending.Phase(), ready, sending, forward.Recipients(), source,
	}
	markers := []string{
		"forward-recipient@example.test",
		"reply-all-recipient@example.test",
		"private-account-id",
		"private-folder-id",
		"private-message-id",
		"private-draft-id",
		"Synthetic private source subject",
		privateBody,
		"private-source@example.test",
		"private forwarded body",
	}
	for _, value := range values {
		redacttest.AssertHides(t, value, markers...)
	}
}

func TestForwardSourceHeaderFieldsCannotInjectExtraLines(t *testing.T) {
	t.Parallel()
	draft := mail.NewForwardDraft(
		replySource(t, "synthetic-account", "synthetic-folder-id", "synthetic-message-id"),
		recipients(t, "forward-recipient@example.test"),
		mail.NewPlainTextBody("Synthetic note\nSubject: note content"),
	)
	headers := mail.ForwardHeaders{}.
		WithFrom("source@example.test\r\nBcc: injected@example.test").
		WithDate("Mon, 23 Nov\x07\nX-Date: injected").
		WithTo("original@example.test\rX-To: injected").
		WithCc("copy@example.test\nBcc: injected").
		WithSubject("Synthetic\r\nSubject: injected")
	composed := draft.Compose(mail.NewForwardSourceText(
		headers,
		mail.NewPlainTextBody("Source body\nSubject: body content"),
	))
	body := composed.Body().Value()

	want := "Synthetic note\nSubject: note content" +
		"\n\n---------- Forwarded message ----------\n" +
		"From: source@example.test Bcc: injected@example.test\n" +
		"Date: Mon, 23 Nov X-Date: injected\n" +
		"To: original@example.test X-To: injected\n" +
		"Cc: copy@example.test Bcc: injected\n" +
		"Subject: Synthetic Subject: injected\n" +
		"\nSource body\nSubject: body content"
	if body != want {
		t.Errorf("composed body =\n%q\nwant\n%q", body, want)
	}
	_, forwarded, _ := strings.Cut(body, "---------- Forwarded message ----------\n")
	headerBlock, _, _ := strings.Cut(forwarded, "\n\n")
	if lines := strings.Count(headerBlock, "\n") + 1; lines != 5 {
		t.Errorf("forwarded header block has %d lines", lines)
	}
	if composed.Source() != draft.Source() || len(composed.Recipients().List()) != 1 {
		t.Error("submission lost its source or recipients")
	}
}

func TestForwardHeadersOmitEmptyValues(t *testing.T) {
	t.Parallel()
	draft := mail.NewForwardDraft(
		replySource(t, "account", "folder", "message"),
		recipients(t, "a@example.test"),
		mail.NewPlainTextBody("note"),
	)
	headers := mail.ForwardHeaders{}.WithFrom(" \t\r\n").WithDate("\u00A0").WithSubject("  Hello   world  ")
	got := draft.Compose(mail.NewForwardSourceText(headers, mail.NewPlainTextBody("body"))).Body().Value()
	want := "note\n\n---------- Forwarded message ----------\nSubject: Hello world\n\nbody"
	if got != want {
		t.Errorf("composed body = %q, want %q", got, want)
	}
}

func TestDraftSendPhasesOnlyAdvanceAfterCreateAndBeforeSend(t *testing.T) {
	t.Parallel()
	source := replySource(t, "synthetic-account", "synthetic-folder-id", "synthetic-message-id")
	marker := mail.NewReplyAllDraft(source, replyAllTo(t, "synthetic@example.test"), mail.NewPlainTextBody("Synthetic reply-all body")).
		PendingSend(epochAttempt(), shared.None[string]())
	draftID := messageID(t, "synthetic-draft-id")

	if marker.Phase() != mail.CreateMayHaveDispatched() {
		t.Fatalf("initial phase = %v", marker.Phase())
	}
	if _, err := marker.BeforeDraftSend(); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("send before create error = %v", err)
	}
	if _, err := marker.AfterRejectedDraftSend(); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("rejection before send error = %v", err)
	}
	ready, err := marker.WithCreatedDraft(draftID)
	if err != nil {
		t.Fatal(err)
	}
	if ready.Phase() != mail.DraftReady(draftID) {
		t.Fatalf("phase after create = %v", ready.Phase())
	}
	if _, err := ready.WithCreatedDraft(draftID); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("second create error = %v", err)
	}
	sending, err := ready.BeforeDraftSend()
	if err != nil {
		t.Fatal(err)
	}
	if saved, _ := sending.Phase().DraftID().Get(); sending.Phase().Kind() != mail.PhaseSendMayHaveDispatched || saved != draftID {
		t.Fatalf("phase before send = %v", sending.Phase())
	}
	if _, err := sending.WithCreatedDraft(draftID); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("create after send error = %v", err)
	}
	if _, err := sending.BeforeDraftSend(); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("second send error = %v", err)
	}
	rejected, err := sending.AfterRejectedDraftSend()
	if err != nil {
		t.Fatal(err)
	}
	if rejected.Phase() != mail.DraftReady(draftID) {
		t.Errorf("phase after rejection = %v", rejected.Phase())
	}
	if marker.Phase() != mail.CreateMayHaveDispatched() {
		t.Error("a transition changed the original marker")
	}
}

func TestSingleRequestTargetsCannotUseDraftPhases(t *testing.T) {
	t.Parallel()
	source := replySource(t, "account", "folder", "message")
	reply := mail.NewReplyDraft(source, "body").PendingSend(epochAttempt(), shared.None[string]())
	draftID := messageID(t, "draft")
	if _, err := reply.WithCreatedDraft(draftID); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("reply create error = %v", err)
	}
	recovered, err := reply.WithRecoveredPhase(mail.DraftReady(draftID))
	if !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("reply recovered draft phase = %v, %v", recovered.Phase(), err)
	}
	if _, err := reply.BeforeDraftSend(); !errors.Is(err, mail.ErrSendPhaseTransition) {
		t.Errorf("reply send error = %v", err)
	}
}

func TestRecoveredPhaseMustBelongToTheTarget(t *testing.T) {
	t.Parallel()
	source := replySource(t, "account", "folder", "message")
	draftID := messageID(t, "draft")
	subject, err := mail.ParseSubject("subject")
	if err != nil {
		t.Fatal(err)
	}
	newMessage := mail.NewPendingNewMessage(accountID(t, "account"), epochAttempt(), recipient(t, "a@example.test"), subject)
	reply := mail.NewPendingReply(source, epochAttempt(), shared.None[string]())
	replyAll := mail.NewPendingReplyAll(source, epochAttempt(), shared.None[string]())
	forward := mail.NewPendingForward(source, recipients(t, "a@example.test"), epochAttempt(), shared.None[string]())

	phases := []mail.SendPhase{
		mail.SingleRequestMayHaveDispatched(),
		mail.CreateMayHaveDispatched(),
		mail.DraftReady(draftID),
		mail.SendMayHaveDispatched(draftID),
		{},
	}
	cases := []struct {
		name    string
		marker  mail.PendingSend
		accepts []bool
	}{
		{"new message", newMessage, []bool{true, false, false, false, false}},
		{"reply", reply, []bool{true, false, false, false, false}},
		{"reply all", replyAll, []bool{false, true, true, true, false}},
		{"forward", forward, []bool{false, true, true, true, false}},
	}
	for _, tc := range cases {
		for index, phase := range phases {
			recovered, err := tc.marker.WithRecoveredPhase(phase)
			if accepted := err == nil; accepted != tc.accepts[index] {
				t.Errorf("%s with %v: accepted = %v, want %v", tc.name, phase, accepted, tc.accepts[index])
				continue
			}
			if err == nil && recovered.Phase() != phase {
				t.Errorf("%s: recovered phase = %v, want %v", tc.name, recovered.Phase(), phase)
			}
			if err != nil && !errors.Is(err, mail.ErrSendPhaseTransition) {
				t.Errorf("%s: error = %v", tc.name, err)
			}
		}
	}
}

func TestForwardMarkerRetainsRecipientsAndSource(t *testing.T) {
	t.Parallel()
	source := replySource(t, "account", "folder", "message")
	pending := mail.NewForwardDraft(source, recipients(t, "a@example.test", "b@example.test"), mail.NewPlainTextBody("note")).
		PendingSend(epochAttempt(), shared.Some(""))
	target := pending.Target()
	if target.Kind() != mail.SendTargetForward || target.Recipient().IsSome() {
		t.Error("forward target has a single recipient")
	}
	if got := target.Recipients(); len(got) != 2 || got[1].Value() != "b@example.test" {
		t.Errorf("Recipients() = %v", got)
	}
	if subject, ok := target.Subject().Get(); !ok || subject != "" {
		t.Error("forward target did not keep an empty source subject as present")
	}
	if got, _ := target.ReplySource().Get(); got != source {
		t.Error("forward target lost its source")
	}
}

func TestSendOperationIDRoundTripsItsUUID(t *testing.T) {
	t.Parallel()
	id := mail.NewSendOperationID()
	if mail.SendOperationIDFromUUID(id.UUID()) != id {
		t.Error("operation ID did not round trip")
	}
	if id == mail.NewSendOperationID() {
		t.Error("two operation IDs were equal")
	}
}

func TestMailErrorMessages(t *testing.T) {
	t.Parallel()
	messages := map[error]string{
		mail.ErrEmptyMailboxAddress:               "mailbox address must not be empty",
		mail.ErrInvalidRecipient:                  "recipient must be one valid bare mail address",
		mail.ErrEmptyRecipients:                   "a forward needs at least one recipient",
		mail.ErrEmptySubject:                      "the message subject is empty",
		mail.ErrMultilineSubject:                  "the message subject contains a line break",
		mail.ErrFolderParentAccountMismatch:       "parent folder must belong to the same account",
		mail.ErrFolderSelfParent:                  "a folder cannot be its own parent",
		mail.ErrEmptyFolderDisplayName:            "the folder name is empty",
		mail.ErrFolderDisplayNameControlCharacter: "the folder name contains a control character",
		mail.ErrSendPhaseTransition:               "the send operation is not in the required phase",
	}
	for err, want := range messages {
		if err.Error() != want {
			t.Errorf("message = %q, want %q", err.Error(), want)
		}
	}
}

func TestDraftsDefaultToPlainOutgoingBody(t *testing.T) {
	t.Parallel()
	source := replySource(t, "account", "folder", "message")
	subject, err := mail.ParseSubject("Hello")
	if err != nil {
		t.Fatal(err)
	}
	replyAll := mail.NewReplyAllDraft(source, replyAllTo(t, "a@example.test"), mail.NewPlainTextBody("reply all"))
	forward := mail.NewForwardDraft(source, recipients(t, "a@example.test"), mail.NewPlainTextBody("note"))
	want := map[string]mail.OutgoingBody{
		"draft":     mail.NewDraft(recipient(t, "a@example.test"), subject, "new").OutgoingBody(),
		"reply":     mail.NewReplyDraft(source, "reply").OutgoingBody(),
		"reply-all": replyAll.OutgoingBody(),
		"forward":   forward.OutgoingBody(),
	}
	for name, body := range want {
		if body.IsHTML() || body.HTML() != "" {
			t.Errorf("%s defaults to HTML", name)
		}
	}
	if got := want["draft"].PlainText(); got != "new" {
		t.Errorf("draft plain = %q", got)
	}
	if got := want["reply-all"].PlainText(); got != "reply all" {
		t.Errorf("reply-all plain = %q", got)
	}
}

func TestWithOutgoingBodyReplacesTheBodyOnEveryDraft(t *testing.T) {
	t.Parallel()
	source := replySource(t, "account", "folder", "message")
	subject, err := mail.ParseSubject("Hello")
	if err != nil {
		t.Fatal(err)
	}
	body, err := mail.NewHTMLOutgoingBody("<p>rich</p>", "rich")
	if err != nil {
		t.Fatal(err)
	}
	draft := mail.NewDraft(recipient(t, "a@example.test"), subject, "plain")
	reply := mail.NewReplyDraft(source, "plain")
	replyAll := mail.NewReplyAllDraft(source, replyAllTo(t, "a@example.test"), mail.NewPlainTextBody("plain"))
	forward := mail.NewForwardDraft(source, recipients(t, "a@example.test"), mail.NewPlainTextBody("plain"))

	for name, got := range map[string]mail.OutgoingBody{
		"draft":     draft.WithOutgoingBody(body).OutgoingBody(),
		"reply":     reply.WithOutgoingBody(body).OutgoingBody(),
		"reply-all": replyAll.WithOutgoingBody(body).OutgoingBody(),
		"forward":   forward.WithOutgoingBody(body).OutgoingBody(),
	} {
		if !got.IsHTML() || got.HTML() != "<p>rich</p>" || got.PlainText() != "rich" {
			t.Errorf("%s did not take the HTML body", name)
		}
	}
	if got := draft.WithOutgoingBody(body).Body(); got != "rich" {
		t.Errorf("draft Body() = %q, want the plain companion", got)
	}
	if got := reply.WithOutgoingBody(body).Body(); got != "rich" {
		t.Errorf("reply Body() = %q, want the plain companion", got)
	}
	if got := replyAll.WithOutgoingBody(body).Body().Value(); got != "rich" {
		t.Errorf("reply-all Body() = %q, want the plain companion", got)
	}
	if got := forward.WithOutgoingBody(body).Note().Value(); got != "rich" {
		t.Errorf("forward Note() = %q, want the plain companion", got)
	}
	if draft.OutgoingBody().IsHTML() || reply.OutgoingBody().IsHTML() {
		t.Error("WithOutgoingBody changed the receiver")
	}
	redacttest.AssertHides(t, draft.WithOutgoingBody(body), "rich")
}

func TestForwardComposeHTMLEscapesSourceText(t *testing.T) {
	t.Parallel()
	note, err := mail.NewHTMLOutgoingBody("<p>See below</p>", "See below")
	if err != nil {
		t.Fatal(err)
	}
	draft := mail.NewForwardDraft(
		replySource(t, "account", "folder", "message"),
		recipients(t, "a@example.test"),
		mail.NewPlainTextBody(""),
	).WithOutgoingBody(note)
	headers := mail.ForwardHeaders{}.
		WithFrom("<img src=x onerror=alert(1)> & Co <a@example.test>").
		WithSubject("<script>x</script>")
	submission := draft.Compose(mail.NewForwardSourceText(headers, mail.NewPlainTextBody("<script>alert(1)</script> & <b>raw</b>")))
	body := submission.OutgoingBody()

	wantHTML := "<p>See below</p><hr><p><b>---------- Forwarded message ----------</b>" +
		"<br>From: &lt;img src=x onerror=alert(1)&gt; &amp; Co &lt;a@example.test&gt;" +
		"<br>Subject: &lt;script&gt;x&lt;/script&gt;" +
		"</p><pre>&lt;script&gt;alert(1)&lt;/script&gt; &amp; &lt;b&gt;raw&lt;/b&gt;</pre>"
	if !body.IsHTML() || body.HTML() != wantHTML {
		t.Fatalf("composed html = %q, want %q", body.HTML(), wantHTML)
	}
	for _, injected := range []string{"<script>", "<img", "<b>raw"} {
		if strings.Contains(body.HTML(), injected) {
			t.Errorf("composed html contains injected markup %q", injected)
		}
	}
	wantPlain := "See below\n\n---------- Forwarded message ----------\n" +
		"From: <img src=x onerror=alert(1)> & Co <a@example.test>\n" +
		"Subject: <script>x</script>\n\n" +
		"<script>alert(1)</script> & <b>raw</b>"
	if body.PlainText() != wantPlain || submission.Body().Value() != wantPlain {
		t.Fatalf("composed plain = %q, want %q", body.PlainText(), wantPlain)
	}
}

func TestForwardComposeHTMLOmitsEmptyHeaders(t *testing.T) {
	t.Parallel()
	note, err := mail.NewHTMLOutgoingBody("<p>n</p>", "n")
	if err != nil {
		t.Fatal(err)
	}
	draft := mail.NewForwardDraft(replySource(t, "a", "f", "m"), recipients(t, "a@example.test"), mail.NewPlainTextBody("")).WithOutgoingBody(note)
	got := draft.Compose(mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("b"))).OutgoingBody().HTML()
	want := "<p>n</p><hr><p><b>---------- Forwarded message ----------</b></p><pre>b</pre>"
	if got != want {
		t.Fatalf("html = %q, want %q", got, want)
	}
}

func TestForwardComposePlainNoteStaysPlain(t *testing.T) {
	t.Parallel()
	draft := mail.NewForwardDraft(replySource(t, "a", "f", "m"), recipients(t, "a@example.test"), mail.NewPlainTextBody("note"))
	submission := draft.Compose(mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("<b>b</b>")))
	if submission.OutgoingBody().IsHTML() || submission.OutgoingBody().HTML() != "" {
		t.Fatal("a plain note composed an HTML forward")
	}
	if got := submission.OutgoingBody().PlainText(); got != "note\n\n---------- Forwarded message ----------\n\n<b>b</b>" {
		t.Fatalf("plain = %q", got)
	}
}

func TestForwardSubmissionWithOutgoingBody(t *testing.T) {
	t.Parallel()
	draft := mail.NewForwardDraft(replySource(t, "a", "f", "m"), recipients(t, "a@example.test"), mail.NewPlainTextBody("note"))
	submission := draft.Compose(mail.NewForwardSourceText(mail.ForwardHeaders{}, mail.NewPlainTextBody("b")))
	body, err := mail.NewHTMLOutgoingBody("<p>x</p>", "x")
	if err != nil {
		t.Fatal(err)
	}
	replaced := submission.WithOutgoingBody(body)
	if !replaced.OutgoingBody().IsHTML() || replaced.Body().Value() != "x" {
		t.Fatal("WithOutgoingBody did not replace the composed body")
	}
	if submission.OutgoingBody().IsHTML() {
		t.Fatal("WithOutgoingBody changed the receiver")
	}
}
