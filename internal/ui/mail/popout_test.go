package mail

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	domainaccount "einfach-mail/internal/domain/account"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

type windowRenderer struct {
	*fakeHTMLRenderer
	mu     sync.Mutex
	closed bool
}

func (r *windowRenderer) destroyed() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.closed
}

// fakePopoutHost opens fake pop-out windows. Each draws on a ui.Tester of its
// own, so a test can drive the main window and the pop-out windows together.
type fakePopoutHost struct {
	t       *testing.T
	err     error
	windows []*fakePopoutWindow
}

func (h *fakePopoutHost) OpenWindow(opts PopoutWindowOptions) (PopoutWindow, HTMLRenderer, error) {
	if h.err != nil {
		return nil, nil, h.err
	}
	w := &fakePopoutWindow{host: h, opts: opts, maximized: ui.NewSignal(false), buttons: ui.NewSignal(allCaptionButtons), renderer: &windowRenderer{fakeHTMLRenderer: &fakeHTMLRenderer{}}}
	h.windows = append(h.windows, w)
	return w, w.renderer, nil
}

func (h *fakePopoutHost) open() []*fakePopoutWindow {
	var open []*fakePopoutWindow
	for _, w := range h.windows {
		if !w.closed {
			open = append(open, w)
		}
	}
	return open
}

func (h *fakePopoutHost) only() *fakePopoutWindow {
	h.t.Helper()
	open := h.open()
	if len(open) != 1 {
		h.t.Fatalf("%d pop-out windows are open, want 1", len(open))
	}
	return open[0]
}

type fakePopoutWindow struct {
	host      *fakePopoutHost
	opts      PopoutWindowOptions
	renderer  *windowRenderer
	tt        *ui.Tester
	closed    bool
	maximized *ui.Signal[bool]
	// buttons are the caption buttons the desktop has.
	buttons *ui.Signal[components.CaptionButtons]
	focused int
}

func (w *fakePopoutWindow) Focus() { w.focused++ }

// Close is the view closing the window itself, which asks no one.
func (w *fakePopoutWindow) Close() { w.finish() }

func (w *fakePopoutWindow) finish() {
	if w.closed {
		return
	}
	w.closed = true
	w.renderer.mu.Lock()
	w.renderer.closed = true
	w.renderer.mu.Unlock()
	if w.opts.OnClosed != nil {
		w.opts.OnClosed()
	}
}

func (w *fakePopoutWindow) userClose() {
	if w.opts.OnCloseRequest != nil && !w.opts.OnCloseRequest() {
		return
	}
	w.finish()
}

type fakeControls struct{ w *fakePopoutWindow }

func (c fakeControls) CaptionButtons() components.CaptionButtons { return c.w.buttons.Get() }
func (c fakeControls) Minimize()                                 {}
func (c fakeControls) ToggleMaximize()                           { c.w.maximized.Set(!c.w.maximized.Peek()) }
func (c fakeControls) IsMaximized() bool                         { return c.w.maximized.Get() }
func (c fakeControls) Close()                                    { c.w.userClose() }

func (w *fakePopoutWindow) tester() *ui.Tester {
	if w.tt == nil {
		controls := fakeControls{w}
		w.tt = newTester(w.host.t, func() {
			installTheme()
			ui.Current().SetMenuPresentation(ui.PopoverMenus)
			w.opts.Build(controls)
			components.FeedbackHost()
		}, float32(w.opts.Width), float32(w.opts.Height))
	}
	return w.tt
}

type popoutHarness struct {
	*mailTestHarness
	tt       *ui.Tester
	host     *fakePopoutHost
	renderer *fakeHTMLRenderer
}

const (
	firstRow  = "Alice <alice@example.test>. Original Topic"
	secondRow = "Bob <bob@example.test>. Second Topic"
)

func newPopoutHarness(t *testing.T, aliases ...string) *popoutHarness {
	t.Helper()
	return newPopoutHarnessWith(t, func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody) {
		first := makeTestMessage(h.inboxRef, "r1", "Alice", "alice@example.test", "Original Topic", "Preview", h.now.Add(-1),
			domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
		return first, domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello first")
	}, aliases...)
}

// newPopoutHarnessWith lets a test choose the first message, "r1", and its body.
func newPopoutHarnessWith(t *testing.T, firstMessage func(h *mailTestHarness) (domainmail.Message, domainmail.MessageBody), aliases ...string) *popoutHarness {
	t.Helper()
	h := newMailTestHarness(t, popoutCapabilitiesWith(domainaccount.MailActionSendFromAlias), aliases...)
	h.restartView(h.workflow)
	first, firstBody := firstMessage(h)
	h.cache.SeedMessage(first, domainshared.Some(firstBody))
	second := makeTestMessage(h.inboxRef, "r2", "Bob", "bob@example.test", "Second Topic", "Preview", h.now.Add(-2),
		domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(second, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Hello second")))
	host := &fakePopoutHost{t: t}
	renderer := &fakeHTMLRenderer{}
	h.view.opts.PopoutHost = host
	h.view.mainReader.renderer = renderer
	tt := newTester(t, h.renderShell, 1280, 900)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	waitMailUntil(t, tt, func() bool { return h.view.signatureLoaded }, "signature loaded")
	return &popoutHarness{mailTestHarness: h, tt: tt, host: host, renderer: renderer}
}

func (h *popoutHarness) read(t *testing.T, row, id string) {
	t.Helper()
	if err := h.tt.Click(row); err != nil {
		t.Fatalf("select %s: %v", row, err)
	}
	waitMailUntil(t, h.tt, func() bool {
		return h.view.mainReader.detail.kind == detailOpened && h.view.mainReader.detail.messageID.Value() == "message-"+id
	}, "message "+id+" opened")
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v", label, err)
	}
	tt.Frame()
}

func roleOf(tt *ui.Tester, role ui.AccessRole, name string) bool {
	_, ok := tt.AccessByRole(role, name)
	return ok
}

func fillComposer(t *testing.T, h *popoutHarness) *composerState {
	t.Helper()
	cs := h.view.composer
	cs.to.Set("bob@example.test")
	cs.cc.Set("cc@example.test")
	cs.bcc.Set("bcc@example.test")
	cs.subject.Set("Synthetic plan")
	cs.setBodyText("Synthetic body")
	h.view.commit(func() {
		cs.attachments = []SelectedLocalFile{{Path: "/synthetic/doc.txt", Name: "doc.txt", ContentType: "text/plain", Size: 12}}
	})
	if len(cs.verifiedSenders) > 1 {
		cs.fromChoice.Set(cs.verifiedSenders[1].Value())
	}
	h.view.commit(func() { cs.status = composerInvalidDraft })
	h.view.commit(func() { cs.validationErr = "Synthetic validation notice." })
	return cs
}

type composerTexts struct{ to, cc, bcc, subject, body, from string }

func composerTextsOf(cs *composerState) composerTexts {
	return composerTexts{
		to: cs.to.Peek(), cc: cs.cc.Peek(), bcc: cs.bcc.Peek(),
		subject: cs.subject.Peek(), body: cs.bodyText(), from: cs.fromChoice.Peek(),
	}
}

func newOpenedDraft(t *testing.T, h *popoutHarness) domainmail.VersionedServerDraft {
	t.Helper()
	content := draftContent(t, []string{"bob@example.test"}, "Plan", "Draft body")
	return applicationtest.Must(domainmail.NewVersionedServerDraft(
		h.accountID, applicationtest.MessageID("draft-1"), applicationtest.Must(domainmail.NewDraftVersion("v1")), content))
}

var errSyntheticWindow = errors.New("synthetic window failure")

func popoutCapabilities() domainaccount.Capabilities { return popoutCapabilitiesWith() }

// popoutCapabilitiesWith adds actions the pop-out tests do not need as a rule.
func popoutCapabilitiesWith(extra ...domainaccount.MailAction) domainaccount.Capabilities {
	actions := slices.Clone(extra)
	for a := domainaccount.MailActionSetReadState; a <= domainaccount.MailActionMoveFolder; a++ {
		actions = append(actions, a)
	}
	actions = append(actions, domainaccount.MailActionSaveDraft, domainaccount.MailActionSendAttachments,
		domainaccount.MailActionSendHTML, domainaccount.MailActionPermanentDelete, domainaccount.MailActionSetCategories)
	return domainaccount.NewCapabilities(
		domainaccount.NewMailCapabilities(actions...),
		domainaccount.ViewOnlyCalendarCapabilities(),
	).WithWritePermissionReview()
}
