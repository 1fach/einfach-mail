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
	for _, phrase := range []string{"only on this device"} {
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
	if h.tt.HasText("16 / 1000") {
		t.Fatalf("the counter shows far from the limit; texts=%q", h.tt.Texts())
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

func TestSignatureCounterShowsFromNineHundredAndIsSpokenInWords(t *testing.T) {
	h := newSignatureEditorHarness(t, "")
	h.waitLoaded(t)

	h.editor.draft.Set(strings.Repeat("x", signatureCounterFrom-1))
	h.tt.Frame()
	if h.tt.HasText("899 / 1000") {
		t.Fatalf("the counter shows below %d characters; texts=%q", signatureCounterFrom, h.tt.Texts())
	}
	h.editor.draft.Set(strings.Repeat("x", signatureCounterFrom))
	h.tt.Frame()
	if !h.tt.HasText("900 / 1000") {
		t.Fatalf("no counter at %d characters; texts=%q", signatureCounterFrom, h.tt.Texts())
	}
	if _, ok := h.tt.AccessNamed("900 of 1000 characters"); !ok {
		t.Errorf("the counter has no spoken form; access %+v", h.tt.AccessAll())
	}
}

func TestSignatureTooLongSaysWhyInRedAndSaveIsOff(t *testing.T) {
	h := newSignatureEditorHarness(t, "Kept Sender")
	h.waitLoaded(t)
	h.tt.UseScreenReader()

	h.editor.draft.Set(strings.Repeat("x", domainmail.MaxSignatureRunes+160))
	h.tt.Frame()
	for _, want := range []string{signatureTooLongMessage, "1160 / 1000"} {
		if !h.tt.HasText(want) {
			t.Errorf("missing %q; texts=%q", want, h.tt.Texts())
		}
	}
	if save, ok := h.tt.AccessByRole(ui.RoleButton, "Save signature"); !ok || !save.Disabled {
		t.Errorf("Save is not off: %+v ok=%v", save, ok)
	}
	if _, ok := h.tt.AccessByRole(ui.RoleAlert, signatureTooLongMessage); !ok {
		t.Error("the reason is not an alert")
	}
	counter, ok := h.tt.Find("1160 / 1000")
	if !ok {
		t.Fatal("no counter")
	}
	p := theme.For(false)
	if !hasColorIn(h.tt, counter, p.Danger.Base, 24) {
		t.Error("the counter is not drawn in the danger color")
	}
}

func TestSignatureReasonShowsEvenWhenTheCounterDoesNot(t *testing.T) {
	h := newSignatureEditorHarness(t, "")
	h.waitLoaded(t)

	h.editor.draft.Set("Name\x1bOrg")
	h.tt.Frame()
	if !h.tt.HasText(signatureInvalidMessage) {
		t.Fatalf("an unsavable text says nothing; texts=%q", h.tt.Texts())
	}
}

func TestSignatureEditorIsNotACardAndSaveKeepsItsNormalWidth(t *testing.T) {
	h := newSignatureEditorHarness(t, "")
	h.waitLoaded(t)

	save, ok := h.tt.AccessByRole(ui.RoleButton, "Save signature")
	if !ok {
		t.Fatal("no Save button")
	}
	if save.Bounds.W > 120 {
		t.Errorf("Save is %v wide, want a normal button", save.Bounds.W)
	}
	if !h.tt.HasExactText("Save") {
		t.Errorf("Save does not read Save; texts=%q", h.tt.Texts())
	}
	group, ok := h.tt.AccessByRole(ui.RoleGroup, "Email signature")
	if !ok {
		t.Fatal("no signature group")
	}
	// A card would paint a hairline around the group's whole box.
	img := h.tt.Image()
	middle := int(group.Bounds.X + group.Bounds.W/2)
	for _, y := range []int{int(group.Bounds.Y), int(group.Bounds.Y+group.Bounds.H) - 1} {
		if edge, page := img.RGBAAt(middle, y), img.RGBAAt(middle, y+6*sign(y, group.Bounds)); edge != page {
			t.Errorf("the editor draws an edge of its own at y=%d: %v against %v", y, edge, page)
		}
	}
}

// sign points away from the group: up above its middle, down below it.
func sign(y int, b ui.Rect) int {
	if float32(y) < b.Y+b.H/2 {
		return -1
	}
	return 1
}

func TestSaveSignatureIsAFullHeightButtonWithRoomAroundItsLabel(t *testing.T) {
	h := newSignatureEditorHarness(t, "Hello")
	h.waitLoaded(t)
	save, ok := h.tt.AccessByRole(ui.RoleButton, "Save signature")
	if !ok {
		t.Fatalf("no Save signature button; texts %q", h.tt.Texts())
	}
	label, _ := h.tt.Find("Save")
	if want := theme.ControlHeight; save.Bounds.H != want {
		t.Errorf("Save signature is %v tall, want %v like the fields it sits under", save.Bounds.H, want)
	}
	if room := label.X - save.Bounds.X; room < theme.Space5 {
		t.Errorf("the label starts %v in from the button's edge, want at least %v", room, theme.Space5)
	}
}
