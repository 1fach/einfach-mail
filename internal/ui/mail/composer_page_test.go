package mail

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

func pageText(paragraphs int) richtext.Text {
	var b strings.Builder
	for i := range paragraphs {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(strings.Repeat("Synthetic words fill a line of the page. ", 12))
	}
	return richtext.NewText(b.String())
}

func editorBounds(t *testing.T, tt *ui.Tester) ui.Rect {
	t.Helper()
	tt.Frame()
	editor, ok := tt.AccessByRole(ui.RoleTextField, plainBodyLabelOf(composerNewMessage))
	if !ok {
		t.Fatal("the message field is not shown")
	}
	return editor.Bounds
}

// The text keeps a column of 600 DIPs between the padding of the form rows,
// however wide the window is.
func TestComposerTextKeepsItsColumn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.doc.SetText(pageText(3))
	cs.doc.SetSelection(0, 0)
	box := editorBounds(t, tt)
	if box.W > composerColumnWidth+2*24+0.5 {
		t.Fatalf("the message field is %v wide, want at most the column and its padding", box.W)
	}
	right := float32(0)
	for i := 0; i < cs.doc.Text().Len(); i += 7 {
		cs.doc.SetSelection(i, i)
		tt.Frame()
		if r, ok := cs.doc.CaretRect(); ok {
			right = max(right, r.X)
		}
	}
	if right > composerColumnWidth+24+0.5 || right < composerColumnWidth/2 {
		t.Fatalf("text reaches %v, want it to wrap inside the %v column", right, composerColumnWidth)
	}
}

// The last line scrolls clear of the floating toolbar.
func TestComposerLastLineHasRoomUnderIt(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.doc.SetText(pageText(40))
	tt.Frame()
	end := cs.doc.Text().Len()
	cs.doc.SetSelection(end, end)
	tt.Frame()
	tt.Frame()
	box := editorBounds(t, tt)
	r, ok := cs.doc.CaretRect()
	if !ok {
		t.Fatal("the caret at the end is out of view")
	}
	if room := box.H - (r.Y + r.H); room < composerBottomRoom-0.5 {
		t.Fatalf("the last line has %v under it, want at least %v", room, composerBottomRoom)
	}
}

func TestComposerPageSetsTheDesignedType(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	cs := h.view.composer
	cs.doc.SetText(richtext.NewText("One\nTwo"))
	cs.doc.SetSelection(0, 0)
	tt.Frame()
	first, ok := cs.doc.CaretRect()
	if !ok {
		t.Fatal("no caret")
	}
	cs.doc.SetSelection(4, 4)
	tt.Frame()
	second, _ := cs.doc.CaretRect()
	if first.Y < 19.5 || first.Y > 21.5 {
		t.Errorf("the first line starts %v from the top, want 20", first.Y)
	}
	if first.H < 23.5 || first.H > 24.5 {
		t.Errorf("line height %v, want 24, 15 DIP text at 1.6", first.H)
	}
	if gap := second.Y - first.Y - first.H; gap < 11.5 || gap > 12.5 {
		t.Errorf("paragraphs are %v apart, want 12", gap)
	}
}

// A list item hangs its text 24 DIPs in, after the marker.
func TestListItemTextHangs24PixelsIn(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	h, tt := newRichHarness(t, "")
	openComposer(t, h, tt, "New mail", composerNewMessage)
	doc := h.view.composer.doc
	doc.SetText(richtext.NewText("Plain\nItem"))
	doc.SetSelection(6, 6)
	doc.ToggleList(richtext.Bullets)
	caretX := func(at int) float32 {
		doc.SetSelection(at, at)
		tt.Frame()
		caret, ok := doc.CaretRect()
		if !ok {
			t.Fatalf("no caret at %d", at)
		}
		return caret.X
	}
	if hang := caretX(6) - caretX(0); hang < 23 || hang > 25 {
		t.Errorf("the list text is %v in, want 24", hang)
	}
}

func TestReplyAndReplyAllFocusTheMessageAtOnce(t *testing.T) {
	t.Parallel()
	ui.TakeTurn(t)
	for _, tc := range []struct {
		name, open string
		mode       composerMode
	}{{"reply", "Reply", composerReply}, {"reply all", "Reply all", composerReplyAll}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ui.TakeTurn(t)
			h, tt := newRichHarness(t, "")
			openComposer(t, h, tt, tc.open, tc.mode)
			if !tt.Focused(plainBodyLabelOf(tc.mode)) {
				t.Errorf("the message is not focused after %s", tc.open)
			}
		})
	}
	t.Run("new message", func(t *testing.T) {
		t.Parallel()
		ui.TakeTurn(t)
		h, tt := newRichHarness(t, "")
		openComposer(t, h, tt, "New mail", composerNewMessage)
		if tt.Focused(plainBodyLabelOf(composerNewMessage)) {
			t.Error("a new message takes the focus from its recipients row")
		}
	})
}
