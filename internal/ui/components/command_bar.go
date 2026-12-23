package components

import (
	"github.com/egoist/mygo/ui"

	s "github.com/egoist/mygo/style"

	"einfach-mail/internal/ui/theme"
)

type Command struct {
	// ID is unique among the bar's commands. The Shortcut, Secondary and Focus
	// of an ID never change.
	ID    string
	Label string
	Icon  *ui.SVG
	// Tooltip replaces the label as the tooltip. The Shortcut text is still
	// added.
	Tooltip string
	// Shortcut runs OnClick from anywhere in the window while the command is
	// enabled.
	Shortcut Shortcut
	Disabled bool
	// Secondary commands move to the overflow menu before primary ones.
	Secondary bool
	Focus     *FocusTarget
	OnClick   func()
}

func (c Command) id() string { return c.ID }

func (c Command) tooltip() string {
	if c.Tooltip == "" {
		return tooltipText(c.Label, c.Shortcut)
	}
	return tooltipText(c.Tooltip, c.Shortcut)
}

type CommandBarSpec struct {
	ID       string
	Label    string
	Commands func() []Command
}

// CommandBar is a MyGo toolbar: one tab stop with arrow-key movement. Commands
// that do not fit leave from the end into an overflow menu.
func CommandBar(spec CommandBarSpec) ui.Element {
	return ui.Toolbar(func() {
		eachItem(func() []Command { return primaryFirst(get(spec.Commands)) }, Command.id, commandButton)
	}).Key(spec.ID).Label(spec.Label)
}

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
