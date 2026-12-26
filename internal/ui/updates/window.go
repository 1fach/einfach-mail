package updates

import (
	"fmt"
	"net/url"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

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

// showRelease makes release the one the window shows. Its notes are read again
// only when their text changed.
func (c *Controller) showRelease(release domainupdates.AvailableUpdate) {
	if text := release.Notes().Text(); text != c.notes.text {
		c.notes = newNoteDisplay(text)
	}
	c.noteRelease = release
}

func (c *Controller) buildNotes() {
	p := theme.Of()
	opts := notesMarkdownOptions(ui.Current())
	ui.ScrollView().Key("update-release-notes").Label("Release notes").
		Style(s.Grow(1), s.MinHeight(theme.Length(68)), s.Background(p.Content), s.Radius(theme.RadiusCard),
			s.BorderWidth(1), s.BorderColor(p.Divider)).
		Children(func() {
			ui.Column().Style(s.Padding(theme.SpaceL), s.Gap(theme.SpaceS)).Children(func() {
				ui.Text("Release notes").Style(s.FontWeight(s.Semibold), s.TextColor(p.Text))
				ui.Show(c.hasNotes, func() {
					ui.Show(c.rendersAsMarkdown, func() {
						// A view takes its text size when it is made, so it is made
						// again when the size changes.
						ui.DynamicOn(theme.Scale, func(float32) {
							markdown.View(c.releaseNotesText, opts).Key("update-release-notes-text")
						})
					}, func() {
						ui.Text(c.plainNotesText).Key("update-release-notes-text").
							Style(s.FontSize(theme.Body), s.LineHeight(theme.LineBody), s.TextColor(p.Text))
					})
				}, func() {
					c.buildNotesMessage("No release notes were provided.")
				})
				ui.Show(c.notesTruncated, func() { c.buildNotesMessage("Release notes were shortened.") })
			})
		})
}

func (c *Controller) buildNotesMessage(message string) {
	ui.Text(message).Style(s.FontSize(theme.Body), s.LineHeight(theme.LineBody), s.TextColor(theme.Of().Text))
}

func (c *Controller) hasNotes() bool { return c.releaseNotesText() != "" }

func (c *Controller) notesTruncated() bool {
	c.rev.Follow()
	return c.noteRelease.Notes().Truncated()
}

func (c *Controller) plainNotesText() string {
	c.rev.Follow()
	return c.notes.plain
}

func (c *Controller) rendersAsMarkdown() bool {
	c.rev.Follow()
	return c.notes.markdown
}

func (c *Controller) releaseNotesText() string {
	c.rev.Follow()
	return c.notes.text
}

// notesMarkdownOptions draw untrusted notes inertly. With no HTML builder, HTML
// shows as its source, and with no image loader, nothing loads from the network
// or the disk. Only an https link opens, in the system browser. Every other
// link, a relative one or one within the notes included, does nothing.
func notesMarkdownOptions(window *ui.Context) *markdown.Options {
	return &markdown.Options{
		OnLink: func(link string) bool {
			openNotesLink(window, link)
			return true
		},
		Theme: &markdown.Theme{
			LineHeight: theme.LineBody,
			Link:       theme.Of().TextAccent,
			Headings:   notesHeadings(),
		},
	}
}

// notesHeadings keep every heading near the size of the text, as the window is
// small. Real notes use level three headings.
func notesHeadings() (headings [6]markdown.HeadingStyle) {
	sizes := [6]float32{1.3, 1.2, 1.1, 1, 1, 1}
	for i, size := range sizes {
		headings[i] = markdown.HeadingStyle{Size: size, Weight: s.Semibold, Top: 0.9, Bottom: 0.4}
	}
	return headings
}

func openNotesLink(window *ui.Context, raw string) {
	if notesLinkAllowed(raw) {
		window.OpenURL(raw)
	}
}

func notesLinkAllowed(raw string) bool {
	link, err := url.Parse(raw)
	return err == nil && link.Scheme == "https" && link.Host != "" && link.User == nil && ui.SafeToOpen(raw)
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
