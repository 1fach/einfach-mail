package mail_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

var formattedParagraphs = []appmail.RichParagraph{
	{Runs: []appmail.RichRun{{Text: "Hello "}, {Text: "there", Bold: true}}},
	{Block: appmail.RichBullet, Runs: []appmail.RichRun{{Text: "one  item"}}},
}

func richBody(t *testing.T, paragraphs []appmail.RichParagraph) domainmail.OutgoingBody {
	t.Helper()
	body, err := appmail.NewRichDraftBody(paragraphs)
	if err != nil {
		t.Fatalf("NewRichDraftBody() error = %v", err)
	}
	return body
}

// graphForm is how Graph documents it returns an HTML body it stored.
func graphForm(body domainmail.OutgoingBody) domainmail.OutgoingBody {
	return applicationtest.Must(domainmail.NewHTMLOutgoingBody(serverForms["Graph documented wrapper"](body.HTML()), ""))
}

// emptyGraphWrapper is the documented Graph wrapper around a body with no
// content, as Graph may return a plain draft it converted to HTML.
var emptyGraphWrapper = applicationtest.Must(domainmail.NewHTMLOutgoingBody(serverForms["Graph documented wrapper"](""), ""))

func (f *draftFixture) withBody(content domainmail.DraftContent, body domainmail.OutgoingBody) domainmail.DraftContent {
	return content.WithBody(body)
}

func TestLoadServerDraftOpensHTMLTheEditorCanShow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	id := applicationtest.MessageID("draft-1")
	formatted := richBody(t, formattedParagraphs)
	for name, tc := range map[string]struct {
		server domainmail.OutgoingBody
		want   domainmail.OutgoingBody
		err    error
	}{
		"our HTML in the Graph wrapper": {server: graphForm(formatted), want: formatted},
		"a blank HTML body is plain text": {
			server: applicationtest.Must(domainmail.NewHTMLOutgoingBody(" \r\n", "")),
			want:   domainmail.NewPlainOutgoingBody(""),
		},
		"an empty Graph wrapper is plain text": {server: emptyGraphWrapper, want: domainmail.NewPlainOutgoingBody("")},
		"a plain body":                         {server: domainmail.NewPlainOutgoingBody("plain"), want: domainmail.NewPlainOutgoingBody("plain")},
		"styled HTML": {
			server: applicationtest.Must(domainmail.NewHTMLOutgoingBody(`<p style="color:red">x</p>`, "")),
			err:    appmail.ErrDraftNotEditable,
		},
		"an inline image": {
			server: applicationtest.Must(domainmail.NewHTMLOutgoingBody(`<p>x<img src="cid:a@example.test"></p>`, "")),
			err:    appmail.ErrDraftNotEditable,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
			f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
				return f.saved(t, f.withBody(f.content(t, "bob@example.test", "Plan", ""), tc.server)), nil
			}
			draft, err := f.workflow.LoadServerDraft(ctx, f.drafts, id)
			if !errors.Is(err, tc.err) {
				t.Fatalf("LoadServerDraft() error = %v, want %v", err, tc.err)
			}
			if tc.err == nil && draft.Content().Body() != tc.want {
				t.Fatalf("body = %q, want %q", draft.Content().Body().HTML(), tc.want.HTML())
			}
			if tc.err == nil && (draft.Rich != nil) != tc.want.IsHTML() {
				t.Fatalf("Rich = %v, want paragraphs only for an HTML body", draft.Rich)
			}
			if tc.want == formatted && !reflect.DeepEqual(draft.Rich, formattedParagraphs) {
				t.Fatalf("Rich = %#v, want the paragraphs the workflow read", draft.Rich)
			}
			if required, _ := f.cache.FolderWriteSyncRequired(ctx, f.drafts); required {
				t.Error("a load marked Drafts")
			}
		})
	}
}

func TestDraftsWithHTMLNeedTheSendHTMLCapability(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	id := applicationtest.MessageID("draft-1")
	formatted := richBody(t, formattedParagraphs)
	withoutHTML := func(f *draftFixture) {
		actions := []domainaccount.MailAction{domainaccount.MailActionSend, domainaccount.MailActionSaveDraft}
		for action := domainaccount.MailActionSetReadState; action <= domainaccount.MailActionMoveFolder; action++ {
			actions = append(actions, action)
		}
		f.provider.Capabilities = domainaccount.NewMailCapabilities(actions...)
	}
	t.Run("a formatted draft stays not editable", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		withoutHTML(f)
		f.cacheDraftRow(id, domainshared.Some(true), f.drafts)
		f.provider.LoadDraftFn = func(domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
			return f.saved(t, f.withBody(f.content(t, "", "", ""), graphForm(formatted))), nil
		}
		if _, err := f.workflow.LoadServerDraft(ctx, f.drafts, id); !errors.Is(err, appmail.ErrDraftNotEditable) {
			t.Fatalf("error = %v, want ErrDraftNotEditable", err)
		}
		if _, err := f.workflow.ReloadServerDraft(ctx, id); !errors.Is(err, appmail.ErrDraftNotEditable) {
			t.Fatalf("reload error = %v, want ErrDraftNotEditable", err)
		}
	})
	t.Run("saving HTML is refused before any marker or request", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		withoutHTML(f)
		content := f.withBody(f.content(t, "", "Plan", ""), formatted)
		if _, err := f.workflow.SaveNewDraft(ctx, content, nil, draftTime); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("SaveNewDraft error = %v, want ErrUnsupportedOperation", err)
		}
		update := applicationtest.Must(domainmail.NewDraftUpdate(f.saved(t, f.content(t, "", "Plan", "")), content))
		if _, err := f.workflow.UpdateServerDraft(ctx, update); !errors.Is(err, appshared.ErrUnsupportedOperation) {
			t.Fatalf("UpdateServerDraft error = %v, want ErrUnsupportedOperation", err)
		}
		required, _ := f.cache.FolderWriteSyncRequired(ctx, f.drafts)
		if _, found := f.cache.PendingDraft(); found || required || f.count("CreateServerDraft")+f.count("UpdateServerDraft") != 0 {
			t.Fatalf("a refused HTML save left a trace: calls=%v", f.provider.Calls())
		}
	})
}

func TestSaveNewDraftWithHTMLKeepsTheMarkerFlow(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	formatted := richBody(t, formattedParagraphs)
	t.Run("the Graph echo confirms our HTML", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		content := f.withBody(f.content(t, "bob@example.test", "Plan", ""), formatted)
		var markerAtDispatch domainmail.PendingDraftSave
		f.provider.CreateServerDraftFn = func(_ domainmail.DraftOperationID, sent domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
			markerAtDispatch, _ = f.cache.PendingDraft()
			if sent.Body() != formatted {
				t.Errorf("sent body = %q, want the composer's HTML", sent.Body().HTML())
			}
			return applicationtest.ServerDraft(f.account, applicationtest.MessageID("created"), "v1", sent.WithBody(graphForm(sent.Body()))), nil
		}
		outcome, err := f.workflow.SaveNewDraft(ctx, content, nil, draftTime)
		if err != nil || outcome.MarkerErr != nil {
			t.Fatalf("SaveNewDraft() = %v, %v", outcome, err)
		}
		if outcome.Draft.Content().Body() != formatted {
			t.Errorf("bound body = %q, want the composer's HTML", outcome.Draft.Content().Body().HTML())
		}
		if subject, ok := markerAtDispatch.Subject().Get(); !ok || subject != "Plan" {
			t.Errorf("marker at dispatch = %v, want the body-free marker with the subject", markerAtDispatch)
		}
		if _, found := f.cache.PendingDraft(); found || f.count("CreateServerDraft") != 1 {
			t.Fatalf("marker left or create repeated: calls=%v", f.provider.Calls())
		}
	})
	for name, echoed := range map[string]domainmail.OutgoingBody{
		"another HTML body": richBody(t, []appmail.RichParagraph{{Runs: []appmail.RichRun{{Text: "Hello there"}}}}),
		"HTML it cannot read": applicationtest.Must(domainmail.NewHTMLOutgoingBody(
			`<div class="x">`+formatted.HTML()+`</div>`, "")),
		"plain text": domainmail.NewPlainOutgoingBody(formatted.PlainText()),
	} {
		t.Run("an echo with "+name+" is an unknown outcome", func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			content := f.withBody(f.content(t, "", "Plan", ""), formatted)
			f.provider.CreateServerDraftFn = func(_ domainmail.DraftOperationID, sent domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
				return applicationtest.ServerDraft(f.account, applicationtest.MessageID("created"), "v1", sent.WithBody(echoed)), nil
			}
			_, err := f.workflow.SaveNewDraft(ctx, content, nil, draftTime)
			if !errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) {
				t.Fatalf("error = %v, want ErrDraftSaveOutcomeUnknown", err)
			}
			if _, found := f.cache.PendingDraft(); !found || f.count("CreateServerDraft") != 1 {
				t.Fatalf("an unknown create must keep its marker and send once: calls=%v", f.provider.Calls())
			}
		})
	}
	for name, tc := range map[string]struct {
		sent domainmail.OutgoingBody
		want error
	}{
		"an empty plain body":         {domainmail.NewPlainOutgoingBody(""), nil},
		"an empty rich body":          {richBody(t, nil), appmail.ErrDraftSaveOutcomeUnknown},
		"a plain body with some text": {domainmail.NewPlainOutgoingBody("x"), appmail.ErrDraftSaveOutcomeUnknown},
	} {
		t.Run("an empty Graph wrapper echoing "+name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			f.provider.CreateServerDraftFn = func(_ domainmail.DraftOperationID, sent domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
				return applicationtest.ServerDraft(f.account, applicationtest.MessageID("created"), "v1", sent.WithBody(emptyGraphWrapper)), nil
			}
			_, err := f.workflow.SaveNewDraft(ctx, f.withBody(f.content(t, "", "Plan", ""), tc.sent), nil, draftTime)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if _, found := f.cache.PendingDraft(); found != (tc.want != nil) {
				t.Fatalf("marker kept = %v, want it kept only for an unknown outcome", found)
			}
		})
	}
	t.Run("HTML the editor could not open again is refused before the marker", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		raw := applicationtest.Must(domainmail.NewHTMLOutgoingBody(`<p style="color:red">x</p>`, "x"))
		if _, err := f.workflow.SaveNewDraft(ctx, f.withBody(f.content(t, "", "", ""), raw), nil, draftTime); !errors.Is(err, appmail.ErrDraftNotEditable) {
			t.Fatalf("error = %v, want ErrDraftNotEditable", err)
		}
		if _, found := f.cache.PendingDraft(); found || f.count("CreateServerDraft") != 0 {
			t.Fatal("a refused body staged a marker or reached the provider")
		}
	})
	t.Run("the workflow sends HTML in the form the composer writes", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		loose := applicationtest.Must(domainmail.NewHTMLOutgoingBody("<p><strong>a</strong>  b</p>", ""))
		if _, err := f.workflow.SaveNewDraft(ctx, f.withBody(f.content(t, "", "", ""), loose), nil, draftTime); err != nil {
			t.Fatal(err)
		}
		created := f.provider.CreatedDrafts()
		if want := "<p><b>a</b> b</p>"; len(created) != 1 || created[0].Body().HTML() != want {
			t.Fatalf("created = %v, want one draft with %q", created, want)
		}
	})
}

func TestUpdateServerDraftWithHTML(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	formatted := richBody(t, formattedParagraphs)
	t.Run("plain to HTML is a change, confirmed by the Graph echo", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		source := f.saved(t, f.content(t, "", "Plan", formatted.PlainText()))
		update, err := domainmail.NewDraftUpdate(source, source.Content().WithBody(formatted))
		if err != nil {
			t.Fatalf("switching to HTML must be a change: %v", err)
		}
		f.provider.UpdateServerDraftFn = func(u domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
			return applicationtest.ServerDraft(f.account, source.MessageID(), "v2", u.Updated().WithBody(graphForm(u.Updated().Body()))), nil
		}
		outcome, err := f.workflow.UpdateServerDraft(ctx, update)
		if err != nil || outcome.Draft.Content().Body() != formatted {
			t.Fatalf("UpdateServerDraft() = %v, %v", outcome.Draft.Content().Body().HTML(), err)
		}
	})
	t.Run("a wrong echo keeps the folder marker", func(t *testing.T) {
		t.Parallel()
		f := newDraftFixture(t)
		source := f.saved(t, f.content(t, "", "Plan", "plain"))
		update := applicationtest.Must(domainmail.NewDraftUpdate(source, source.Content().WithBody(formatted)))
		f.provider.UpdateServerDraftFn = func(u domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
			return applicationtest.ServerDraft(f.account, source.MessageID(), "v2", u.Updated().WithBody(domainmail.NewPlainOutgoingBody("plain"))), nil
		}
		if _, err := f.workflow.UpdateServerDraft(ctx, update); !errors.Is(err, appmail.ErrDraftSaveOutcomeUnknown) {
			t.Fatalf("error = %v, want ErrDraftSaveOutcomeUnknown", err)
		}
		if required, _ := f.cache.FolderWriteSyncRequired(ctx, f.drafts); !required || f.count("UpdateServerDraft") != 1 {
			t.Fatalf("an unknown update must keep the Drafts marker and send once: calls=%v", f.provider.Calls())
		}
	})
}

func TestRecoverPendingDraftSaveReadsHTML(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	formatted := richBody(t, formattedParagraphs)
	for name, tc := range map[string]struct {
		found domainmail.OutgoingBody
		err   error
	}{
		"our HTML":         {found: graphForm(formatted)},
		"HTML with styles": {found: applicationtest.Must(domainmail.NewHTMLOutgoingBody(`<p style="x">y</p>`, "")), err: appmail.ErrDraftSaveOutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			pending := domainmail.NewPendingDraftSave(f.account, domainmail.NewDraftOperationID(), domainshared.None[string](), draftTime)
			f.cache.SeedPendingDraftSave(pending)
			f.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
				return f.saved(t, f.withBody(f.content(t, "", "", ""), tc.found)), nil
			}
			recovery, err := f.workflow.RecoverPendingDraftSave(ctx, pending.OperationID())
			if !errors.Is(err, tc.err) {
				t.Fatalf("error = %v, want %v", err, tc.err)
			}
			_, markerKept := f.cache.PendingDraft()
			if tc.err == nil && (recovery.Draft.Content().Body() != formatted || markerKept) {
				t.Fatalf("recovery = %q, marker kept %v", recovery.Draft.Content().Body().HTML(), markerKept)
			}
			if tc.err != nil && !markerKept {
				t.Fatal("a found draft the editor cannot show must keep the marker")
			}
		})
	}
}

// TestPlainDraftEchoMustHoldTheSentText pins the write-safety contract that a
// create or update confirms only when the server echoes the plain text that was
// sent, up to line endings. Any other echo is an unknown outcome that keeps its
// marker, and nothing is retried.
func TestPlainDraftEchoMustHoldTheSentText(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	for name, tc := range map[string]struct {
		echoed string
		want   error
	}{
		"the same text":            {"first line\nsecond line", nil},
		"the text with CRLF":       {"first line\r\nsecond line", nil},
		"other text":               {"first line\nanother line", appmail.ErrDraftSaveOutcomeUnknown},
		"the text without a line":  {"first line", appmail.ErrDraftSaveOutcomeUnknown},
		"the text with a trailing": {"first line\nsecond line\n", appmail.ErrDraftSaveOutcomeUnknown},
	} {
		echo := domainmail.NewPlainOutgoingBody(tc.echoed)
		t.Run("create echoing "+name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			f.provider.CreateServerDraftFn = func(_ domainmail.DraftOperationID, sent domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
				return applicationtest.ServerDraft(f.account, applicationtest.MessageID("created"), "v1", sent.WithBody(echo)), nil
			}
			_, err := f.workflow.SaveNewDraft(ctx, f.content(t, "", "Plan", "first line\nsecond line"), nil, draftTime)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if _, found := f.cache.PendingDraft(); found != (tc.want != nil) || f.count("CreateServerDraft") != 1 {
				t.Fatalf("marker kept = %v with %d creates, want it kept only for an unknown outcome and one create", found, f.count("CreateServerDraft"))
			}
		})
		t.Run("update echoing "+name, func(t *testing.T) {
			t.Parallel()
			f := newDraftFixture(t)
			source := f.saved(t, f.content(t, "", "Plan", "old"))
			update := applicationtest.Must(domainmail.NewDraftUpdate(source, f.content(t, "", "Plan", "first line\nsecond line")))
			f.provider.UpdateServerDraftFn = func(u domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
				return applicationtest.ServerDraft(f.account, source.MessageID(), "v2", u.Updated().WithBody(echo)), nil
			}
			_, err := f.workflow.UpdateServerDraft(ctx, update)
			if !errors.Is(err, tc.want) || (tc.want == nil && err != nil) {
				t.Fatalf("error = %v, want %v", err, tc.want)
			}
			if required, _ := f.cache.FolderWriteSyncRequired(ctx, f.drafts); required != (tc.want != nil) || f.count("UpdateServerDraft") != 1 {
				t.Fatalf("Drafts marker kept = %v with %d updates, want it kept only for an unknown outcome and one update", required, f.count("UpdateServerDraft"))
			}
		})
	}
}
