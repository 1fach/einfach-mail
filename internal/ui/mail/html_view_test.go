package mail

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// fakeHTMLRenderer records what the view asks a native web view to do.
// NativeView returns nil, so the view shows its headless placeholder.
type fakeHTMLRenderer struct {
	mu          sync.Mutex
	unavailable bool
	loadErr     error
	docs        []string
	darks       []bool
	clears      int
}

func (r *fakeHTMLRenderer) Available() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return !r.unavailable
}

func (r *fakeHTMLRenderer) LoadHTML(doc string, dark bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.loadErr != nil {
		return r.loadErr
	}
	r.docs = append(r.docs, doc)
	r.darks = append(r.darks, dark)
	return nil
}

func (r *fakeHTMLRenderer) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.clears++
}

func (r *fakeHTMLRenderer) NativeView() ui.NativeWebView { return nil }

func (r *fakeHTMLRenderer) loads() ([]string, []bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.docs...), append([]bool(nil), r.darks...)
}

func (r *fakeHTMLRenderer) clearCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.clears
}

const htmlViewTestBody = `<h2>Release notes</h2><p style="color:#333333">Synthetic <b>update</b>.</p>` +
	`<img src="https://tracker.example.test/pixel.png"><script>evil_script_marker()</script>`

type htmlViewHarness struct {
	*mailTestHarness
	renderer *fakeHTMLRenderer
	tt       *ui.Tester
}

// newHTMLViewHarness seeds one HTML message per subject, opens the first,
// and waits for its text-first body.
func newHTMLViewHarness(t *testing.T, renderer *fakeHTMLRenderer, subjects ...string) *htmlViewHarness {
	t.Helper()
	h := newMailTestHarness(t, allMailCapabilities())
	if renderer != nil {
		h.view.opts.HTMLRenderer = renderer
	}
	for i, subject := range subjects {
		msg := makeTestMessage(h.inboxRef, subject, "Alice", "alice@example.test", subject, "Preview",
			h.now.Add(-time.Duration(i+1)*time.Minute), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
		h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeHTML, htmlViewTestBody)))
	}
	tt := ui.NewTester(h.renderShell, 1280, 800)
	t.Cleanup(h.view.Close)
	h.waitSynced(t, tt)
	hv := &htmlViewHarness{mailTestHarness: h, renderer: renderer, tt: tt}
	hv.open(t, subjects[0])
	return hv
}

func (h *htmlViewHarness) open(t *testing.T, subject string) {
	t.Helper()
	if err := h.tt.Click("Alice <alice@example.test>. " + subject); err != nil {
		t.Fatalf("open %s: %v", subject, err)
	}
	waitMailUntil(t, h.tt, func() bool {
		return h.view.detail.kind == detailOpened && h.view.detail.messageID.Value() == "message-"+subject &&
			h.tt.HasText(textOnlyBlockedNotice)
	}, subject+" opened text-first")
}

func (h *htmlViewHarness) loadHTML(t *testing.T) {
	t.Helper()
	if err := h.tt.Click("Load HTML"); err != nil {
		t.Fatalf("click Load HTML: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(sanitizedHTMLActiveNotice) }, "HTML view active")
}

func TestHTMLViewLoadsOnlyOnOptInAndReturnsToText(t *testing.T) {
	renderer := &fakeHTMLRenderer{}
	h := newHTMLViewHarness(t, renderer, "first")

	if docs, _ := renderer.loads(); len(docs) != 0 {
		t.Fatalf("opening a message loaded HTML %d times", len(docs))
	}
	if !h.tt.HasText("Release notes") {
		t.Fatalf("text-first body missing; texts=%q", h.tt.Texts())
	}

	h.loadHTML(t)
	docs, darks := renderer.loads()
	if len(docs) != 1 || darks[0] {
		t.Fatalf("LoadHTML calls = %d, dark = %v", len(docs), darks)
	}
	for _, want := range []string{"Content-Security-Policy", "img-src 'none'", "Release notes", "color: #333333"} {
		if !strings.Contains(docs[0], want) {
			t.Errorf("loaded document lacks %q", want)
		}
	}
	for _, forbidden := range []string{"tracker.example.test", "evil_script_marker", "<img", "<script"} {
		if strings.Contains(docs[0], forbidden) {
			t.Errorf("loaded document contains %q", forbidden)
		}
	}
	if _, ok := h.tt.AccessByRole(ui.RoleButton, "Show text"); !ok {
		t.Fatalf("Show text button missing; texts=%q", h.tt.Texts())
	}
	if _, ok := h.tt.AccessByRole(ui.RoleGroup, "Rendered HTML message"); !ok {
		t.Fatal("rendered HTML region missing")
	}

	clears := renderer.clearCount()
	if err := h.tt.Click("Show text"); err != nil {
		t.Fatalf("click Show text: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(textOnlyBlockedNotice) }, "text view restored")
	if renderer.clearCount() <= clears {
		t.Fatal("Show text did not clear the renderer")
	}
	if !h.tt.HasText("Release notes") {
		t.Fatalf("text body missing after Show text; texts=%q", h.tt.Texts())
	}
}

func TestOpeningAnotherMessageResetsHTMLView(t *testing.T) {
	renderer := &fakeHTMLRenderer{}
	h := newHTMLViewHarness(t, renderer, "first", "second")
	h.loadHTML(t)

	clears := renderer.clearCount()
	h.open(t, "second")
	if h.tt.HasText(sanitizedHTMLActiveNotice) {
		t.Fatal("HTML view carried over to another message")
	}
	if renderer.clearCount() <= clears {
		t.Fatal("switching messages did not clear the renderer")
	}
	if docs, _ := renderer.loads(); len(docs) != 1 {
		t.Fatalf("LoadHTML calls = %d, want 1", len(docs))
	}
}

func TestHTMLViewReloadsOnAppearanceChange(t *testing.T) {
	renderer := &fakeHTMLRenderer{}
	h := newHTMLViewHarness(t, renderer, "first")
	h.loadHTML(t)

	h.tt.SetDark(true)
	waitMailUntil(t, h.tt, func() bool {
		docs, _ := renderer.loads()
		return len(docs) == 2
	}, "HTML reloaded for dark appearance")
	docs, darks := renderer.loads()
	if !darks[1] || !strings.Contains(docs[1], "padding: 0; background: #1F2125; }") || strings.Contains(docs[1], "padding: 0; background: #FFFFFF; }") {
		t.Fatalf("dark reload = %v, document uses the wrong palette", darks)
	}
	if !h.tt.HasText(sanitizedHTMLActiveNotice) {
		t.Fatal("appearance change left the HTML view")
	}
}

func TestPlainTextMessageHasNoHTMLToggle(t *testing.T) {
	h := newMailTestHarness(t, allMailCapabilities())
	h.view.opts.HTMLRenderer = &fakeHTMLRenderer{}
	msg := makeTestMessage(h.inboxRef, "plain", "Alice", "alice@example.test", "Plain", "Preview",
		h.now.Add(-time.Minute), domainmail.ReadStateRead, domainshared.None[domainmail.FollowUpFlagStatus]())
	h.cache.SeedMessage(msg, domainshared.Some(domainmail.NewMessageBody(domainmail.BodyTypeText, "Plain synthetic body")))
	tt := ui.NewTester(h.renderShell, 1280, 800)
	defer h.view.Close()
	h.waitSynced(t, tt)

	if err := tt.Click("Alice <alice@example.test>. Plain"); err != nil {
		t.Fatalf("open plain message: %v", err)
	}
	waitMailUntil(t, tt, func() bool { return tt.HasText("Plain synthetic body") }, "plain body")
	if _, ok := tt.AccessByRole(ui.RoleButton, "Load HTML"); ok {
		t.Fatal("plain-text message offers Load HTML")
	}
}

func TestHTMLViewUnavailableOrFailingKeepsTextReadable(t *testing.T) {
	t.Run("unavailable", func(t *testing.T) {
		h := newHTMLViewHarness(t, &fakeHTMLRenderer{unavailable: true}, "first")
		button, ok := h.tt.AccessByRole(ui.RoleButton, "Load HTML")
		if !ok || !button.Disabled {
			t.Fatalf("Load HTML = %+v, %t; want disabled", button, ok)
		}
	})
	t.Run("no renderer", func(t *testing.T) {
		h := newHTMLViewHarness(t, nil, "first")
		button, ok := h.tt.AccessByRole(ui.RoleButton, "Load HTML")
		if !ok || !button.Disabled {
			t.Fatalf("Load HTML = %+v, %t; want disabled", button, ok)
		}
	})
	t.Run("load error", func(t *testing.T) {
		renderer := &fakeHTMLRenderer{loadErr: errors.New("synthetic failure")}
		h := newHTMLViewHarness(t, renderer, "first")
		if err := h.tt.Click("Load HTML"); err != nil {
			t.Fatalf("click Load HTML: %v", err)
		}
		waitMailUntil(t, h.tt, func() bool { return h.tt.HasText("HTML rendering failed on this system.") }, "inline failure")
		if !h.tt.HasText("Release notes") || !h.tt.HasText(textOnlyBlockedNotice) {
			t.Fatalf("text body not readable after failure; texts=%q", h.tt.Texts())
		}
	})
}

func TestLayoutTableCellsRenderAsVerticalBlocks(t *testing.T) {
	blocks := parseSanitizedHTMLBlocks(`<table><tr><td><h2>Card title</h2><p>First paragraph.</p></td>` +
		`<td><p>Second paragraph.</p></td></tr></table>` +
		`<table><tr><th>Key</th><td>Value</td></tr></table>`)
	var lines []string
	for _, block := range blocks {
		var text strings.Builder
		for _, run := range block.runs {
			text.WriteString(run.text)
		}
		lines = append(lines, text.String())
	}
	want := []string{"Card title", "First paragraph.", "Second paragraph.", "Key  |  Value"}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("blocks = %q, want %q", lines, want)
	}
}
