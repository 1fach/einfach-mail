package mail

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/richtext"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func richDraftBody(t *testing.T, html string) domainmail.OutgoingBody {
	t.Helper()
	return applicationtest.Must(domainmail.NewHTMLOutgoingBody(html, ""))
}

// loadedFor is what the workflow hands the composer for draft.
func loadedFor(t *testing.T, draft domainmail.VersionedServerDraft) loadedDraft {
	t.Helper()
	editable := appmail.EditableDraft{VersionedServerDraft: draft}
	if body := draft.Content().Body(); body.IsHTML() {
		rich, err := appmail.ParseRichDraftHTML(body.HTML())
		if err != nil {
			t.Fatal(err)
		}
		editable.Rich = rich
	}
	return newLoadedDraft(editable)
}

// graphWrapped is the document Microsoft Graph returns for an HTML body.
func graphWrapped(fragment string) string {
	return "<html>\r\n<head>\r\n<meta http-equiv=\"Content-Type\" content=\"text/html; charset=utf-8\">\r\n" +
		"<meta content=\"text/html; charset=us-ascii\">\r\n</head>\r\n<body>\r\n" + fragment + "\r\n</body>\r\n</html>\r\n"
}

func richServerDraft(t *testing.T, h *mailTestHarness, id domainshared.MessageID, version, html string) domainmail.VersionedServerDraft {
	t.Helper()
	content := draftContent(t, []string{"bob@example.test"}, "Plan", "").WithBody(richDraftBody(t, html))
	return applicationtest.ServerDraft(h.accountID, id, version, content)
}

// formattedText is a bold word, a nested list and a quote with a soft break.
func formattedText() richtext.Text {
	run := func(text string) richtext.Run { return richtext.Run{Text: text} }
	return richtext.TextOf(
		richtext.Paragraph{Runs: []richtext.Run{{Text: "Hello", Attributes: richtext.Attributes{Weight: 700}}, run("  world")}},
		richtext.Paragraph{Style: richtext.ParagraphStyle{List: richtext.Bullets}, Runs: []richtext.Run{run("one")}},
		richtext.Paragraph{Style: richtext.ParagraphStyle{List: richtext.Bullets, Indent: 1}, Runs: []richtext.Run{run("two")}},
		richtext.Paragraph{Style: richtext.ParagraphStyle{Quote: true, QuoteDepth: 1}, Runs: []richtext.Run{run("quoted\u2028line")}},
	)
}

func editorParagraphs(t *testing.T, cs *composerState) []appmail.RichParagraph {
	t.Helper()
	paragraphs, ok := draftRichParagraphs(cs.doc.Text())
	if !ok {
		t.Fatal("the editor holds what a draft cannot keep")
	}
	return paragraphs
}

func TestFormattedDraftSavesReopensAndSavesAgain(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	h.view.composer.to.Set("bob@example.test")
	h.view.composer.subject.Set("Plan")
	cs := openedComposer(t, h, tt)
	cs.doc.SetText(formattedText())
	tt.Frame()
	want := editorParagraphs(t, cs)

	var savedHTML string
	h.provider.CreateServerDraftFn = func(_ domainmail.DraftOperationID, content domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
		savedHTML = content.Body().HTML()
		return richServerDraft(t, h, applicationtest.MessageID("d1"), "v1", graphWrapped(savedHTML)), nil
	}
	click(t, tt, "Save draft")
	waitMailUntil(t, tt, func() bool { return cs.bound && !cs.inFlight }, "draft created")
	if cs.status != composerDraftSaved {
		t.Fatalf("status = %v, want saved: the server's wrapped copy must confirm the save", cs.status)
	}
	click(t, tt, "Close")

	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		return richServerDraft(t, h, id, "v1", graphWrapped(savedHTML)), nil
	}
	openDraftFromDrafts(t, h, tt, "Plan")
	click(t, tt, "Edit draft")
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil }, "composer reopened")
	cs = h.view.composer
	if !reflect.DeepEqual(editorParagraphs(t, cs), want) {
		t.Fatalf("reopened draft differs:\n got %#v\nwant %#v", editorParagraphs(t, cs), want)
	}

	click(t, tt, "Save draft")
	tt.Frame()
	if cs.status != composerDraftUnchanged || len(h.provider.DraftUpdates()) != 0 {
		t.Fatalf("an untouched reopened draft must save as unchanged: status=%v updates=%d", cs.status, len(h.provider.DraftUpdates()))
	}

	cs.doc.SetSelection(cs.doc.Text().Len(), cs.doc.Text().Len())
	cs.doc.InsertText("!")
	tt.Frame()
	click(t, tt, "Save draft")
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 && !cs.inFlight }, "edited draft saved")
	update := h.provider.DraftUpdates()[0]
	if got := update.Updated().Body(); !got.IsHTML() || !strings.HasSuffix(got.HTML(), "line!</p></blockquote>") {
		t.Fatalf("updated body = %q, want the edited HTML", got.HTML())
	}
	if update.Source().Version().Value() != "v1" {
		t.Fatalf("update used version %q, want v1", update.Source().Version().Value())
	}
}

func TestFormattedDraftConflictReloadsIntoRichText(t *testing.T) {
	h, tt := newRichHarness(t, "")
	seedDraftMessage(h, "d1", "Plan", domainshared.Some(true))
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		return richServerDraft(t, h, id, "v1", graphWrapped("<p><b>Mine</b></p>")), nil
	}
	h.provider.UpdateServerDraftFn = func(domainmail.DraftUpdate) (domainmail.VersionedServerDraft, error) {
		return domainmail.VersionedServerDraft{}, appmail.ErrDraftChanged
	}
	openDraftFromDrafts(t, h, tt, "Plan")
	click(t, tt, "Edit draft")
	waitMailUntil(t, tt, func() bool { return h.view.composer != nil }, "composer opened")
	cs := h.view.composer
	cs.doc.InsertText("Edited ")
	tt.Frame()
	click(t, tt, "Save draft")
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reload draft") }, "conflict banner")

	h.provider.UpdateServerDraftFn = nil
	h.provider.LoadDraftFn = func(id domainshared.MessageID) (domainmail.VersionedServerDraft, error) {
		return richServerDraft(t, h, id, "v3", graphWrapped("<ul><li><i>Theirs</i></li></ul>")), nil
	}
	click(t, tt, "Reload draft")
	waitMailUntil(t, tt, func() bool { return cs.status == composerDraftReloaded }, "reloaded")
	want := []appmail.RichParagraph{{Block: appmail.RichBullet, Runs: []appmail.RichRun{{Text: "Theirs", Italic: true}}}}
	if !reflect.DeepEqual(editorParagraphs(t, cs), want) || cs.draft.Version().Value() != "v3" {
		t.Fatal("reload must show the server's formatted content at its version")
	}
	cs.doc.InsertText("Merged ")
	tt.Frame()
	click(t, tt, "Save draft")
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 2 && !cs.inFlight }, "save after reload")
	if got := h.provider.DraftUpdates()[1].Source().Version().Value(); got != "v3" {
		t.Fatalf("second update used version %q, want v3", got)
	}
}

// A draft keeps the body the server has while nobody edits it, whatever its
// format. Once edited, it is saved as HTML where the text has formatting and as
// plain text where it has none.
func TestSavingALoadedDraftChoosesTheFormatByWhatIsInIt(t *testing.T) {
	plainBody := func(*testing.T) domainmail.OutgoingBody {
		return domainmail.NewPlainOutgoingBody("Body\n\n  indented\n")
	}
	unformattedHTML := func(t *testing.T) domainmail.OutgoingBody { return richDraftBody(t, "<p>Body</p>") }
	boldHTML := func(t *testing.T) domainmail.OutgoingBody { return richDraftBody(t, "<p><b>Body</b></p>") }
	appendText := func(cs *composerState) {
		cs.doc.SetSelection(cs.doc.Text().Len(), cs.doc.Text().Len())
		cs.doc.InsertText("!")
	}
	for _, tc := range []struct {
		name     string
		body     func(t *testing.T) domainmail.OutgoingBody
		edit     func(cs *composerState)
		updated  bool
		wantHTML bool
		wantText string
	}{
		{"plain draft untouched", plainBody, nil, false, false, ""},
		{"unformatted HTML draft untouched", unformattedHTML, nil, false, false, ""},
		{"formatted HTML draft untouched", boldHTML, nil, false, false, ""},
		{"plain draft edited", plainBody, appendText, true, false, "Body\n\n  indented\n!"},
		{"plain draft formatted", func(*testing.T) domainmail.OutgoingBody { return domainmail.NewPlainOutgoingBody("Body") },
			func(cs *composerState) { cs.doc.SetSelection(0, 4); cs.doc.ToggleBold() }, true, true, "<p><b>Body</b></p>"},
		{"unformatted HTML draft edited", unformattedHTML, appendText, true, false, "Body!"},
		{"formatted HTML draft edited", boldHTML, appendText, true, true, "<p><b>Body!</b></p>"},
		{"formatted HTML draft unformatted", boldHTML,
			func(cs *composerState) { cs.doc.SetSelection(0, 4); cs.doc.ToggleBold() }, true, false, "Body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := newRichHarness(t, "")
			draft := applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("d1"), "v1",
				draftContent(t, []string{"bob@example.test"}, "Plan", "").WithBody(tc.body(t)))
			h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, draft)) })
			tt.Frame()
			cs := h.view.composer
			if tc.edit != nil {
				tc.edit(cs)
				tt.Frame()
			}
			click(t, tt, "Save draft")
			if !tc.updated {
				tt.Frame()
				if cs.status != composerDraftUnchanged || len(h.provider.DraftUpdates()) != 0 {
					t.Fatalf("an untouched draft must save as unchanged: status=%v updates=%d", cs.status, len(h.provider.DraftUpdates()))
				}
				return
			}
			waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 && !cs.inFlight }, "edited draft saved")
			body := h.provider.DraftUpdates()[0].Updated().Body()
			got := body.PlainText()
			if body.IsHTML() {
				got = body.HTML()
			}
			if body.IsHTML() != tc.wantHTML || got != tc.wantText {
				t.Fatalf("saved html=%v body %q, want html=%v %q", body.IsHTML(), got, tc.wantHTML, tc.wantText)
			}
		})
	}
}

func TestRichDraftRefusesWhatItCannotKeep(t *testing.T) {
	task := richtext.NewText("Buy milk").FormatParagraphs(0, 1, func(p *richtext.ParagraphStyle) { p.List = richtext.Tasks })
	colored := richtext.NewText("Red").Format(0, 3, func(a *richtext.Attributes) { a.Color.R, a.Color.A = 255, 255 })
	badLink := richtext.NewText("Run").Format(0, 3, func(a *richtext.Attributes) { a.Link = "http://example.test" })
	for name, tc := range map[string]struct {
		text richtext.Text
		msg  string
	}{
		"checklist": {task, "Drafts can't keep images, checklists, tables, colors or alignment. Remove them to save."},
		"color":     {colored, "Drafts can't keep images, checklists, tables, colors or alignment. Remove them to save."},
		"http link": {badLink, "Links must start with https:// or mailto:."},
	} {
		t.Run(name, func(t *testing.T) {
			h, tt := newRichHarness(t, "")
			openComposer(t, h, tt, "New mail", composerNewMessage)
			cs := openedComposer(t, h, tt)
			cs.doc.SetText(tc.text)
			tt.Frame()
			click(t, tt, "Save draft")
			tt.Frame()
			if !tt.HasText(tc.msg) {
				t.Fatalf("missing %q; texts=%q", tc.msg, tt.Texts())
			}
			if countCalls(h, "CreateServerDraft") != 0 {
				t.Fatal("a draft that would lose content was sent")
			}
		})
	}
}

func TestSendingAFormattedDraftSendsWhatIsShown(t *testing.T) {
	h, tt := newRichHarness(t, "")
	draft := richServerDraft(t, h, applicationtest.MessageID("d1"), "v1", "<p><b>Body</b></p>")
	h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, draft)) })
	tt.Frame()
	cs := h.view.composer
	cs.doc.SetSelection(cs.doc.Text().Len(), cs.doc.Text().Len())
	cs.doc.InsertText(" text")
	tt.Frame()
	var sent domainmail.OutgoingBody
	h.provider.SendSavedDraftFn = func(draft domainmail.VersionedServerDraft) error {
		sent = draft.Content().Body()
		return nil
	}
	click(t, tt, "Send")
	waitMailUntil(t, tt, func() bool { return cs.status == composerAccepted }, "sent")
	if countCalls(h, "UpdateServerDraft") != 1 || countCalls(h, "SendSavedDraft") != 1 {
		t.Fatal("a formatted draft must be saved once, then sent once")
	}
	if !sent.IsHTML() || sent.HTML() != "<p><b>Body text</b></p>" {
		t.Fatalf("sent body = %q, want the edited HTML", sent.HTML())
	}
}

func TestDiscardingAFormattedDraftDiscardsOnce(t *testing.T) {
	h, tt := newRichHarness(t, "")
	draft := richServerDraft(t, h, applicationtest.MessageID("d1"), "v1", "<h1>Title</h1>")
	h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, draft)) })
	tt.Frame()
	click(t, tt, "Discard draft")
	click(t, tt, "Discard draft")
	waitMailUntil(t, tt, func() bool { return h.view.composer.status == composerDraftDiscarded }, "discarded")
	if got := countCalls(h, "DiscardServerDraft"); got != 1 {
		t.Fatalf("discards = %d, want 1", got)
	}
}

// TestDraftEditorTextRoundTrips checks that whatever the editor holds that a
// draft keeps comes back the same through the HTML a server returns.
func TestDraftEditorTextRoundTrips(t *testing.T) {
	rng := rand.New(rand.NewSource(746))
	for i := range 2000 {
		text := randomEditorText(rng)
		first, ok := draftRichParagraphs(text)
		if !ok {
			t.Fatalf("case %d: generated text a draft cannot keep", i)
		}
		body, err := appmail.NewRichDraftBody(first)
		if err != nil {
			t.Fatalf("case %d: NewRichDraftBody: %v", i, err)
		}
		parsed, err := appmail.ParseRichDraftHTML(graphWrapped(body.HTML()))
		if err != nil {
			t.Fatalf("case %d: parse %q: %v", i, body.HTML(), err)
		}
		second, ok := draftRichParagraphs(draftEditorText(parsed))
		if !ok {
			t.Fatalf("case %d: the editor text of a parsed draft cannot be kept", i)
		}
		again, err := appmail.NewRichDraftBody(second)
		if err != nil || again != body {
			t.Fatalf("case %d: round trip changed the draft:\n got %q\nwant %q", i, again.HTML(), body.HTML())
		}
	}
}

func randomEditorText(rng *rand.Rand) richtext.Text {
	pieces := []string{"a", "Zoë", " ", "  ", "&", "<b>", "😀", "\u2028", "x y", "-- "}
	links := []string{"https://example.test/a?b=1&c=2", "mailto:ada@example.test"}
	paragraphs := make([]richtext.Paragraph, 1+rng.Intn(5))
	for i := range paragraphs {
		var st richtext.ParagraphStyle
		switch rng.Intn(5) {
		case 1:
			st.Heading = 1 + rng.Intn(6)
		case 2:
			st.List, st.Indent = richtext.Bullets, rng.Intn(3)
		case 3:
			st.List, st.Indent = richtext.Numbers, rng.Intn(3)
		case 4:
			st.CodeBlock = true
		}
		if rng.Intn(3) == 0 {
			st.Quote, st.QuoteDepth = true, 1+rng.Intn(3)
		}
		var runs []richtext.Run
		for range rng.Intn(4) {
			text := pieces[rng.Intn(len(pieces))]
			var a richtext.Attributes
			switch {
			case st.CodeBlock:
				text = strings.ReplaceAll(text, "\u2028", "\t")
			case rng.Intn(4) == 0 && !strings.Contains(text, "\u2028"):
				a.Code = true
			default:
				if rng.Intn(2) == 0 {
					a.Weight = 700
				}
				a.Italic, a.Underline, a.Strikethrough = rng.Intn(2) == 0, rng.Intn(3) == 0, rng.Intn(4) == 0
				if rng.Intn(4) == 0 {
					a.Link = links[rng.Intn(len(links))]
				}
			}
			runs = append(runs, richtext.Run{Text: text, Attributes: a})
		}
		paragraphs[i] = richtext.Paragraph{Style: st, Runs: runs}
	}
	return richtext.TextOf(paragraphs...)
}

// TestDraftRichParagraphsRefusesWhatADraftWouldLose checks the editor styles a
// draft cannot keep. Each would otherwise be saved without a word, such as a
// centred paragraph saved left-aligned.
func TestDraftRichParagraphsRefusesWhatADraftWouldLose(t *testing.T) {
	t.Parallel()
	paragraph := func(st richtext.ParagraphStyle, a richtext.Attributes) richtext.Text {
		return richtext.TextOf(richtext.Paragraph{Style: st, Runs: []richtext.Run{{Text: "x", Attributes: a}}})
	}
	for name, tc := range map[string]struct {
		text richtext.Text
		keep bool
	}{
		"plain":               {paragraph(richtext.ParagraphStyle{}, richtext.Attributes{}), true},
		"regular weight":      {paragraph(richtext.ParagraphStyle{}, richtext.Attributes{Weight: 400}), true},
		"bold":                {paragraph(richtext.ParagraphStyle{}, richtext.Attributes{Weight: 700}), true},
		"semibold":            {paragraph(richtext.ParagraphStyle{}, richtext.Attributes{Weight: 600}), false},
		"black":               {paragraph(richtext.ParagraphStyle{}, richtext.Attributes{Weight: 900}), false},
		"centred":             {paragraph(richtext.ParagraphStyle{Align: richtext.AlignCenter}, richtext.Attributes{}), false},
		"heading in a list":   {paragraph(richtext.ParagraphStyle{List: richtext.Bullets, Heading: 1}, richtext.Attributes{}), false},
		"code in a list":      {paragraph(richtext.ParagraphStyle{List: richtext.Numbers, CodeBlock: true}, richtext.Attributes{}), false},
		"code heading":        {paragraph(richtext.ParagraphStyle{CodeBlock: true, Heading: 2}, richtext.Attributes{}), false},
		"indent outside list": {paragraph(richtext.ParagraphStyle{Indent: 1}, richtext.Attributes{}), false},
		"indented list item":  {paragraph(richtext.ParagraphStyle{List: richtext.Bullets, Indent: 1}, richtext.Attributes{}), true},
		"table row":           {paragraph(richtext.ParagraphStyle{Row: richtext.BodyRow}, richtext.Attributes{}), false},
	} {
		if _, ok := draftRichParagraphs(tc.text); ok != tc.keep {
			t.Errorf("%s: kept = %v, want %v", name, ok, tc.keep)
		}
	}
}
