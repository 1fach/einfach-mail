package mail

import (
	"errors"
	"strings"
	"sync"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/application/applicationtest"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	"einfach-mail/internal/ui/theme"
)

// signatureEditorHarness renders a SignatureEditor over the mail test cache,
// posting the editor's background updates to the window as the workspace does.
type signatureEditorHarness struct {
	*mailTestHarness
	editor *SignatureEditor
	tt     *ui.Tester

	mu      sync.Mutex
	pending []func()
	window  *ui.Context
}

func newSignatureEditorHarness(t *testing.T, saved string, prepare ...func(*applicationtest.MailCache)) *signatureEditorHarness {
	t.Helper()
	h := &signatureEditorHarness{mailTestHarness: newMailTestHarness(t, allMailCapabilities())}
	if saved != "" {
		h.cache.SeedSignature(applicationtest.Must(domainmail.ParseSignature(saved)))
	}
	for _, fn := range prepare {
		fn(h.cache)
	}
	h.editor = NewSignatureEditor(SignatureEditorOptions{
		Workflow: h.workflow,
		PostUI: func(fn func()) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.window == nil {
				h.pending = append(h.pending, fn)
				return
			}
			h.window.Post(fn)
		},
	})
	t.Cleanup(h.editor.Close)
	t.Cleanup(h.view.Close)
	h.tt = newTester(t, func() {
		installTheme()
		h.mu.Lock()
		h.window = ui.Current()
		for _, fn := range h.pending {
			h.window.Post(fn)
		}
		h.mu.Unlock()
		ui.Column().Key("signature-test-page").Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(theme.SpaceM)).Children(func() {
			h.editor.Build()
		})
	}, 900, 800)
	return h
}

func (h *signatureEditorHarness) waitLoaded(t *testing.T) {
	t.Helper()
	waitMailUntil(t, h.tt, h.editor.loaded, "saved signature loaded")
}

func TestSignatureEditorExplainsWhereTheSignatureLives(t *testing.T) {
	h := newSignatureEditorHarness(t, "")
	h.waitLoaded(t)

	for _, want := range []string{
		"Email signature",
		"Save signature",
		signatureHelpText,
	} {
		if !h.tt.HasText(want) {
			t.Errorf("editor is missing %q; texts=%q", want, h.tt.Texts())
		}
	}
	for _, phrase := range []string{"never", "mail server", "signing out", "encrypted"} {
		if !strings.Contains(strings.ToLower(signatureHelpText), phrase) {
			t.Errorf("help text must mention %q: %q", phrase, signatureHelpText)
		}
	}
}

func TestSignatureEditorLoadsTheSavedSignature(t *testing.T) {
	h := newSignatureEditorHarness(t, syntheticSignatureText)
	h.waitLoaded(t)
	if h.editor.draft.Peek() != syntheticSignatureText {
		t.Fatalf("draft = %q, want the saved signature", h.editor.draft.Peek())
	}
}

func TestSignatureEditorTypesAndSavesExplicitly(t *testing.T) {
	h := newSignatureEditorHarness(t, "")
	h.waitLoaded(t)

	if err := h.tt.Click("Signature"); err != nil {
		t.Fatalf("focus the signature field: %v", err)
	}
	h.tt.Type("Synthetic Sender")
	h.tt.Frame()
	if !h.cache.Signature().IsEmpty() {
		t.Fatal("typing alone saved the signature; saving must be explicit")
	}
	if !h.tt.HasText("16 of 1000 characters") {
		t.Fatalf("expected the character counter; texts=%q", h.tt.Texts())
	}

	if err := h.tt.Click("Save signature"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(signatureSavedMessage) }, "saved notice")
	if got := h.cache.Signature().Text(); got != "Synthetic Sender" {
		t.Fatalf("stored signature = %q, want %q", got, "Synthetic Sender")
	}
	if calls := h.provider.Calls(); len(calls) != 0 {
		t.Fatalf("saving the signature called the provider: %v", calls)
	}
}

func TestSignatureEditorEmptyingTheFieldRemovesTheSignature(t *testing.T) {
	h := newSignatureEditorHarness(t, "Old Sender")
	h.waitLoaded(t)

	h.editor.draft.Set("  \n")
	h.tt.Frame()
	if err := h.tt.Click("Save signature"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(signatureRemovedMessage) }, "removed notice")
	if !h.cache.Signature().IsEmpty() {
		t.Fatalf("stored signature = %q, want removed", h.cache.Signature().Text())
	}
}

func TestSignatureEditorRefusesATooLongSignature(t *testing.T) {
	h := newSignatureEditorHarness(t, "Kept Sender")
	h.waitLoaded(t)

	h.editor.draft.Set(strings.Repeat("x", domainmail.MaxSignatureRunes+1))
	h.tt.Frame()
	if !h.tt.HasText(signatureTooLongMessage) {
		t.Fatalf("expected the length validation message; texts=%q", h.tt.Texts())
	}
	_ = h.tt.Click("Save signature")
	h.tt.Frame()
	if got := h.cache.Signature().Text(); got != "Kept Sender" {
		t.Fatalf("stored signature = %q, want the previous one untouched", got)
	}
	if h.cache.Count("SaveSignature") != 0 {
		t.Fatal("an invalid signature reached the cache")
	}
}

func TestSignatureEditorRefusesControlCharacters(t *testing.T) {
	h := newSignatureEditorHarness(t, "")
	h.waitLoaded(t)

	h.editor.draft.Set("Name\x1bOrg")
	h.tt.Frame()
	if !h.tt.HasText(signatureInvalidMessage) {
		t.Fatalf("expected the invalid text message; texts=%q", h.tt.Texts())
	}
	if h.cache.Count("SaveSignature") != 0 {
		t.Fatal("an invalid signature reached the cache")
	}
}

func TestSignatureEditorSaveFailureKeepsTheEditAndHidesDetail(t *testing.T) {
	h := newSignatureEditorHarness(t, "")
	h.waitLoaded(t)
	h.cache.Fail("SaveSignature", errors.Join(appshared.ErrCacheUnavailable, errors.New("detail-marker")))

	h.editor.draft.Set("Synthetic Sender")
	h.tt.Frame()
	if err := h.tt.Click("Save signature"); err != nil {
		t.Fatalf("save: %v", err)
	}
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(signatureSaveFailedMessage) }, "save failure notice")
	if h.editor.draft.Peek() != "Synthetic Sender" {
		t.Fatalf("draft = %q, want the unsaved edit kept", h.editor.draft.Peek())
	}
	for _, text := range h.tt.Texts() {
		if strings.Contains(text, "detail-marker") {
			t.Fatalf("error detail leaked into the UI: %q", text)
		}
	}
}

func TestSignatureEditorLoadFailureDisablesSavingSoNothingIsOverwritten(t *testing.T) {
	h := newSignatureEditorHarness(t, "Kept Sender", func(c *applicationtest.MailCache) {
		c.Fail("LoadSignature", appshared.ErrCacheUnavailable)
	})
	waitMailUntil(t, h.tt, func() bool { return h.tt.HasText(signatureLoadFailedMessage) }, "load failure notice")

	_ = h.tt.Click("Save signature")
	h.tt.Frame()
	if h.cache.Count("SaveSignature") != 0 {
		t.Fatal("saved over a signature that could not be read")
	}
}

func TestSignatureEditorSaveRefusesAnInvalidDraftEvenWhenCalledDirectly(t *testing.T) {
	h := newSignatureEditorHarness(t, "Kept Sender")
	h.waitLoaded(t)

	h.editor.draft.Set("Name\x1bOrg")
	h.editor.save()
	h.tt.Frame()
	if h.cache.Count("SaveSignature") != 0 || h.cache.Signature().Text() != "Kept Sender" {
		t.Fatal("an invalid draft reached the cache")
	}
}

func TestSignatureEditorSaveDoesNothingUntilTheDraftChanges(t *testing.T) {
	h := newSignatureEditorHarness(t, "Kept Sender")
	h.waitLoaded(t)

	_ = h.tt.Click("Save signature")
	h.tt.Frame()
	if h.cache.Count("SaveSignature") != 0 {
		t.Fatal("Save signature wrote an unchanged draft")
	}
}
