package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

const NoSelection = -1

// selectedRimOpacity is the alpha of the accent rim of a selected option.
const selectedRimOpacity float32 = 0.22

type ListNavigation int

const (
	ListPrevious ListNavigation = iota
	ListNext
	ListFirst
	ListLast
)

// Target takes NoSelection when nothing is selected: forward then lands on the
// first option and back on the last. It stops at either end and reports false
// for an empty list.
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

var listKeys = []struct {
	key  ui.Key
	move ListNavigation
}{
	{key: ui.KeyUp, move: ListPrevious},
	{key: ui.KeyDown, move: ListNext},
	{key: ui.KeyHome, move: ListFirst},
	{key: ui.KeyEnd, move: ListLast},
}

type ListBoxSpec struct {
	ID    string
	Label string
	// OnNavigate reports a move key. The owner maps it with
	// [ListNavigation.Target], updates its selection and moves focus.
	OnNavigate func(ListNavigation)
}

// ListBox's options are built with [ListOption]. Exactly one option, the
// selected one, should be a tab stop, so Tab enters and leaves the list once.
func ListBox(spec ListBoxSpec, options func()) ui.Element {
	box := ui.Column().Key(spec.ID).
		Role(ui.RoleListBox).
		Label(spec.Label).
		Style(s.Gap(theme.SpaceXXS))
	if spec.OnNavigate != nil {
		for _, binding := range listKeys {
			box.OnShortcut(0, binding.key, func() { spec.OnNavigate(binding.move) })
		}
	}
	return box.Children(options)
}

// OptionFill overrides the fills of an unselected option only.
type OptionFill struct {
	Rest, Hover s.Color
}

type ListOptionSpec struct {
	// ID keys the option's state, so it must follow the item, not its position.
	ID any
	// Label, when nil, leaves the option named by the text of its content.
	Label func() string
	// Index is zero-based.
	Index, Count func() int
	Selected     func() bool
	// TabStop belongs on the selected option, or on the first when nothing is
	// selected.
	TabStop func() bool
	// Fill, when nil, uses the theme's list fills.
	Fill       *OptionFill
	Focus      *FocusTarget
	OnActivate func()

	// Radius rounds the option, [theme.RadiusControl] when zero.
	Radius float32
	// Padding replaces the default padding of a row of one line.
	Padding s.Attr
	// SelectedRim keeps a transparent 1 px border on the option, so that
	// selecting it never shifts its content, and tints it with the accent while
	// the option is selected.
	SelectedRim bool
	// SelectedShadow lifts the option with a soft shadow while it is selected.
	SelectedShadow bool
	// Instant leaves out the fade of the option's colors. A list that scrolls,
	// syncs or reuses its rows for other items sets it, so no row ever fades
	// between the looks of two items, and a selection moved by a held key leaves
	// no trail.
	Instant bool
}

// colorMotion fades the option's colors as it is hovered, pressed or chosen,
// unless the list leaves it out.
func (o ListOptionSpec) colorMotion() s.Attr {
	if o.Instant {
		return s.Of()
	}
	return theme.QuickColors
}

func (o ListOptionSpec) radius() float32 {
	if o.Radius > 0 {
		return o.Radius
	}
	return theme.RadiusControl
}

// restLook reserves the rim, so that selecting the option moves nothing.
func (o ListOptionSpec) restLook() s.Attr {
	if !o.SelectedRim {
		return s.Of()
	}
	return s.Of(s.BorderWidth(1), s.BorderColor(s.Transparent))
}

// selectedLook is what the option wears while it is selected. A hovered or
// pressed option keeps it.
func (o ListOptionSpec) selectedLook(p theme.Palette) s.Attr {
	look := s.Of(s.Background(p.ListActive))
	if o.SelectedRim {
		look = s.Of(look, s.BorderColor(p.Primary.Alpha(selectedRimOpacity)))
	}
	if o.SelectedShadow {
		look = s.Of(look, s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: p.ShadowAmbient}))
	}
	return steady(look)
}

func (o ListOptionSpec) fill(p theme.Palette) OptionFill {
	if o.Fill != nil {
		return *o.Fill
	}
	return OptionFill{Rest: s.Transparent, Hover: p.ListHover}
}

// ListOption draws focus rings inside the row, so a list that clips its rows
// still shows them.
func ListOption(spec ListOptionSpec, content func()) ui.Element {
	p := theme.Of()
	fill := spec.fill(p)
	row := ui.ButtonBase().Key(spec.ID).
		Role(ui.RoleOption).
		AccessSelected(orZero(spec.Selected)).
		FocusRingOffset(-theme.FocusRingWidth).
		Style(
			s.Radius(spec.radius()), s.Padding(theme.SpaceS, theme.SpaceM), spec.Padding, s.Gap(theme.SpaceM),
			spec.restLook(), s.Background(fill.Rest), s.Hover(s.Background(fill.Hover)),
			s.When(orZero(spec.Selected), spec.selectedLook(p)),
			spec.colorMotion(),
		)
	if spec.Label != nil {
		row.Label(spec.Label)
	}
	if spec.OnActivate != nil {
		row.OnClick(spec.OnActivate)
	}
	spec.Focus.Bind(row)
	follow(orZero(spec.TabStop), func(stop bool) { row.TabStop(stop) })
	follow(spec.place, func(at optionPlace) { row.PositionInSet(at.position, at.count) })
	return row.Children(content)
}

// optionPlace counts positions from 1.
type optionPlace struct{ position, count int }

func (o ListOptionSpec) place() optionPlace {
	return optionPlace{position: get(o.Index) + 1, count: get(o.Count)}
}
