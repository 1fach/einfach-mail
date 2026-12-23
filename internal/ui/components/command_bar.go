package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

// Command is one action on a [CommandBar].
type Command struct {
	// ID is unique among the bar's commands and keys the button. The
	// Shortcut, Secondary and Focus of an ID never change.
	ID string
	// Label is the button text and its accessible name.
	Label string
	Icon  *ui.SVG
	// Tooltip replaces the label as the tooltip. When the command has a
	// Shortcut its text is added.
	Tooltip string
	// Shortcut runs OnClick from anywhere in the window while the command
	// is enabled, and is announced to assistive technology.
	Shortcut Shortcut
	Disabled bool
	// Secondary commands move to the bar's overflow menu before primary
	// ones when the bar is short of room.
	Secondary bool
	// Focus is an optional target owned by the caller.
	Focus *FocusTarget
	// OnClick runs when the command is activated.
	OnClick func()
}

func (c Command) id() string { return c.ID }

func (c Command) tooltip() string {
	if c.Tooltip == "" {
		return tooltipText(c.Label, c.Shortcut)
	}
	return tooltipText(c.Tooltip, c.Shortcut)
}

// CommandBarSpec describes the actions of the open item as one row of ghost
// buttons.
type CommandBarSpec struct {
	// ID keys the bar.
	ID string
	// Label names the toolbar for assistive technology.
	Label    string
	Commands func() []Command
}

// CommandBar builds the commands as a toolbar: one tab stop, with Left, Right,
// Home and End moving among the buttons. Commands that do not fit move into
// an overflow menu from the end of the bar, so secondary commands are placed
// last and leave first.
func CommandBar(spec CommandBarSpec) ui.Element {
	return ui.Toolbar(func() {
		eachItem(func() []Command { return primaryFirst(get(spec.Commands)) }, Command.id, commandButton)
	}).Key(spec.ID).Label(spec.Label)
}

// primaryFirst returns the commands with the secondary ones after the others.
func primaryFirst(commands []Command) []Command {
	ordered := make([]Command, 0, len(commands))
	for _, secondary := range []bool{false, true} {
		for _, c := range commands {
			if c.Secondary == secondary {
				ordered = append(ordered, c)
			}
		}
	}
	return ordered
}

func commandButton(cmd func() Command) {
	fixed := ui.Untrack(cmd)
	click := func() {
		if fn := cmd().OnClick; fn != nil {
			fn()
		}
	}
	btn := ui.Button("").Key(fixed.ID).
		Label(func() string { return cmd().Label }).
		Tooltip(func() string { return cmd().tooltip() }).
		Disabled(func() bool { return cmd().Disabled }).
		OnClick(click).
		Style(s.Gap(theme.SpaceS)).
		Children(func() {
			ui.Show(func() bool { return cmd().Icon != nil }, func() {
				ui.Icon(func() *ui.SVG { return cmd().Icon }).Style(s.FontSize(commandIconSize))
			})
			ui.Text(func() string { return cmd().Label }).Style(s.SingleLine(true))
		})
	fixed.Focus.Bind(btn)
	fixed.Shortcut.Describe(btn)
	fixed.Shortcut.whileEnabled(func() bool { return !cmd().Disabled && cmd().OnClick != nil }, click)
}

func commandIconSize() float32 { return theme.Body() + 2 }
