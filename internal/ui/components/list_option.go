package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// NoSelection is the selected index of a list with nothing selected.
const NoSelection = -1

// ListNavigation is a keyboard move through a list of options.
type ListNavigation int

// Moves a list of options understands.
const (
	ListPrevious ListNavigation = iota
	ListNext
	ListFirst
	ListLast
)

// Target returns the index the move lands on, given the selected index
// (NoSelection for none) and the number of options. A move past either end
// stops at that end. It reports false for an empty list. With nothing
// selected, moving forward lands on the first option and moving back on the
// last.
func (n ListNavigation) Target(selected, count int) (int, bool) {
	if count <= 0 {
		return 0, false
	}
	last := count - 1
	switch n {
	case ListFirst:
		return 0, true
	case ListLast:
		return last, true
	case ListNext:
		if selected < 0 {
			return 0, true
		}
		return min(selected+1, last), true
	case ListPrevious:
		if selected < 0 {
			return last, true
		}
		return max(selected-1, 0), true
	default:
		return 0, false
	}
}

// listKeys maps a pressed key to the list move it stands for.
var listKeys = []struct {
	key  ui.Key
	move ListNavigation
}{
	{key: ui.KeyUp, move: ListPrevious},
	{key: ui.KeyDown, move: ListNext},
	{key: ui.KeyHome, move: ListFirst},
	{key: ui.KeyEnd, move: ListLast},
}

// ListBoxSpec describes a listbox: a group of options chosen with the arrow
// keys.
type ListBoxSpec struct {
	// ID keys the listbox.
	ID string
	// Label names the listbox for assistive technology.
	Label string
	// OnNavigate runs when Up, Down, Home or End is pressed while an option
	// has focus. The owner maps the move to an index with
	// [ListNavigation.Target], updates its selection and moves focus, for
	// example with a [FocusGroup].
	OnNavigate func(ListNavigation)
}

// ListBox builds a listbox container. Build its options inside options with
// [ListOption]. Exactly one option, the selected one, should be a tab stop, so
// that Tab enters and leaves the list once and the arrows move within it.
func ListBox(s ListBoxSpec, options func()) ui.Element {
	box := ui.Column().Key(s.ID).
		Style(style.Gap(theme.SpaceXXS)).
		Role(ui.RoleListBox).
		Label(s.Label)
	if s.OnNavigate != nil {
		for _, binding := range listKeys {
			box.OnShortcut(0, binding.key, func() { s.OnNavigate(binding.move) })
		}
	}
	return box.Children(options)
}

// OptionFill overrides the fills of an option that is not selected, for
// options that carry a tint of their own, such as the bars of a calendar.
type OptionFill struct {
	// Rest is the fill at rest and Hover the fill under the pointer.
	Rest, Hover style.Color
}

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// ListOptionSpec describes one option of a listbox.
type ListOptionSpec struct {
	// ID is unique among the options and keys their state, so it must
	// follow the item, not its position.
	ID any
	// Label names the option. Leave it empty to name the option by the text
	// its content shows.
	Label string
	// Index is the zero-based position of the option and Count the number
	// of options in the listbox, as assistive technology reads them.
	Index, Count int
	// Selected marks the chosen option.
	Selected bool
	// TabStop makes the option a stop of Tab. Set it on the selected
	// option, or on the first when nothing is selected.
	TabStop bool
	// Fill overrides the unselected fills. Nil uses the theme's list fills.
	Fill *OptionFill
	// Focus is an optional handle owned by the caller.
	Focus *ui.Handle
	// OnActivate runs on a click, Enter or Space.
	OnActivate func()
}

// ListOption builds a full-width, rounded option row with the option role, its
// place in the set and its selected state. The selected option has the list's
// active fill; an unselected one has its rest fill and a hover fill. Focus
// rings sit inside the row, so a list that clips its rows still shows them.
func ListOption(s ListOptionSpec, content func()) ui.Element {
	p := theme.Of()
	row := ui.ButtonBase().Key(s.ID).
		Role(ui.RoleOption).
		PositionInSet(s.Index+1, s.Count).
		AccessSelected(s.Selected).
		TabStop(s.TabStop).
		Style(style.Radius(theme.RadiusControl), style.Padding(theme.SpaceS, theme.SpaceM), style.Gap(theme.SpaceM)).
		FocusRingOffset(-theme.FocusRingWidth)
	if s.Label != "" {
		row.Label(s.Label)
	}
	if s.Focus != nil {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		row.Bind(s.Focus)
	}
	rest, hover := style.Transparent, p.ListHover
	if s.Fill != nil {
		rest, hover = s.Fill.Rest, s.Fill.Hover
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case s.Selected:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(p.ListActive)
	case row.Hovered():
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(hover)
	default:
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(rest)
	}
	if s.OnActivate != nil {
		row.OnClick(s.OnActivate)
	}
	return row.Children(content)
}
