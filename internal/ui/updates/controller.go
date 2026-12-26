// Package updates presents the desktop update workflow in Settings and its own window.
package updates

import (
	"context"
	"errors"
	"time"

	"github.com/egoist/mygo/ui"

	appupdates "einfach-mail/internal/application/updates"
	domainupdates "einfach-mail/internal/domain/updates"
	"einfach-mail/internal/ui/components"
)

type WindowActions struct {
	Show  func()
	Close func()
	// BusyForRestart is a read of the shared reservation registry. The restart
	// request itself always makes the atomic reservation.
	BusyForRestart func() bool
}

// Controller lives with the main window. The Settings page and the standalone
// window both bind to its snapshot on the UI thread.
type Controller struct {
	workflow *appupdates.Workflow
	window   WindowActions
	main     *ui.Context
	ctx      context.Context
	stop     context.CancelFunc
	rev      components.Revision

	state             domainupdates.Snapshot
	noteRelease       domainupdates.AvailableUpdate
	notes             noteDisplay
	busy              bool
	preferenceFailure bool
	restartBlocked    bool
	restartFailed     bool
	draftChanged      bool
	confirming        ui.Signal[bool]
	installCancel     context.CancelFunc
	closed            bool
	stopSchedule      func()
	nextBackgroundTry time.Time
}

func New(options appupdates.Options, window WindowActions) (*Controller, error) {
	c := &Controller{window: window}
	options.OnChange = c.postSnapshot
	workflow, err := appupdates.NewWorkflow(options)
	if err != nil {
		return nil, err
	}
	c.workflow = workflow
	c.state = workflow.Snapshot()
	c.ctx, c.stop = context.WithCancel(context.Background())
	return c, nil
}

func (c *Controller) Attach() {
	c.main = ui.Current()
	ui.OnCleanup(c.Close)
	if c.state.Eligibility.CanSelfUpdate() {
		c.stopSchedule = c.main.After(0, c.backgroundCheck)
	}
}

func (c *Controller) Close() {
	if c.closed {
		return
	}
	c.commit(func() { c.closed = true })
	c.stop()
	if c.stopSchedule != nil {
		c.stopSchedule()
	}
	c.workflow.Close()
}

func (c *Controller) commit(change func()) {
	change()
	c.rev.Bump()
}

func (c *Controller) snapshot() domainupdates.Snapshot {
	c.rev.Follow()
	return c.state
}

func (c *Controller) postSnapshot(snapshot domainupdates.Snapshot) {
	c.main.Post(func() { c.apply(snapshot) })
}

func (c *Controller) apply(snapshot domainupdates.Snapshot) {
	if c.closed || snapshot.Revision <= c.state.Revision {
		return
	}
	c.commit(func() {
		c.state = snapshot
		if snapshot.RestartRequested {
			c.restartFailed = false
		}
		if release, ok := snapshot.Available.Get(); ok {
			c.showRelease(release)
		}
	})
}

func (c *Controller) backgroundCheck() {
	c.stopSchedule = c.main.After(time.Minute, c.backgroundCheck)
	c.tryBackground()
}

func (c *Controller) tryBackground() {
	if c.busy || c.main.Now().Before(c.nextBackgroundTry) || !c.workflow.IsBackgroundCheckDue() {
		return
	}
	c.nextBackgroundTry = c.main.Now().Add(domainupdates.DefaultCheckInterval)
	c.run(c.workflow.CheckIfDue, c.finishCheck)
}

func (c *Controller) run(operation func(context.Context) (domainupdates.Snapshot, error), finish func(error)) {
	if c.closed || c.busy {
		return
	}
	c.commit(func() { c.busy = true })
	go func() {
		snapshot, err := operation(c.ctx)
		c.main.Post(func() {
			if c.closed {
				return
			}
			c.apply(snapshot)
			c.commit(func() { c.busy = false })
			finish(err)
		})
	}()
}

func (c *Controller) finishCheck(err error) {
	c.recordPreferenceError(err)
	if c.state.Phase == domainupdates.PhaseAvailable {
		c.window.Show()
	}
}

func (c *Controller) recordPreferenceError(err error) {
	c.commit(func() { c.preferenceFailure = errors.Is(err, appupdates.ErrPreferencesUnavailable) })
}

func (c *Controller) install() {
	if c.busy || c.closed {
		return
	}
	ctx, cancel := context.WithCancel(c.ctx)
	c.commit(func() {
		c.installCancel = cancel
		c.preferenceFailure = false
	})
	c.run(func(context.Context) (domainupdates.Snapshot, error) {
		defer cancel()
		return c.workflow.Install(ctx)
	}, func(error) {
		c.commit(func() { c.installCancel = nil })
	})
}

func (c *Controller) CancelDownload() {
	if c.installCancel != nil {
		c.installCancel()
	}
}

func (c *Controller) later() {
	if c.state.Phase == domainupdates.PhaseAvailable {
		if snapshot, err := c.workflow.RemindLater(); err == nil {
			c.apply(snapshot)
		}
	}
	c.window.Close()
}

func (c *Controller) skip() {
	c.run(c.workflow.SkipAvailable, func(err error) {
		c.recordPreferenceError(err)
		if !c.state.Available.IsSome() {
			c.window.Close()
		}
	})
}

// PromptRestartAgain asks for consent to the draft that vetoed a queued restart.
func (c *Controller) PromptRestartAgain() {
	c.commit(func() { c.draftChanged = true })
	c.confirming.Set(true)
}

func (c *Controller) restart(confirm bool) {
	c.confirming.Set(false)
	if c.busy || c.state.RestartRequested {
		return
	}
	blocker, _ := c.workflow.RequestRestart(confirm)
	c.apply(c.workflow.Snapshot())
	switch blocker {
	case domainupdates.RestartNeedsDraftConfirmation:
		c.commit(func() { c.draftChanged = confirm })
		c.confirming.Set(true)
	case domainupdates.RestartBlockedByActiveWrite:
		c.commit(func() { c.restartBlocked = true })
	case domainupdates.RestartFailed, domainupdates.RestartBlockedByNoInstalledUpdate:
		c.commit(func() { c.restartFailed = true })
	}
}

func (c *Controller) watchRestartBlocker() {
	view := ui.Current()
	var cancel func()
	var refresh func()
	refresh = func() {
		blocked := !c.state.RestartRequested && c.window.BusyForRestart()
		if blocked != c.restartBlocked {
			c.commit(func() { c.restartBlocked = blocked })
		}
		cancel = view.After(250*time.Millisecond, refresh)
	}
	cancel = view.After(0, refresh)
	ui.OnCleanup(func() { cancel() })
}
