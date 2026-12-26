package updates

import (
	"context"
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainupdates "einfach-mail/internal/domain/updates"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
	"einfach-mail/resources"
)

var appMark, _ = ui.DecodeImage(resources.IconPNG)

func buildAppMark(size float32) {
	ui.Image(func() ui.ImageSource { return appMark }).Style(s.Width(theme.Length(size)), s.Height(theme.Length(size)), s.NoShrink(true))
}

func (c *Controller) BuildSettings() {
	rows := []components.InsetRow{{ID: "version", Build: func() {
		c.buildVersionRow()
		ui.Column().Style(s.Padding(0, theme.SpaceL)).Children(func() {
			buildNotice("update-settings-notice", c.settingsNotice, theme.ToneError)
		})
	}}}
	if c.state.Eligibility.CanSelfUpdate() {
		rows = append(rows, components.InsetRow{ID: "automatic", Build: c.buildAutomaticRow})
	}
	components.InsetGroup(components.InsetGroupSpec{
		ID: "settings-updates-group", Label: "Updates", Glass: true, Rows: components.Fixed(rows),
	})
}

func (c *Controller) buildVersionRow() {
	p := theme.Of()
	ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceM), s.Padding(theme.SpaceM, theme.SpaceL), s.Wrap(true)).Children(func() {
		buildAppMark(32)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.SpaceXXS)).Children(func() {
			ui.Text(versionLabel(c.state.CurrentVersion)).Style(s.TextColor(p.Text), s.FontWeight(s.Medium))
			ui.Show(func() bool { return c.settingsStatus() != "" }, func() {
				ui.Text(c.settingsStatus).Key("settings-update-status").Style(s.FontSize(theme.Label), s.TextColor(p.TextMuted))
			})
		})
		if c.state.Eligibility.CanSelfUpdate() {
			c.buildCheckButton()
		}
	})
}

func (c *Controller) buildCheckButton() {
	ui.ButtonBase().Key("settings-update-check").Label(c.checkLabel).
		Disabled(func() bool {
			return c.snapshot().Phase == domainupdates.PhaseChecking || (c.busy && !hasUpdateWindow(c.state))
		}).
		Style(components.QuietPill()...).OnClick(c.checkOrShow).
		Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceS), s.FontSize(theme.Label)).Children(func() {
				ui.Text(c.checkLabel)
				ui.Show(func() bool { return c.snapshot().Phase == domainupdates.PhaseChecking }, func() {
					ui.Spinner().Label("Checking for updates").Style(s.Width(12), s.Height(12))
				})
			})
		})
}

func (c *Controller) buildAutomaticRow() {
	const label = "Check for updates automatically"
	p := theme.Of()
	on := ui.NewSignal(ui.Untrack(func() bool { return c.snapshot().AutomaticChecks }))
	ui.Watch(func() bool { return c.snapshot().AutomaticChecks }, func(enabled, _ bool) { on.Set(enabled) })
	components.PreferenceRow(components.PreferenceRowSpec{
		ID: "update-automatic-row", Title: label,
		Leading: func() { components.IconTile(icons.Sync, p.Folder.Sent.Alpha(0.14), p.Folder.Sent) },
		Trailing: func() {
			components.Switch(on).Key("settings-update-automatic").Label(label).
				Disabled(func() bool { c.rev.Follow(); return c.busy }).
				OnChange(func() { c.changeAutomatic(on) })
		},
	})
}

func (c *Controller) changeAutomatic(on *ui.Signal[bool]) {
	enabled := on.Peek()
	c.run(func(ctx context.Context) (domainupdates.Snapshot, error) {
		return c.workflow.SetAutomaticChecks(ctx, enabled)
	}, func(err error) {
		on.Set(c.state.AutomaticChecks)
		c.recordPreferenceError(err)
		if enabled && err == nil {
			c.tryBackground()
		}
	})
}

func (c *Controller) checkOrShow() {
	if hasUpdateWindow(c.state) {
		c.window.Show()
		return
	}
	c.run(func(ctx context.Context) (domainupdates.Snapshot, error) {
		return c.workflow.Check(ctx, domainupdates.TriggerManual)
	}, c.finishCheck)
}

func hasUpdateWindow(state domainupdates.Snapshot) bool {
	return state.Available.IsSome() || state.Phase == domainupdates.PhaseReadyToRestart
}

func (c *Controller) checkLabel() string {
	state := c.snapshot()
	switch {
	case state.Phase == domainupdates.PhaseChecking:
		return "Checking for updates…"
	case state.Phase == domainupdates.PhaseReadyToRestart:
		return "Restart to update"
	case hasUpdateWindow(state):
		return "View update…"
	default:
		return "Check for updates"
	}
}

func (c *Controller) settingsStatus() string {
	state := c.snapshot()
	switch state.Phase {
	case domainupdates.PhaseDisabled, domainupdates.PhaseChecking:
		return ""
	case domainupdates.PhaseUpToDate:
		return "Up to date"
	case domainupdates.PhaseDownloading:
		return "Downloading update…"
	case domainupdates.PhaseReadyToRestart:
		return "Update ready to restart"
	}
	if release, ok := state.Available.Get(); ok {
		return fmt.Sprintf("Update %s available", release.Version())
	}
	if version, ok := state.SkippedVersion.Get(); ok {
		return fmt.Sprintf("Version %s skipped.", version)
	}
	if checked, ok := state.LastCheckAt.Get(); ok {
		return "Last checked " + checked.Local().Format("Jan 2, 2006, 3:04 PM")
	}
	return ""
}

func versionLabel(version domainupdates.Version) string {
	if version.String() == "" {
		return "Einfach Mail"
	}
	return "Einfach Mail " + version.String()
}

func (c *Controller) settingsNotice() string {
	state := c.snapshot()
	if c.preferenceFailure {
		return "Could not save your update preference. Try again."
	}
	if state.FailedOperation == domainupdates.OperationCheck {
		return errorMessage(state.Failure, state.FailedOperation)
	}
	return ""
}

func (c *Controller) BuildRollbackNotice() {
	ui.Show(func() bool { return c.snapshot().RolledBackVersion.IsSome() }, func() {
		components.InfoBar(func() components.InfoBarSpec {
			state := c.snapshot()
			version, _ := state.RolledBackVersion.Get()
			message := fmt.Sprintf("Einfach Mail %s could not start, so version %s was restored.", version, state.CurrentVersion)
			return components.InfoBarSpec{
				ID: "update-rollback-notice", Tone: theme.ToneWarning, Message: message,
				AccessibleLabel: message, ActionLabel: "Dismiss",
				OnAction: func() { c.apply(c.workflow.AcknowledgeRollback()) },
			}
		})
	})
}
