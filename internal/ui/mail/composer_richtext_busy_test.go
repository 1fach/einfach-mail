package mail

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	appmail "einfach-mail/internal/application/mail"
)

// heldPicker is a file picker that stays open until release is called.
type heldPicker struct {
	*fakeUIAttachmentFiles
	release func()
	held    chan struct{}
}

func newHeldPicker(t *testing.T) heldPicker {
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	return heldPicker{fakeUIAttachmentFiles: newFakeUIAttachmentFiles(), release: release, held: held}
}

func (p heldPicker) PickAttachments(context.Context) ([]SelectedLocalFile, error) {
	<-p.held
	return nil, nil
}

const richEditorName = "Rich text message"

// holdSend keeps every send waiting until the returned function lets it fail
// for want of permission, which leaves the composer to edit again.
func holdSend(t *testing.T, h *mailTestHarness) func() {
	held := make(chan struct{})
	release := sync.OnceFunc(func() { close(held) })
	t.Cleanup(release)
	h.provider.SendFn = func() error {
		<-held
		return appmail.ErrSendPermissionRequired
	}
	return release
}

// openLongRichMessage opens a rich composer holding a message far longer than
// the editor, scrolled to its middle.
func openLongRichMessage(t *testing.T) (*mailTestHarness, *ui.Tester, heldPicker) {
	t.Helper()
	picker := newHeldPicker(t)
	h, tt := newRichHarness(t, "")
	h.view.opts.AttachmentFiles = picker
	openComposer(t, h, tt, "New mail", composerNewMessage)
	switchToRich(t, h, tt)
	var lines []string
	for i := range 60 {
		lines = append(lines, fmt.Sprintf("line %02d", i))
	}
	tt.SetClipboard(strings.Join(lines, "\n"))
	click(t, tt, richEditorName)
	tt.Key(ui.Cmd, ui.KeyV)
	tt.Frame()
	tt.Scroll(editorMiddle(t, tt), 0, -10000)
	tt.Frame()
	tt.Scroll(editorMiddle(t, tt), 0, 300)
	tt.Frame()
	return h, tt, picker
}

func fillRecipientAndSubject(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "To")
	tt.Type("bob@example.test")
	click(t, tt, "Subject")
	tt.Type("Rich")
}

func editorMiddle(t *testing.T, tt *ui.Tester) ui.Point {
	t.Helper()
	editor, ok := tt.AccessByRole(ui.RoleTextField, richEditorName)
	if !ok {
		t.Fatal("the rich text editor is not shown")
	}
	return ui.Point{X: editor.Bounds.X + editor.Bounds.W/2, Y: editor.Bounds.Y + editor.Bounds.H/2}
}

// lineAtTheTop clicks the editor's first visible line and returns the line of
// the message the caret lands on, which tells how far the editor is scrolled.
func lineAtTheTop(t *testing.T, h *mailTestHarness, tt *ui.Tester) int {
	t.Helper()
	middle := editorMiddle(t, tt)
	editor, _ := tt.AccessByRole(ui.RoleTextField, richEditorName)
	tt.ClickAt(ui.Point{X: middle.X, Y: editor.Bounds.Y + 16})
	tt.Frame()
	doc := h.view.composer.richDoc
	_, caret := doc.Selection()
	return strings.Count(string([]rune(doc.Text().PlainText())[:caret]), "\n")
}

func TestRichEditorKeepsItsPlaceWhileAFileIsPicked(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, picker := openLongRichMessage(t)
	before := lineAtTheTop(t, h, tt)
	if before == 0 {
		t.Fatal("the editor is not scrolled away from the top")
	}

	click(t, tt, "Attach file…")
	if got := lineAtTheTop(t, h, tt); got != before {
		t.Errorf("while busy line %d is at the top, want %d", got, before)
	}
	picker.release()
	waitMailUntil(t, tt, func() bool { return !h.view.composer.attachPicking }, "picker closed")
	tt.Frame()

	if !tt.Focused(richEditorName) {
		t.Error("the editor lost the focus")
	}
	tt.Type("Q")
	tt.Frame()
	if !strings.Contains(h.view.composer.richDoc.Text().PlainText(), "Q") {
		t.Error("typing after the pick reaches no editor")
	}
	tt.Key(ui.Cmd, ui.KeyZ)
	tt.Frame()
	if got := lineAtTheTop(t, h, tt); got != before {
		t.Errorf("after the pick line %d is at the top, want %d", got, before)
	}
}

func TestRichEditorKeepsItsPlaceAroundASend(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt, _ := openLongRichMessage(t)
	release := holdSend(t, h)
	fillRecipientAndSubject(t, tt)
	before := lineAtTheTop(t, h, tt)

	click(t, tt, "Send")
	if got := lineAtTheTop(t, h, tt); got != before {
		t.Errorf("while sending line %d is at the top, want %d", got, before)
	}
	release()
	waitMailUntil(t, tt, func() bool { return !h.view.composer.inFlight }, "send failed")
	tt.Frame()

	if got := lineAtTheTop(t, h, tt); got != before {
		t.Errorf("after the send line %d is at the top, want %d", got, before)
	}
}

// documentState is the document with its formats.
func documentState(t *testing.T, doc *richtext.Document) string {
	t.Helper()
	data, err := doc.Text().MarshalJSON()
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// An edit made while the message is on its way would be in no message.
func TestRichTextCannotBeEditedWhileASendRuns(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newRichHarness(t, "")
	release := holdSend(t, h)
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := switchToRich(t, h, tt)
	fillRecipientAndSubject(t, tt)
	click(t, tt, richEditorName)
	tt.Type("Hello world")
	tt.Key(ui.Cmd, ui.KeyA)
	sent := documentState(t, cs.richDoc)
	bold, ok := tt.Find("Bold")
	if !ok {
		t.Fatal("the Bold button is not shown")
	}

	click(t, tt, "Send")
	waitMailUntil(t, tt, func() bool { return cs.inFlight }, "send running")
	at := editorMiddle(t, tt)
	tt.ClickAt(at)
	tt.Key(ui.Cmd, ui.KeyA)
	tt.SetClipboard("pasted")
	for _, attempt := range []struct {
		name string
		edit func()
	}{
		{"typing", func() { tt.Type("typed") }},
		{"input method", func() { tt.Compose("ime", 3); tt.Type("ime") }},
		{"paste", func() { tt.Key(ui.Cmd, ui.KeyV) }},
		{"paste command", func() { tt.Command("paste") }},
		{"cut", func() { tt.Key(ui.Cmd, ui.KeyX) }},
		{"delete", func() { tt.Key(0, ui.KeyBackspace) }},
		{"new line", func() { tt.Key(0, ui.KeyEnter) }},
		{"undo", func() { tt.Key(ui.Cmd, ui.KeyZ) }},
		{"undo command", func() { tt.Command("undo") }},
		{"bold key", func() { tt.Key(ui.Cmd, ui.KeyB) }},
		{"bold command", func() { tt.Command("bold") }},
		{"bold button", func() { tt.ClickAt(ui.Point{X: bold.X + bold.W/2, Y: bold.Y + bold.H/2}); tt.ClickAt(at) }},
		{"dropped text", func() { tt.DropData(at, transfer.TextData("dropped"), transfer.Copy) }},
	} {
		attempt.edit()
		tt.Frame()
		if got := documentState(t, cs.richDoc); got != sent {
			t.Errorf("%s changed the message being sent: %s", attempt.name, got)
		}
	}

	release()
	waitMailUntil(t, tt, func() bool { return !cs.inFlight }, "send failed")
	tt.Frame()
	click(t, tt, richEditorName)
	tt.Type("again")
	if documentState(t, cs.richDoc) == sent {
		t.Error("the editor takes no text after the send")
	}
}
