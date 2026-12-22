package mail_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
)

const htmlWithActiveContent = `<p>Hi <b>there</b></p><script>alert(1)</script><img src="https://example.test/x.png">` +
	`<p style="color:red"><a href="http://example.test">insecure</a> <a href="https://example.test/ok">ok</a></p>`

func rawHTMLBody(t *testing.T) domainmail.OutgoingBody {
	t.Helper()
	body, err := domainmail.NewHTMLOutgoingBody(htmlWithActiveContent, "Hi there")
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// withoutSendHTML grants every send action except sending HTML.
func withoutSendHTML(f *mailFixture) {
	f.provider.Capabilities = domainaccount.NewMailCapabilities(
		domainaccount.MailActionSend, domainaccount.MailActionReply,
		domainaccount.MailActionReplyAll, domainaccount.MailActionForward,
	)
}

type htmlSend struct {
	name string
	run  func(t *testing.T, f *mailFixture) error
}

func htmlSends() []htmlSend {
	ctx := context.Background()
	return []htmlSend{
		{"send", func(t *testing.T, f *mailFixture) error {
			_, err := f.workflow.SendMessage(ctx, syntheticDraft(t).WithOutgoingBody(rawHTMLBody(t)), syncStart)
			return err
		}},
		{"reply", func(t *testing.T, f *mailFixture) error {
			source := domainmail.NewReplySource(f.inbox, f.message)
			_, err := f.workflow.ReplyToMessage(ctx, domainmail.NewReplyDraft(source, "x").WithOutgoingBody(rawHTMLBody(t)), syncStart)
			return err
		}},
		{"reply-all", func(t *testing.T, f *mailFixture) error {
			draft := replyAllDraftFor(f, []string{"recipient@example.test"}, nil).WithOutgoingBody(rawHTMLBody(t))
			_, err := f.workflow.ReplyAllToMessage(ctx, draft, syncStart)
			return err
		}},
		{"forward", func(t *testing.T, f *mailFixture) error {
			_, err := f.workflow.ForwardMessage(ctx, forwardDraftFor(f).WithOutgoingBody(rawHTMLBody(t)), syncStart)
			return err
		}},
	}
}

func forwardDraftFor(f *mailFixture) domainmail.ForwardDraft {
	recipients := applicationtest.Must(domainmail.NewRecipients([]domainmail.Recipient{
		applicationtest.Must(domainmail.ParseRecipient("recipient@example.test")),
	}))
	return domainmail.NewForwardDraft(domainmail.NewReplySource(f.inbox, f.message), recipients, domainmail.NewPlainTextBody("fyi"))
}

func TestHTMLSendNeedsSendHTMLBeforeAnyReservationOrMarker(t *testing.T) {
	t.Parallel()
	for _, send := range htmlSends() {
		t.Run(send.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			withoutSendHTML(f)

			if err := send.run(t, f); !errors.Is(err, appshared.ErrUnsupportedOperation) {
				t.Fatalf("error = %v, want ErrUnsupportedOperation", err)
			}
			if f.cache.Count("StagePendingSend") != 0 {
				t.Fatal("a refused HTML send staged a marker")
			}
			if _, found := f.cache.Pending(); found {
				t.Fatal("a refused HTML send left a marker")
			}
			if f.writes() != 0 || f.provider.Count("ReadForwardSourceText") != 0 {
				t.Fatalf("a refused HTML send reached the provider: %v", f.provider.Calls())
			}
			reservation, err := f.reservations.ReserveAccount(f.account)
			if err != nil {
				t.Fatalf("a refused HTML send kept its reservation: %v", err)
			}
			reservation.Release()
		})
	}
}

func TestPlainSendNeedsNoSendHTML(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newMailFixture(t).synced(t)
	withoutSendHTML(f)
	source := domainmail.NewReplySource(f.inbox, f.message)
	steps := map[string]func() (appmail.SendOutcome, error){
		"send": func() (appmail.SendOutcome, error) { return f.workflow.SendMessage(ctx, syntheticDraft(t), syncStart) },
		"reply": func() (appmail.SendOutcome, error) {
			return f.workflow.ReplyToMessage(ctx, domainmail.NewReplyDraft(source, "x"), syncStart)
		},
		"reply-all": func() (appmail.SendOutcome, error) {
			return f.workflow.ReplyAllToMessage(ctx, replyAllDraftFor(f, []string{"recipient@example.test"}, nil), syncStart)
		},
		"forward": func() (appmail.SendOutcome, error) {
			return f.workflow.ForwardMessage(ctx, forwardDraftFor(f), syncStart)
		},
	}
	for _, name := range []string{"send", "reply", "reply-all", "forward"} {
		if outcome, err := steps[name](); err != nil || outcome.Kind != appmail.SendAccepted {
			t.Fatalf("%s = %+v, %v", name, outcome, err)
		}
	}
	for i, body := range f.provider.SentOutgoingBodies() {
		if body.IsHTML() {
			t.Errorf("send %d reached the provider as HTML", i)
		}
	}
}

func TestHTMLSendSanitizesAgainAtTheApplicationBoundary(t *testing.T) {
	t.Parallel()
	for _, send := range htmlSends() {
		t.Run(send.name, func(t *testing.T) {
			t.Parallel()
			f := newMailFixture(t).synced(t)
			if err := send.run(t, f); err != nil {
				t.Fatal(err)
			}
			bodies := f.provider.SentOutgoingBodies()
			if len(bodies) != 1 || !bodies[0].IsHTML() {
				t.Fatalf("provider bodies = %v, want one HTML body", bodies)
			}
			html := bodies[0].HTML()
			for _, forbidden := range []string{"script", "alert", "<img", "style", "http://"} {
				if strings.Contains(html, forbidden) {
					t.Errorf("provider received html containing %q: %q", forbidden, html)
				}
			}
			if !strings.Contains(html, "<b>there</b>") || !strings.Contains(html, `href="https://example.test/ok"`) {
				t.Errorf("sanitizer dropped allowed content: %q", html)
			}
		})
	}
}

func TestHTMLSendRefusesOversizedBodyBeforeAnyMarker(t *testing.T) {
	t.Parallel()
	// Escaped when sanitized, so it fits the domain bound and overflows the sanitized one.
	growing, err := domainmail.NewHTMLOutgoingBody(strings.Repeat("&", 500_000), "x")
	if err != nil {
		t.Fatal(err)
	}
	f := newMailFixture(t).synced(t)
	_, err = f.workflow.SendMessage(context.Background(), syntheticDraft(t).WithOutgoingBody(growing), syncStart)
	if !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
		t.Fatalf("error = %v, want ErrOutgoingBodyTooLarge", err)
	}
	if f.cache.Count("StagePendingSend") != 0 || f.writes() != 0 {
		t.Fatal("an oversized body staged a marker or reached the provider")
	}
}

func TestHTMLForwardChecksTheComposedBodyBeforeStaging(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	// The note fits, and the escaped source pushes the composed forward over the bound.
	note, err := domainmail.NewHTMLOutgoingBody("<p>"+strings.Repeat("a", domainmail.MaxOutgoingHTMLBytes-1_000)+"</p>", "note")
	if err != nil {
		t.Fatal(err)
	}
	f.provider.ForwardSourceFn = func() (domainmail.ForwardSourceText, error) {
		return domainmail.NewForwardSourceText(
			domainmail.ForwardHeaders{},
			domainmail.NewPlainTextBody(strings.Repeat("b", 100_000)),
		), nil
	}
	_, err = f.workflow.ForwardMessage(context.Background(), forwardDraftFor(f).WithOutgoingBody(note), syncStart)
	if !errors.Is(err, domainmail.ErrOutgoingBodyTooLarge) {
		t.Fatalf("error = %v, want ErrOutgoingBodyTooLarge", err)
	}
	if f.cache.Count("StagePendingSend") != 0 || f.provider.Count("CreateForwardDraft") != 0 {
		t.Fatal("an oversized composed forward staged a marker or created a draft")
	}
	if _, found := f.cache.Pending(); found {
		t.Fatal("an oversized composed forward left a marker")
	}
	reservation, err := f.reservations.ReserveAccount(f.account)
	if err != nil {
		t.Fatalf("an oversized composed forward kept its reservation: %v", err)
	}
	reservation.Release()
}

func TestHTMLForwardSendsTheSanitizedComposedBody(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	f.provider.ForwardSourceFn = func() (domainmail.ForwardSourceText, error) {
		return domainmail.NewForwardSourceText(
			domainmail.ForwardHeaders{}.WithFrom("sender@example.test"),
			domainmail.NewPlainTextBody("<script>alert(1)</script> source\uFFFC"),
		), nil
	}
	if _, err := f.workflow.ForwardMessage(context.Background(), forwardDraftFor(f).WithOutgoingBody(rawHTMLBody(t)), syncStart); err != nil {
		t.Fatal(err)
	}
	bodies := f.provider.SentOutgoingBodies()
	if len(bodies) != 1 || !bodies[0].IsHTML() {
		t.Fatalf("bodies = %v", bodies)
	}
	html := bodies[0].HTML()
	if strings.Contains(html, "<script") || !strings.Contains(html, "&lt;script&gt;alert(1)&lt;/script&gt; source") {
		t.Fatalf("source text was not carried as escaped text: %q", html)
	}
	if !strings.Contains(html, "Forwarded message") || !strings.Contains(html, "From: sender@example.test") {
		t.Fatalf("forward header missing: %q", html)
	}
	if !strings.Contains(bodies[0].PlainText(), "alert(1)</script> source") {
		t.Fatalf("plain companion = %q", bodies[0].PlainText())
	}
	if strings.Contains(bodies[0].PlainText(), "\uFFFC") {
		t.Fatalf("composed plain companion kept an object replacement character: %q", bodies[0].PlainText())
	}
}

func TestHTMLSendKeepsTheMarkerRules(t *testing.T) {
	t.Parallel()
	f := newMailFixture(t).synced(t)
	phases := phaseAtWrites(f)
	f.provider.SendFn = func() error { return appmail.ErrSendOutcomeUnknown }
	draft := syntheticDraft(t).WithOutgoingBody(rawHTMLBody(t))

	outcome, err := f.workflow.SendMessage(context.Background(), draft, syncStart)
	if err != nil || outcome.Kind != appmail.SendOutcomeUnknown {
		t.Fatalf("SendMessage() = %+v, %v", outcome, err)
	}
	if len(*phases) != 1 || (*phases)[0] != domainmail.PhaseSingleRequestMayHaveDispatched {
		t.Fatalf("marker phases at dispatch = %v", *phases)
	}
	f.provider.SendFn = nil
	if _, err := f.workflow.SendMessage(context.Background(), draft, syncStart); !errors.Is(err, appmail.ErrSendAlreadyPending) {
		t.Fatalf("second send error = %v, want ErrSendAlreadyPending", err)
	}
	if f.provider.Count("SendMail") != 1 {
		t.Fatalf("SendMail count = %d, want no retry", f.provider.Count("SendMail"))
	}
}
