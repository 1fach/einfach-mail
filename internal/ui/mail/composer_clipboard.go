package mail

import (
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	appmail "einfach-mail/internal/application/mail"
)

// The message takes its own clipboard keys and commands, so that every way of
// pasting follows one rule: an account that cannot send HTML takes the text
// alone, and any other takes the formatting the message may carry.

// clipboardKey is a key of the old plain field that copies, cuts or pastes. It
// reports whether it took the key.
func (b *composerBody) clipboardKey(l editorLook, k ui.Key, m ui.Modifiers) bool {
	cs := b.cs
	switch {
	case k == ui.KeyV && m == ui.Cmd, k == ui.KeyInsert && m == ui.Shift:
		if l.readOnly {
			return false
		}
		cs.paste(b.c, l.formatting)
	case k == ui.KeyInsert && m == ui.Ctrl:
		cs.copySelection(b.c, l.formatting)
	case k == ui.KeyDelete && m == ui.Shift:
		if l.readOnly {
			return false
		}
		cs.cutSelection(b.c, l.formatting)
	default:
		return false
	}
	return true
}

// paste puts the clipboard at the selection, as one step of undo.
func (cs *composerState) paste(c *ui.Context, formatting bool) {
	clip := c.Clipboard()
	if formatting {
		if html, err := clip.Data(transfer.HTML, transfer.Text).Read(transfer.HTML); err == nil && len(html) > 0 {
			if pasted := richtext.ParseHTML(string(html)); pasted.Len() > 0 {
				cs.insert(withAllowedLinks(pasted), "paste")
				return
			}
		}
	}
	cs.doc.InsertText(clip.Text())
}

// insert replaces the selection with text, as a step of undo of its own.
func (cs *composerState) insert(text richtext.Text, name string) {
	cs.doc.Edit(func(e *richtext.Edit) {
		e.Name(name)
		anchor, caret := e.Selection()
		start, end := min(anchor, caret), max(anchor, caret)
		e.Replace(start, end, text)
		e.Select(start+text.Len(), start+text.Len())
	})
}

// withAllowedLinks drops the link of a run whose address a message may not
// carry, and keeps its text.
func withAllowedLinks(text richtext.Text) richtext.Text {
	type span struct{ start, end int }
	var refused []span
	for at, run := range text.Runs(0, text.Len()) {
		if run.Attributes.Link == "" {
			continue
		}
		if _, ok := appmail.AllowedExternalMessageURL(run.Attributes.Link); !ok {
			refused = append(refused, span{at, at + len([]rune(run.Text))})
		}
	}
	for _, r := range refused {
		text = text.Format(r.start, r.end, func(a *richtext.Attributes) { a.Link = "" })
	}
	return text
}

func (cs *composerState) selectedText() (richtext.Text, bool) {
	anchor, caret := cs.doc.Selection()
	if anchor == caret {
		return richtext.Text{}, false
	}
	return ui.Untrack(cs.doc.Text).Slice(min(anchor, caret), max(anchor, caret)), true
}

// copySelection puts the selection on the clipboard, with its formatting where
// the message may carry it.
func (cs *composerState) copySelection(c *ui.Context, formatting bool) {
	selected, ok := cs.selectedText()
	if !ok {
		return
	}
	if !formatting {
		c.Clipboard().SetText(selected.PlainText())
		return
	}
	c.Clipboard().SetData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.HTML, []byte(selected.HTML())),
		transfer.Bytes(transfer.Text, []byte(selected.PlainText())),
	)))
}

func (cs *composerState) cutSelection(c *ui.Context, formatting bool) {
	if _, ok := cs.selectedText(); !ok {
		return
	}
	cs.copySelection(c, formatting)
	cs.insert(richtext.Text{}, "cut")
}
