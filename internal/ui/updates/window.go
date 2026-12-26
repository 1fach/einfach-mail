package updates

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	domainupdates "einfach-mail/internal/domain/updates"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/icons"
	"einfach-mail/internal/ui/theme"
)

func (c *Controller) BuildWindow(chrome components.TitleBarSpec) {
	p := theme.Of()
	chrome.Title = components.Fixed("Einfach Mail Update")
	ui.Column().Key("update-window").Style(s.Height(s.Fill), s.Background(p.Card)).Children(func() {
		components.TitleBar(chrome)
		ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Padding(theme.SpaceL, theme.SpaceXL), s.Gap(theme.SpaceM)).Children(func() {
			c.buildHeading()
			c.buildNotes()
			buildNotice("update-window-error", c.windowError, theme.ToneError)
			buildNotice("update-restart-write-blocker", c.writeBlockNotice, theme.ToneWarning)
			c.buildFooter()
		})
	})
	c.buildRestartConfirmation()
}

func (c *Controller) buildHeading() {
	p := theme.Of()
	ready := func() bool { return c.snapshot().Phase == domainupdates.PhaseReadyToRestart }
	ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceM)).Children(func() {
		ui.Show(ready, func() {
			ui.Icon(icons.CheckCircle).Style(s.FontSize(theme.Length(40)), s.TextColor(p.StatusColors(theme.ToneSuccess).Border))
		})
		ui.Show(func() bool { return !ready() }, func() { buildAppMark(40) })
		ui.Column().Style(s.Gap(theme.SpaceXXS), s.Grow(1), s.MinWidth(0)).Children(func() {
			ui.Text(c.windowHeading).Role(ui.RoleHeading).Level(1).
				Style(s.FontSize(theme.Subhead), s.FontWeight(s.Semibold), s.TextColor(p.Text))
			ui.Text(c.windowSubtitle).Style(s.TextColor(p.TextMuted))
		})
	})
}

func (c *Controller) windowHeading() string {
	state := c.snapshot()
	if installed, ok := state.InstalledVersion.Get(); ok {
		return versionLabel(installed) + " is ready"
	}
	return versionLabel(c.noteRelease.Version()) + " is available"
}

func (c *Controller) windowSubtitle() string {
	state := c.snapshot()
	var date string
	if built, ok := c.noteRelease.BuiltAt().Get(); ok {
		date = "Released " + built.Format("Jan 2, 2006")
	}
	if state.Phase == domainupdates.PhaseReadyToRestart && date != "" {
		return date
	}
	current := "You have " + state.CurrentVersion.String()
	if date != "" {
		current += " · " + date
	}
	return current
}

func (c *Controller) buildNotes() {
	p := theme.Of()
	ui.ScrollView().Key("update-release-notes").Label("Release notes").
		Style(s.Grow(1), s.MinHeight(theme.Length(68)), s.Background(p.Content), s.Radius(theme.RadiusCard),
			s.BorderWidth(1), s.BorderColor(p.Divider)).
		Children(func() {
			ui.Column().Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceS)).Children(func() {
				ui.Text("Release notes").Style(s.FontWeight(s.Semibold), s.TextColor(p.Text))
				ui.Text(c.releaseNotesText).Key("update-release-notes-text").
					Style(s.FontSize(theme.Body), s.LineHeight(theme.LineBody), s.TextColor(p.Text))
			})
		})
}

func (c *Controller) releaseNotesText() string {
	c.rev.Follow()
	notes := c.noteRelease.Notes()
	switch {
	case notes.Truncated():
		return notes.Text() + "\n\nRelease notes were shortened."
	case notes.Text() == "":
		return "No release notes were provided."
	default:
		return notes.Text()
	}
}

func (c *Controller) buildFooter() {
	phase := components.Derive(&c.rev, func() domainupdates.Phase { return c.state.Phase })
	ui.DynamicOn(phase.Get, func(phase domainupdates.Phase) {
		switch phase {
		case domainupdates.PhaseDownloading:
			c.buildDownloadFooter()
		case domainupdates.PhaseReadyToRestart:
			c.buildRestartFooter()
		case domainupdates.PhaseFailed:
			c.buildInstallFooter("Close", "Try again", c.window.Close)
		case domainupdates.PhaseAvailable:
			c.buildInstallFooter("Remind me later", "Install update", c.later)
		}
	})
}

func (c *Controller) buildInstallFooter(deferLabel, actionLabel string, deferAction func()) {
	ui.Row().Style(s.Justify(s.End), s.Align(s.Center), s.Wrap(true), s.Gap(theme.SpaceS)).Children(func() {
		ui.Show(func() bool { return c.snapshot().Phase == domainupdates.PhaseAvailable }, func() {
			ui.Button("Skip this version").Key("update-skip").
				Style(s.Height(theme.Length(theme.ControlHeight)), s.Background(s.Transparent), s.BorderWidth(0),
					s.TextColor(theme.Of().TextMuted), s.FontSize(theme.Label), s.Hover(s.Background(theme.Of().ListHover))).
				Disabled(c.working).OnClick(c.skip)
			ui.Spacer().Style(s.Grow(1))
		})
		ui.Button(deferLabel).Key("update-later").Style(components.QuietPill()...).
			Disabled(c.working).OnClick(deferAction)
		ui.PrimaryButton(actionLabel).Key("update-install").Style(components.CommandButton(true)...).
			Disabled(c.working).OnClick(c.install)
	})
}

func (c *Controller) working() bool {
	c.rev.Follow()
	return c.busy
}

func (c *Controller) buildDownloadFooter() {
	ui.Row().Style(s.Align(s.Center), s.Gap(theme.SpaceM)).Children(func() {
		ui.Column().Style(s.Grow(1), s.Gap(theme.SpaceS)).Children(func() {
			ui.Text(c.downloadAmount).Style(s.FontSize(theme.Label))
			ui.ProgressBar(c.downloadFraction).Key("update-download-progress").Label("Downloading update").
				Style(s.Height(6), s.Radius(theme.RadiusPill))
		})
		ui.Button("Cancel").Key("update-download-cancel").Style(components.QuietPill()...).
			OnClick(c.CancelDownload)
	})
}

func (c *Controller) downloadAmount() string {
	progress := c.snapshot().Progress
	if progress.KnownTotal() {
		return fmt.Sprintf("%.1f MB of %.1f MB", float64(progress.Downloaded())/1e6, float64(progress.Total())/1e6)
	}
	return fmt.Sprintf("%.1f MB downloaded", float64(progress.Downloaded())/1e6)
}

func (c *Controller) downloadFraction() float64 {
	progress := c.snapshot().Progress
	if !progress.KnownTotal() {
		return -1
	}
	return progress.Fraction()
}

func (c *Controller) buildRestartFooter() {
	c.watchRestartBlocker()
	ui.Row().Style(s.Justify(s.End), s.Gap(theme.SpaceS)).Children(func() {
		ui.Button("Later").Key("update-restart-later").Style(components.QuietPill()...).
			Disabled(func() bool { return c.snapshot().RestartRequested }).OnClick(c.window.Close)
		ui.PrimaryButton("Restart now").Key("update-restart").Style(components.CommandButton(true)...).
			Disabled(func() bool { return c.snapshot().RestartRequested || c.restartBlocked || c.busy }).
			OnClick(func() { c.restart(false) })
	})
}

func (c *Controller) buildRestartConfirmation() {
	const heading = "Restart Einfach Mail?"
	ui.Dialog(&c.confirming, func(panel ui.Element) {
		components.ConfirmPanel(panel).Key("update-restart-confirm").
			Role(ui.RoleAlertDialog).Label(heading).Description(components.UnsavedMessageNotice)
		components.DialogHeading(heading)
		components.DialogBody(func() string {
			c.rev.Follow()
			if c.draftChanged {
				return "The draft changed. " + components.UnsavedMessageNotice
			}
			return components.UnsavedMessageNotice
		})
		components.DialogButtons(func() {
			components.DialogCancelButton("Cancel").Key("update-restart-cancel").AutoFocus().
				OnClick(func() { c.confirming.Set(false) })
			components.DialogDangerButton("Restart anyway").Key("update-restart-discard").
				Disabled(func() bool { return c.snapshot().RestartRequested }).
				OnClick(func() { c.restart(true) })
		})
	})
	ui.OnCleanup(func() { c.confirming.Set(false) })
}
