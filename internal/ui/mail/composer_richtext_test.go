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

// richCapabilities is a Graph-like account that sends HTML and saves drafts.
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

// newRichHarness opens the seeded message of a harness with a signature and
// returns it with its tester.
func newRichHarness(t *testing.T, signature string, excluded ...domainaccount.MailAction) (*mailTestHarness, *ui.Tester) {
	t.Helper()
	return newSeededRichHarness(t, signature, nil, excluded...)
}

// newSeededRichHarness is newRichHarness with seed run on the harness before
// the view loads, so the view finds what seed stored.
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

// switchToRich picks Rich text in the open composer.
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
	_, label, _ := composerBodyLabels(mode)
	return label
}

func TestBoundDraftStaysPlainTextWithoutASwitcher(t *testing.T) {
	h, tt := newRichHarness(t, "")
	content := draftContent(t, []string{"bob@example.test"}, "Plan", "Draft body")
	draft := applicationtest.Must(domainmail.NewVersionedServerDraft(
		h.accountID, applicationtest.MessageID("draft-1"), applicationtest.Must(domainmail.NewDraftVersion("v1")), content))
	h.view.commit(func() { h.view.openBoundComposer(draft) })
	tt.Frame()
	if h.view.composer == nil || !h.view.composer.bound {
		t.Fatal("bound composer did not open")
	}
	if tt.HasText("Rich text") || h.view.composer.richMode {
		t.Fatalf("a bound server draft offered Rich text; texts=%q", tt.Texts())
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

func TestSaveDraftIsOnlyForPlainText(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	if !h.view.canSaveDraft() || tt.HasText(plainDraftNote) {
		t.Fatal("Save draft must be available in Plain text mode")
	}
	cs := switchToRich(t, h, tt)
	if h.view.canSaveDraft() {
		t.Fatal("Save draft must be disabled in Rich text mode")
	}
	if !tt.HasText("Save draft") || !tt.HasText(plainDraftNote) {
		t.Fatalf("Save draft or its caption is missing in Rich text mode; texts=%q", tt.Texts())
	}
	before := countCalls(h, "CreateServerDraft")
	h.view.commit(h.view.saveDraft)
	if countCalls(h, "CreateServerDraft") != before || cs.inFlight {
		t.Fatal("saveDraft ran in Rich text mode")
	}
	if err := tt.Click("Plain text"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !h.view.canSaveDraft() {
		t.Fatal("Save draft did not return in Plain text mode")
	}
}

func TestRichDisclaimerExplainsSanitizedHTML(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	switchToRich(t, h, tt)
	for _, want := range []string{"sanitized HTML", "no images or other remote content", "https or mailto"} {
		if !hasTextContaining(tt, want) {
			t.Errorf("rich disclaimer lacks %q; texts=%q", want, tt.Texts())
		}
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
	// The provider drops HTML after the composer offered it.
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

	// Text the user already typed is never overwritten.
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

// richControlNames are the controls that must go inert together with the body:
// the format switcher, the toolbar and the link row.
var richControlNames = []string{
	"Plain text", "Rich text", "Bold", "Italic", "Underline", "Strikethrough", "Code",
	"Bulleted list", "Numbered list", "Quote", "Link", "Link address", "Apply", "Remove",
}

// requireRichControls checks every rich control is shown, and is disabled or
// enabled as want says, and that the editor is read-only exactly when disabled.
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

// openRichLinkRowOnALink leaves the link row open on linked text, so Apply and
// Remove are both shown.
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

// requireRichEditorRefusesInput types into the editor and presses the link
// shortcut. A read-only editor keeps its document and opens no link row.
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

func TestCheckDraftsLeavesRichModeForTheFoundDraft(t *testing.T) {
	h, tt := newSeededRichHarness(t, "", func(h *mailTestHarness) {
		h.cache.SeedPendingDraftCreation(domainmail.NewPendingDraftCreation(
			h.accountID, domainmail.NewDraftOperationID(), domainshared.None[string](), h.now))
	})
	waitMailUntil(t, tt, func() bool { return h.view.pendingDraft != nil }, "creation marker loaded")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.to.Set("bob@example.test")
	cs.subject.Set("Plan")
	cs.body.Set("stale plain body")
	switchToRich(t, h, tt)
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

	if cs.richMode || cs.richDoc != nil || cs.formatChoice.Peek() != formatPlain {
		t.Fatalf("a bound draft kept the rich editor: rich=%v doc=%v choice=%d", cs.richMode, cs.richDoc != nil, cs.formatChoice.Peek())
	}
	if cs.body.Peek() != "Edited in rich text" {
		t.Fatalf("plain body = %q, want the text typed in rich mode", cs.body.Peek())
	}
	if _, ok := tt.AccessByRole(ui.RoleTextField, "Plain-text message"); !ok {
		t.Errorf("the plain-text editor is not shown; texts=%q", tt.Texts())
	}
	for _, gone := range []string{"Bold", "Rich text", "Link"} {
		if tt.HasText(gone) {
			t.Errorf("%q is still shown after leaving rich mode", gone)
		}
	}

	if err := tt.Click("Save draft"); err != nil {
		t.Fatalf("save draft: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return len(h.provider.DraftUpdates()) == 1 }, "update of the found draft")
	if got := h.provider.DraftUpdates()[0].Updated().Body().Value(); got != "Edited in rich text" {
		t.Fatalf("saved body = %q, want the text typed in rich mode", got)
	}
}

func TestFillFromDraftLeavesRichMode(t *testing.T) {
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	cs.richDoc.SetText(richtext.NewText("rich text before the reload"))
	h.view.commit(func() { cs.fillFromDraft(draftContent(t, []string{"bob@example.test"}, "Plan", "Reloaded body")) })
	if cs.richMode || cs.richDoc != nil || cs.formatChoice.Peek() != formatPlain {
		t.Fatalf("a reloaded draft kept the rich editor: rich=%v doc=%v choice=%d", cs.richMode, cs.richDoc != nil, cs.formatChoice.Peek())
	}
	if cs.body.Peek() != "Reloaded body" || cs.subject.Peek() != "Plan" {
		t.Fatalf("composer = body %q subject %q, want the reloaded draft", cs.body.Peek(), cs.subject.Peek())
	}
}
