package components

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"einfach-mail/internal/ui/theme"
)

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
// Command is one action on a [CommandBar].
type Command struct {
	// ID is unique among the bar's commands and keys the button.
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
	// Focus is an optional handle owned by the caller.
	Focus *ui.Handle
	// OnClick runs when the command is activated.
	OnClick func()
}

// CommandBarSpec describes the actions of the open item as one row of ghost
// buttons.
type CommandBarSpec struct {
	// ID keys the bar.
	ID string
	// Label names the toolbar for assistive technology.
	Label    string
	Commands []Command
}

// CommandBar builds the commands as a toolbar: one tab stop, with Left, Right,
// Home and End moving among the buttons. Commands that do not fit move into
// an overflow menu from the end of the bar, so secondary commands are placed
// last and leave first.
func CommandBar(s CommandBarSpec) ui.Element {
	return ui.Toolbar(func() {
		for _, secondary := range []bool{false, true} {
			for _, cmd := range s.Commands {
				if cmd.Secondary == secondary {
					commandButton(cmd)
				}
			}
		}
	}).Key(s.ID).
		Label(s.Label)
}

func commandButton(cmd Command) {
	btn := ui.Button("").Key(cmd.ID).Label(cmd.Label).Disabled(cmd.Disabled)
	if cmd.Focus != nil {
		// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
		btn.Bind(cmd.Focus)
	}
	tooltip := cmd.Tooltip
	if tooltip == "" {
		tooltip = cmd.Label
	}
	if text := cmd.Shortcut.Text(); text != "" {
		tooltip += " (" + text + ")"
	}
	btn.Tooltip(tooltip)
	cmd.Shortcut.Describe(btn)
	if cmd.OnClick != nil {
		btn.OnClick(cmd.OnClick)
		if !cmd.Disabled {
			cmd.Shortcut.OnWindow(cmd.OnClick)
		}
	}
	// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
	btn.Gap(theme.SpaceS).Children(func() {
		if cmd.Icon != nil {
			ui.Icon(cmd.Icon).Style(style.FontSize(theme.Body() + 2))
		}
		ui.Text(cmd.Label).Style(style.SingleLine(true))
	})
}
