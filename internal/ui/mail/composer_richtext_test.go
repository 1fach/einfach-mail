package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"einfach-mail/internal/application/applicationtest"
	appmail "einfach-mail/internal/application/mail"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

func richCapabilities(excluded ...domainaccount.MailAction) domainaccount.Capabilities {
	var actions []domainaccount.MailAction
next:
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		for _, e := range excluded {
			if a == e {
				continue next
			}
		}
		actions = append(actions, a)
	}
	extra := []domainaccount.MailAction{
		domainaccount.MailActionSaveDraft, domainaccount.MailActionSendAttachments, domainaccount.MailActionSendHTML,
	}
next2:
	for _, a := range extra {
		for _, e := range excluded {
			if a == e {
				continue next2
			}
		}
		actions = append(actions, a)
	}
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}

func newRichHarness(t *testing.T, signature string, excluded ...domainaccount.MailAction) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	return newSeededRichHarness(t, signature, nil, excluded...)
}

// newSeededRichHarness runs seed before the view loads, so the view finds what
// seed stored.
func newSeededRichHarness(t *testing.T, signature string, seed func(*mailTestHarness), excluded ...domainaccount.MailAction) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	h := newMailTestHarness(t, richCapabilities(excluded...))
	if seed != nil {
		seed(h)
	}
	if signature != "" {
		h.cache.SeedSignature(applicationtest.Must(domainmail.ParseSignature(signature)))
	}
	h.restartView(h.workflow)
	msg := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello")))
	tt := newTester(t, h.renderShell, 1280, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded }, "signature loaded")
	if err := tt.Click("Alice <alice@example.test>. Original Topic"); err != nil {
		t.Fatalf("select message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Reply all") }, "reader ready")
	return h, tt
}

func switchToRich(t *testing.T, h *mailTestHarness, tt *ui.Tester) *composerState {
	t.Helper()
	if err := tt.Click("Rich text"); err != nil {
		t.Fatalf("choose Rich text: %v", err)
	}
	tt.Frame()
	cs := h.view.composer
	if cs == nil || !cs.richMode || cs.richDoc == nil {
		t.Fatal("choosing Rich text did not enter rich mode")
	}
	return cs
}

func TestFormatSwitcherFollowsTheSendHTMLCapability(t *testing.T) {
	for _, tc := range composerModes {
		t.Run(tc.name+" with SendHTML", func(t *testing.T) {
			h, tt := newRichHarness(t, "")
			openComposer(t, h, tt, tc.open, tc.mode)
			if !tt.HasText("Plain text") || !tt.HasText("Rich text") {
				t.Fatalf("format switcher missing; texts=%q", tt.Texts())
			}
			if h.view.composer.richMode {
				t.Fatal("a composer must open in Plain text mode")
			}
			if !tt.HasText(strings.TrimPrefix(plainBodyLabelOf(tc.mode), "")) {
				t.Errorf("plain-text body field missing for %s", tc.name)
			}
		})
		t.Run(tc.name+" without SendHTML", func(t *testing.T) {
			h, tt := newRichHarness(t, "", domainaccount.MailActionSendHTML)
			openComposer(t, h, tt, tc.open, tc.mode)
			if tt.HasText("Rich text") || tt.HasText("Message format") {
				t.Fatalf("format switcher shown without SendHTML; texts=%q", tt.Texts())
			}
		})
	}
}

func plainBodyLabelOf(mode composerMode) string {
	label, _ := composerBodyLabels(mode)
	return label
}

func TestBoundDraftOpensInItsOwnFormat(t *testing.T) {
	h, tt := newRichHarness(t, "")
	plain := applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("draft-1"), "v1",
		draftContent(t, []string{"bob@example.test"}, "Plan", "Draft body"))
	h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, plain)) })
	tt.Frame()
	cs := h.view.composer
	if cs == nil || !cs.bound || cs.richMode || !tt.HasText("Rich text") {
		t.Fatalf("a plain draft must open in Plain text with the switcher; texts=%q", tt.Texts())
	}
	h.view.commit(h.view.closeComposer)

	formatted := applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("draft-2"), "v1",
		draftContent(t, []string{"bob@example.test"}, "Plan", "").WithBody(richDraftBody(t, "<p><b>Bold</b> body</p>")))
	h.view.commit(func() { h.view.openBoundComposer(loadedFor(t, formatted)) })
	tt.Frame()
	cs = h.view.composer
	if cs == nil || !cs.richMode || cs.formatChoice.Peek() != formatRich {
		t.Fatal("a formatted draft must open in Rich text")
	}
	if got := cs.richDoc.Text().PlainText(); got != "Bold body" || !cs.richDoc.Text().AttributesAt(0).Bold() {
		t.Fatalf("rich editor holds %q, want the draft's bold text", got)
	}
}

func TestEnteringRichTextKeepsTheTypedBody(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	h.view.composer.body.Set("Typed text")
	cs := switchToRich(t, h, tt)
	if got := cs.richDoc.Text().PlainText(); got != "Typed text" {
		t.Fatalf("document text = %q, want the plain body", got)
	}
	if hasRichFormatting(cs.richDoc.Text()) {
		t.Fatal("a plain body became formatted")
	}
}

func TestToolbarFormatsTheSelection(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.richDoc.SetText(richtext.NewText("Hello world"))
	cs.richDoc.SetSelection(0, 5)
	tt.Frame()

	for _, label := range []string{"Bold", "Italic", "Underline", "Strikethrough", "Code", "Bulleted list", "Numbered list", "Quote", "Link"} {
		if !tt.HasText(label) {
			t.Errorf("toolbar lacks %q", label)
		}
	}

	attrs := func() richtext.Attributes { return cs.richDoc.Text().AttributesAt(0) }
	for _, step := range []struct {
		button string
		on     func() bool
	}{
		{"Bold", func() bool { return attrs().Bold() }},
		{"Italic", func() bool { return attrs().Italic }},
		{"Underline", func() bool { return attrs().Underline }},
		{"Strikethrough", func() bool { return attrs().Strikethrough }},
		{"Code", func() bool { return attrs().Code }},
	} {
		if err := tt.Click(step.button); err != nil {
			t.Fatalf("click %s: %v", step.button, err)
		}
		tt.Frame()
		if !step.on() {
			t.Errorf("%s did not format the selection", step.button)
		}
		if err := tt.Click(step.button); err != nil {
			t.Fatalf("click %s again: %v", step.button, err)
		}
		tt.Frame()
		if step.on() {
			t.Errorf("%s did not toggle off", step.button)
		}
	}

	for _, step := range []struct {
		button string
		on     func(richtext.ParagraphStyle) bool
	}{
		{"Bulleted list", func(s richtext.ParagraphStyle) bool { return s.List == richtext.Bullets }},
		{"Numbered list", func(s richtext.ParagraphStyle) bool { return s.List == richtext.Numbers }},
		{"Quote", func(s richtext.ParagraphStyle) bool { return s.Quote }},
	} {
		if err := tt.Click(step.button); err != nil {
			t.Fatalf("click %s: %v", step.button, err)
		}
		tt.Frame()
		if !step.on(cs.richDoc.Text().ParagraphStyleAt(0)) {
			t.Errorf("%s did not style the paragraph", step.button)
		}
		if err := tt.Click(step.button); err != nil {
			t.Fatalf("click %s again: %v", step.button, err)
		}
		tt.Frame()
		if step.on(cs.richDoc.Text().ParagraphStyleAt(0)) {
			t.Errorf("%s did not toggle off", step.button)
		}
	}
}

func TestLinkRowAcceptsOnlyHTTPSAndMailto(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.richDoc.SetText(richtext.NewText("Hello world"))
	cs.richDoc.SetSelection(0, 5)
	tt.Frame()

	if err := tt.Click("Link"); err != nil {
		t.Fatalf("open the link row: %v", err)
	}
	tt.Frame()
	if !cs.linkOpen {
		t.Fatal("Link did not open the link row")
	}
	for _, rejected := range []string{"javascript:alert(1)", "http://example.test", "data:text/html,x", "https://user:pass@example.test", "", "example.test"} {
		cs.linkURL.Set(rejected)
		if err := tt.Click("Apply"); err != nil {
			t.Fatalf("Apply %q: %v", rejected, err)
		}
		tt.Frame()
		if cs.linkErr == "" || !tt.HasText(cs.linkErr) {
			t.Errorf("%q was not refused with a visible error; texts=%q", rejected, tt.Texts())
		}
		if cs.richDoc.Text().AttributesAt(0).Link != "" {
			t.Fatalf("%q was linked", rejected)
		}
		if !cs.linkOpen {
			t.Fatalf("the link row closed after refusing %q", rejected)
		}
	}

	cs.linkURL.Set("https://example.test/path")
	if err := tt.Click("Apply"); err != nil {
		t.Fatalf("Apply https: %v", err)
	}
	tt.Frame()
	if got := cs.richDoc.Text().AttributesAt(0).Link; got != "https://example.test/path" {
		t.Fatalf("link = %q, want the https address", got)
	}
	if cs.linkOpen || cs.linkErr != "" {
		t.Fatal("a valid link left the row open or an error showing")
	}

	if err := tt.Click("Link"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if cs.linkURL.Peek() != "https://example.test/path" {
		t.Fatalf("the row shows %q, want the link under the selection", cs.linkURL.Peek())
	}
	if err := tt.Click("Remove"); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	tt.Frame()
	if cs.richDoc.Text().AttributesAt(0).Link != "" {
		t.Fatal("Remove kept the link")
	}

	cs.richDoc.SetSelection(0, 5)
	cs.linkURL.Set("mailto:alice@example.test")
	h.view.commit(func() { cs.linkOpen = true })
	tt.Frame()
	if err := tt.Click("Apply"); err != nil {
		t.Fatal(err)
	}
	if got := cs.richDoc.Text().AttributesAt(0).Link; got != "mailto:alice@example.test" {
		t.Fatalf("mailto link = %q", got)
	}
}

func TestLeavingRichTextAsksBeforeDroppingFormatting(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.richDoc.SetText(richtext.NewText("Hello world"))
	cs.richDoc.SetSelection(0, 5)
	cs.richDoc.ToggleBold()
	tt.Frame()

	if err := tt.Click("Plain text"); err != nil {
		t.Fatalf("choose Plain text: %v", err)
	}
	tt.Frame()
	if !cs.confirmPlain || !cs.richMode || cs.formatChoice.Peek() != formatRich {
		t.Fatalf("a formatted message left Rich text without asking: confirm=%v rich=%v choice=%d", cs.confirmPlain, cs.richMode, cs.formatChoice.Peek())
	}
	for _, want := range []string{"Switch to plain text?", "Formatting and links will be removed from this message.", "Keep rich text", "Switch to plain text"} {
		if !tt.HasText(want) {
			t.Errorf("confirmation lacks %q; texts=%q", want, tt.Texts())
		}
	}

	if err := tt.Click("Keep rich text"); err != nil {
		t.Fatalf("Keep rich text: %v", err)
	}
	tt.Frame()
	if !cs.richMode || cs.confirmPlain || !hasRichFormatting(cs.richDoc.Text()) {
		t.Fatal("Keep rich text lost the formatting")
	}

	if err := tt.Click("Plain text"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("Switch to plain text"); err != nil {
		t.Fatalf("confirm: %v", err)
	}
	tt.Frame()
	if cs.richMode || cs.richDoc != nil || cs.formatChoice.Peek() != formatPlain {
		t.Fatal("confirming did not leave rich mode")
	}
	if cs.body.Peek() != "Hello world" {
		t.Fatalf("plain body = %q, want the text without formatting", cs.body.Peek())
	}
}

func TestLeavingUnformattedRichTextSwitchesDirectly(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.richDoc.SetText(richtext.NewText("Just text\nTwo lines"))
	tt.Frame()
	if err := tt.Click("Plain text"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if cs.confirmPlain || cs.richMode {
		t.Fatalf("an unformatted message asked or stayed rich: confirm=%v rich=%v", cs.confirmPlain, cs.richMode)
	}
	if cs.body.Peek() != "Just text\nTwo lines" {
		t.Fatalf("plain body = %q", cs.body.Peek())
	}
}

func TestHasRichFormatting(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	plain := richtext.NewText("one\ntwo")
	bold := plain.Format(0, 3, func(a *richtext.Attributes) { a.Weight = 700 })
	linked := plain.Format(0, 3, func(a *richtext.Attributes) { a.Link = "https://example.test" })
	heading := plain.FormatParagraphs(0, 1, func(p *richtext.ParagraphStyle) { p.Heading = 1 })
	list := plain.FormatParagraphs(0, 1, func(p *richtext.ParagraphStyle) { p.List = richtext.Bullets })
	for name, tc := range map[string]struct {
		text richtext.Text
		want bool
	}{
		"plain": {plain, false}, "empty": {richtext.NewText(""), false},
		"bold": {bold, true}, "link": {linked, true}, "heading": {heading, true}, "list": {list, true},
	} {
		if got := hasRichFormatting(tc.text); got != tc.want {
			t.Errorf("%s: hasRichFormatting = %v, want %v", name, got, tc.want)
		}
	}
	if got := cleanRichPlainText(richtext.NewText("a\uFFFCb")); got != "ab" {
		t.Errorf("cleanRichPlainText = %q", got)
	}
}

func TestSaveDraftInRichTextSavesHTML(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	if !h.view.canSaveDraft() || tt.HasText(draftNote(false, true)) {
		t.Fatalf("Save draft must be available in Rich text; texts=%q", tt.Texts())
	}
	cs.richDoc.SetText(richtext.NewText("Hello"))
	cs.richDoc.SetSelection(0, 5)
	cs.richDoc.ToggleBold()
	h.view.commit(h.view.saveDraft)
	waitMailUntil(t, tt, func() bool { return cs.bound && !cs.inFlight }, "draft created")
	created := h.provider.CreatedDrafts()
	if len(created) != 1 || !created[0].Body().IsHTML() || created[0].Body().HTML() != "<p><b>Hello</b></p>" {
		t.Fatalf("created drafts = %d, want one with the bold HTML", len(created))
	}
}

func TestRichTextDraftWithoutSendHTMLIsNotSaved(t *testing.T) {
	h, tt := newRichHarness(t, "", domainaccount.MailActionSendHTML)
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	// Rich text cannot be chosen here. A composer already in it is held back.
	h.view.commit(func() { cs.showRichText(richtext.NewText("Hello")) })
	tt.Frame()
	if h.view.canSaveDraft() || !tt.HasText(draftNote(false, true)) {
		t.Fatalf("Save draft must wait for Plain text; texts=%q", tt.Texts())
	}
	h.view.commit(h.view.saveDraft)
	if countCalls(h, "CreateServerDraft") != 0 || cs.inFlight {
		t.Fatal("saveDraft ran in Rich text without SendHTML")
	}
}

func TestOnlyARichForwardSaysTheOriginalIsPlainText(t *testing.T) {
	const note = "The forwarded message is added as plain text."
	for _, tc := range composerModes {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := newRichHarness(t, "")
			openComposer(t, h, tt, tc.open, tc.mode)
			if tt.HasText(note) {
				t.Error("the note shows in Plain text mode")
			}
			switchToRich(t, h, tt)
			if got, want := tt.HasText(note), tc.mode == composerForward; got != want {
				t.Errorf("note shown = %v, want %v", got, want)
			}
		})
	}
}

func TestRichSendsSanitizedHTMLInEveryMode(t *testing.T) {
	for _, tc := range composerModes {
		t.Run(tc.name, func(t *testing.T) {
			h, tt := newRichHarness(t, "")
			openComposer(t, h, tt, tc.open, tc.mode)
			switch tc.mode {
			case composerNewMessage:
				h.view.composer.to.Set("bob@example.test")
				h.view.composer.subject.Set("Rich")
			case composerForward:
				h.view.composer.to.Set("bob@example.test")
			}
			cs := switchToRich(t, h, tt)
			cs.richDoc.SetText(richtext.NewText("Hello world"))
			cs.richDoc.SetSelection(0, 5)
			cs.richDoc.ToggleBold()
			cs.richDoc.SetSelection(6, 11)
			cs.richDoc.SetLink("https://example.test/page")
			tt.Frame()

			h.view.commit(h.view.submitComposer)
			waitMailUntil(t, tt, func() bool { return cs.status == composerAccepted }, "rich send accepted")
			bodies := h.provider.SentOutgoingBodies()
			if len(bodies) != 1 {
				t.Fatalf("provider received %d bodies, want 1", len(bodies))
			}
			body := bodies[0]
			if !body.IsHTML() {
				t.Fatal("a rich text send reached the provider as plain text")
			}
			if !strings.Contains(body.HTML(), "Hello") || !strings.Contains(body.HTML(), `href="https://example.test/page"`) {
				t.Errorf("html = %q, want bold text and the link", body.HTML())
			}
			if !strings.Contains(body.HTML(), "<b>Hello</b>") && !strings.Contains(body.HTML(), "<strong>Hello</strong>") {
				t.Errorf("html = %q lost the bold run", body.HTML())
			}
			for _, forbidden := range []string{"<meta", "style=", "<span", "<script", "<img"} {
				if strings.Contains(body.HTML(), forbidden) {
					t.Errorf("html contains %q: %q", forbidden, body.HTML())
				}
			}
			if !strings.Contains(body.PlainText(), "Hello world") {
				t.Errorf("plain companion = %q", body.PlainText())
			}
			if _, found := h.cache.Pending(); found {
				t.Error("an accepted rich send kept its marker")
			}
		})
	}
}

func TestPlainSendStaysPlainWhenRichIsAvailable(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.to.Set("bob@example.test")
	cs.subject.Set("Plain")
	cs.body.Set("Just text <b>literal</b>")
	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool { return cs.status == composerAccepted }, "plain send accepted")
	bodies := h.provider.SentOutgoingBodies()
	if len(bodies) != 1 || bodies[0].IsHTML() || bodies[0].PlainText() != "Just text <b>literal</b>" {
		t.Fatalf("bodies = %v, want one unchanged plain-text body", bodies)
	}
}

func TestRichSendWithAttachments(t *testing.T) {
	h, tt := newRichHarness(t, "")
	files := newFakeUIAttachmentFiles()
	files.picked = []SelectedLocalFile{{Path: "/tmp/doc.txt", Name: "doc.txt", ContentType: "text/plain", Size: 12}}
	files.readFiles["/tmp/doc.txt"] = applicationtest.Must(domainmail.NewOutgoingAttachment("doc.txt", "text/plain", []byte("hello world!")))
	h.view.opts.AttachmentFiles = files
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.to.Set("bob@example.test")
	cs.subject.Set("Files")
	cs.richDoc.SetText(richtext.NewText("See attached"))
	cs.richDoc.SetSelection(0, 3)
	cs.richDoc.ToggleItalic()
	h.view.commit(h.view.pickComposerAttachments)
	waitMailUntil(t, tt, func() bool { return len(cs.attachments) == 1 && !cs.attachPicking }, "file attached")
	tt.Frame()

	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool { return cs.status == composerAccepted }, "send with attachment accepted")
	sent := h.provider.SentAttachments()
	bodies := h.provider.SentOutgoingBodies()
	if len(sent) != 1 || len(sent[0]) != 1 || sent[0][0].Name() != "doc.txt" {
		t.Fatalf("sent attachments = %+v", sent)
	}
	if len(bodies) != 1 || !bodies[0].IsHTML() || !strings.Contains(bodies[0].HTML(), "<i>See</i>") && !strings.Contains(bodies[0].HTML(), "<em>See</em>") {
		t.Fatalf("bodies = %v, want the italic HTML body", bodies)
	}
}

func TestRichSendTooLargeIsRefusedBeforeAnyMarker(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.to.Set("bob@example.test")
	cs.subject.Set("Big")
	// Each "&" is escaped to "&amp;" when sanitized, so this grows past the bound.
	cs.richDoc.SetText(richtext.NewText(strings.Repeat("&", 500_000)))
	// No frame is drawn: laying out half a million characters is slow and not under test.
	h.view.commit(h.view.submitComposer)
	if cs.status != composerInvalidDraft || !strings.Contains(cs.validationErr, "too large") {
		t.Fatalf("status = %v, validation = %q, want a too-large refusal", cs.status, cs.validationErr)
	}
	if countCalls(h, "SendMail") != 0 || h.cache.Count("StagePendingSend") != 0 {
		t.Fatal("a too-large rich message reached the provider or staged a marker")
	}
}

func TestRichSendNeedsSendHTMLAtTheWorkflow(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.to.Set("bob@example.test")
	cs.subject.Set("Rich")
	cs.richDoc.SetText(richtext.NewText("Hello"))
	h.provider.Capabilities = richCapabilities(domainaccount.MailActionSendHTML).Mail()
	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool { return cs.status != composerSending }, "send settled")
	if cs.status == composerAccepted || countCalls(h, "SendMail") != 0 {
		t.Fatalf("an HTML send went out without SendHTML: status=%v", cs.status)
	}
	if _, found := h.cache.Pending(); found {
		t.Fatal("a refused HTML send staged a marker")
	}
}

func TestRichSignatureKeepsTheCaretAboveIt(t *testing.T) {
	h, tt := newRichHarness(t, syntheticSignatureText)
	openComposer(t, h, tt, "New mail", composerNewMessage)
	if h.view.composer.body.Peek() != wantSignedBody {
		t.Fatalf("body = %q, want the signature", h.view.composer.body.Peek())
	}
	cs := switchToRich(t, h, tt)
	if got := cs.richDoc.Text().PlainText(); got != wantSignedBody {
		t.Fatalf("document = %q, want the signed body", got)
	}
	if anchor, caret := cs.richDoc.Selection(); anchor != 0 || caret != 0 {
		t.Fatalf("selection = (%d, %d), want the caret above the signature", anchor, caret)
	}
	cs.richDoc.InsertText("Hi")
	if got := cs.richDoc.Text().PlainText(); got != "Hi"+wantSignedBody {
		t.Fatalf("typed text = %q, want it above the signature", got)
	}
	if strings.Count(cs.richDoc.Text().PlainText(), "-- \n") != 1 {
		t.Fatal("the signature was inserted twice")
	}
}

func TestLateSignatureFillsAnEmptyRichDocumentOnce(t *testing.T) {
	h, tt := newRichHarness(t, syntheticSignatureText)
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	// Reset to a composer opened before the signature finished loading.
	cs.body.Set("")
	cs.signedBody = ""
	h.view.commit(func() { h.view.signatureLoaded = false })
	cs = switchToRich(t, h, tt)
	if cs.richDoc.Text().Len() != 0 {
		t.Fatal("the document must start empty")
	}

	h.view.commit(func() { h.view.signatureLoaded = true })
	h.view.commit(func() { h.view.settleSignature(cs) })
	if got := cs.richDoc.Text().PlainText(); got != wantSignedBody {
		t.Fatalf("document = %q, want the signature once it loads", got)
	}
	if anchor, caret := cs.richDoc.Selection(); anchor != 0 || caret != 0 {
		t.Fatalf("selection = (%d, %d), want the caret above the signature", anchor, caret)
	}
	h.view.commit(func() { h.view.settleSignature(cs) })
	if strings.Count(cs.richDoc.Text().PlainText(), "-- \n") != 1 {
		t.Fatal("the signature was added twice")
	}

	cs.richDoc.SetText(richtext.NewText("mine"))
	h.view.commit(func() { h.view.settleSignature(cs) })
	if got := cs.richDoc.Text().PlainText(); got != "mine" {
		t.Fatalf("document = %q, a late signature overwrote typed text", got)
	}
}

func TestRichSendKeepsTheMarkerRules(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.to.Set("bob@example.test")
	cs.subject.Set("Rich")
	cs.richDoc.SetText(richtext.NewText("Hello"))
	h.provider.SendFn = func() error { return appmail.ErrSendOutcomeUnknown }
	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool { return cs.status == composerOutcomeUnknown }, "unknown outcome")
	if _, found := h.cache.Pending(); !found {
		t.Fatal("an uncertain rich send lost its marker")
	}
	if h.view.canComposerSend() {
		t.Fatal("a second send is possible while the marker exists")
	}
	if countCalls(h, "SendMail") != 1 {
		t.Fatalf("SendMail calls = %d, want 1", countCalls(h, "SendMail"))
	}
}

var richControlNames = []string{
	"Plain text", "Rich text", "Bold", "Italic", "Underline", "Strikethrough", "Code",
	"Bulleted list", "Numbered list", "Quote", "Link", "Link address", "Apply", "Remove",
}

func requireRichControls(t *testing.T, tt *ui.Tester, disabled bool) {
	t.Helper()
	tt.Frame()
	for _, name := range richControlNames {
		found := false
		for _, info := range tt.AccessAll() {
			if info.Name != name || info.Offscreen {
				continue
			}
			switch info.Role {
			case ui.RoleButton, ui.RoleToggleButton, ui.RoleRadio, ui.RoleTextField:
				found = true
				if info.Disabled != disabled {
					t.Errorf("%q disabled = %v, want %v", name, info.Disabled, disabled)
				}
			}
		}
		if !found {
			t.Errorf("rich control %q is not shown", name)
		}
	}
	editor, ok := tt.AccessByRole(ui.RoleTextField, "Rich text message")
	if !ok {
		t.Fatal("the rich text editor is not shown")
	}
	if editor.ReadOnly != disabled {
		t.Errorf("rich editor read-only = %v, want %v", editor.ReadOnly, disabled)
	}
}

func openRichLinkRowOnALink(t *testing.T, h *mailTestHarness, tt *ui.Tester, cs *composerState) {
	t.Helper()
	cs.richDoc.SetText(richtext.NewText("Hello world"))
	cs.richDoc.SetSelection(0, 5)
	cs.richDoc.SetLink("https://example.test/page")
	h.view.commit(cs.openRichLink)
	tt.Frame()
	if !cs.linkOpen || cs.linkURL.Peek() == "" {
		t.Fatal("the link row did not open on the link")
	}
}

func TestRichControlsGoInertWhileTheMessageIsSending(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	openRichLinkRowOnALink(t, h, tt, cs)
	requireRichControls(t, tt, false)

	h.view.commit(func() { cs.inFlight = true })
	requireRichControls(t, tt, true)
	requireRichEditorRefusesInput(t, h, tt, cs)

	h.view.commit(func() { cs.inFlight = false })
	openRichLinkRowOnALink(t, h, tt, cs)
	requireRichControls(t, tt, false)
}

func TestRichControlsGoInertWhileASendIsUnresolved(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.to.Set("bob@example.test")
	cs.subject.Set("Rich")
	openRichLinkRowOnALink(t, h, tt, cs)
	h.provider.SendFn = func() error { return appmail.ErrSendOutcomeUnknown }
	h.view.commit(h.view.submitComposer)
	waitMailUntil(t, tt, func() bool { return cs.status == composerOutcomeUnknown && h.view.pendingSend != nil }, "unresolved send")
	h.view.commit(cs.openRichLink)
	cs.linkURL.Set("https://example.test/page")
	requireRichControls(t, tt, true)
	requireRichEditorRefusesInput(t, h, tt, cs)
}

func requireRichEditorRefusesInput(t *testing.T, h *mailTestHarness, tt *ui.Tester, cs *composerState) {
	t.Helper()
	h.view.commit(cs.closeRichLink)
	before := cs.richDoc.Text().PlainText()
	if err := tt.Click("Rich text message"); err != nil {
		t.Fatalf("focus the editor: %v", err)
	}
	cs.richDoc.SetSelection(0, 0)
	tt.Type("typed")
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if got := cs.richDoc.Text().PlainText(); got != before {
		t.Errorf("a read-only editor changed its text: %q, want %q", got, before)
	}
	if cs.linkOpen {
		t.Error("the link shortcut opened the link row of a read-only editor")
	}
}

func TestRichEditorTakesInputAndTheLinkShortcutWhenEnabled(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	if err := tt.Click("Rich text message"); err != nil {
		t.Fatalf("focus the editor: %v", err)
	}
	tt.Type("typed")
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Frame()
	if got := cs.richDoc.Text().PlainText(); got != "typed" {
		t.Errorf("document = %q, want the typed text", got)
	}
	if !cs.linkOpen {
		t.Error("the link shortcut did not open the link row of an enabled editor")
	}
}

func TestClickingALinkWhileComposingOpensNothing(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	const link = "https://example.test/page"
	cs.richDoc.SetText(richtext.NewText("site"))
	cs.richDoc.SetSelection(0, 4)
	cs.richDoc.SetLink(link)
	tt.Frame()

	cs.richDoc.SetSelection(0, 0)
	tt.Frame()
	start, ok := cs.richDoc.CaretRect()
	if !ok {
		t.Fatal("the caret is not in view")
	}
	cs.richDoc.SetSelection(4, 4)
	tt.Frame()
	end, ok := cs.richDoc.CaretRect()
	if !ok {
		t.Fatal("the caret is not in view")
	}
	// The caret rectangles are relative to the editor, which sits in the composer.
	editor, ok := tt.AccessByRole(ui.RoleTextField, "Rich text message")
	if !ok {
		t.Fatal("the rich text editor is not shown")
	}
	x := editor.Bounds.X + (start.X+end.X)/2
	y := editor.Bounds.Y + start.Y + start.H/2
	tt.MoveTo(ui.Point{X: x, Y: y})
	if tt.Cursor() != style.CursorPointer {
		t.Fatalf("the pointer over the link is %v, want the link pointer; the click would miss", tt.Cursor())
	}
	tt.ClickAt(ui.Point{X: x, Y: y})
	tt.Frame()
	if cs.richDoc.Text().AttributesAt(0).Link != link {
		t.Fatal("the click removed the link under test")
	}
	if opened := tt.OpenedURLs(); len(opened) != 0 {
		t.Fatalf("clicking a link in the composer opened %q", opened)
	}
}

// The message edited after its unknown save keeps the editor's text when Check
// Drafts binds it, and the next save carries the edits.
func TestCheckDraftsKeepsRichTextForTheFoundDraft(t *testing.T) {
	h, tt := newSeededRichHarness(t, "", func(h *mailTestHarness) {
		h.provider.CreateServerDraftFn = func(domainmail.DraftOperationID, domainmail.DraftContent) (domainmail.VersionedServerDraft, error) {
			return domainmail.VersionedServerDraft{}, appmail.ErrDraftSaveOutcomeUnknown
		}
	})
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.to.Set("bob@example.test")
	cs.subject.Set("Plan")
	cs.body.Set("stale plain body")
	switchToRich(t, h, tt)
	cs.richDoc.SetText(richtext.NewText("Typed in rich text"))
	tt.Frame()
	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil && !cs.inFlight }, "creation marker shown")

	cs.richDoc.SetText(richtext.NewText("Edited in rich text"))
	cs.richDoc.SetSelection(0, 6)
	cs.richDoc.ToggleBold()
	tt.Frame()

	h.provider.RecoverDraftFn = func(domainmail.DraftOperationID) (domainmail.VersionedServerDraft, error) {
		return applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("found"), "v1",
			draftContent(t, []string{"bob@example.test"}, "Plan", "server copy")), nil
	}
	if err := tt.Click("Check Drafts"); err != nil {
		t.Fatalf("check drafts: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft == nil && cs.bound }, "found draft bound")
	tt.Frame()

	if !cs.richMode || cs.richDoc.Text().PlainText() != "Edited in rich text" {
		t.Fatal("binding the found draft must keep the rich editor and its text")
	}

	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 }, "update of the found draft")
	if got := h.provider.DraftUpdates()[0].Updated().Body(); !got.IsHTML() || got.HTML() != "<p><b>Edited</b> in rich text</p>" {
		t.Fatalf("saved body = %q, want the HTML typed in rich mode", got.HTML())
	}
}

func TestFillFromDraftLeavesRichMode(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.richDoc.SetText(richtext.NewText("rich text before the reload"))
	h.view.commit(func() {
		cs.fillFromDraft(loadedFor(t, applicationtest.ServerDraft(h.accountID, applicationtest.MessageID("d1"), "v1", draftContent(t, []string{"bob@example.test"}, "Plan", "Reloaded body"))))
	})
	if cs.richMode || cs.richDoc != nil || cs.formatChoice.Peek() != formatPlain {
		t.Fatalf("a reloaded draft kept the rich editor: rich=%v doc=%v choice=%d", cs.richMode, cs.richDoc != nil, cs.formatChoice.Peek())
	}
	if cs.body.Peek() != "Reloaded body" || cs.subject.Peek() != "Plan" {
		t.Fatalf("composer = body %q subject %q, want the reloaded draft", cs.body.Peek(), cs.subject.Peek())
	}
}
