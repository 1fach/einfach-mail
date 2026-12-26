package app

import (
	"errors"
	"testing"

	"github.com/egoist/mygo"

	appaccount "einfach-mail/internal/application/account"
	appshared "einfach-mail/internal/application/shared"
	domainupdates "einfach-mail/internal/domain/updates"
	"einfach-mail/internal/ui/workspace"
)

func newRestartTestSessions() *appaccount.AccountSessionFactory {
	return appaccount.NewAccountSessionFactory(nil, nil)
}

func TestRestartProtectsAPoppedOutComposerInAKeptPane(t *testing.T) {
	rig := newMainWindowCloseRig(t)
	desktop := &desktopUpdates{sessions: newRestartTestSessions(), workspace: rig.ws}
	reservation, blocker := desktop.ReserveRestart(false)
	if blocker != domainupdates.RestartAllowed {
		t.Fatalf("clean workspace blocked restart: %v", blocker)
	}

	rig.compose()
	clickWhenReady(t, rig.tt, "Pop out")
	rig.ws.NavigateTo(workspace.DestinationCalendar)
	waitUntil(t, rig.tt, func() bool { return rig.ws.Destination() == workspace.DestinationCalendar }, "Calendar opened")

	quit := &mygo.QuitEvent{}
	desktop.beforeQuit(quit)
	if !quit.DefaultPrevented() {
		t.Fatal("a composer edited during the queued restart failed to veto quit")
	}
	reservation.Release()
	if held, got := desktop.ReserveRestart(false); got != domainupdates.RestartNeedsDraftConfirmation || held != nil {
		t.Fatalf("unconfirmed pop-out restart got %v", got)
	}
	confirmed, got := desktop.ReserveRestart(true)
	if got != domainupdates.RestartAllowed {
		t.Fatalf("confirmed pop-out restart got %v", got)
	}
	defer confirmed.Release()
	quit = &mygo.QuitEvent{}
	desktop.beforeQuit(quit)
	if quit.DefaultPrevented() || len(rig.popouts.host.snapshot()) != 1 {
		t.Fatal("confirmed restart must leave the pop-out intact until quit")
	}
}

func TestQueuedRestartExcludesAccountChangesBeforeOpeningASession(t *testing.T) {
	sessions := newRestartTestSessions()
	account := sessions.NewAccountWorkflow(nil)
	restart, err := sessions.ReserveRestart()
	if err != nil {
		t.Fatal(err)
	}
	defer restart.Release()
	if err := account.SignOut(t.Context()); !errors.Is(err, appshared.ErrOperationInProgress) {
		t.Fatalf("signed out while restart was queued: %v", err)
	}
}
