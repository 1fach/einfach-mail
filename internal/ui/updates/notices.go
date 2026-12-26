package updates

import (
	"github.com/egoist/mygo/ui"

	domainupdates "einfach-mail/internal/domain/updates"
	"einfach-mail/internal/ui/components"
	"einfach-mail/internal/ui/theme"
)

func buildNotice(id string, message func() string, tone theme.Tone) {
	ui.Show(func() bool { return message() != "" }, func() {
		components.InfoBar(func() components.InfoBarSpec {
			text := message()
			return components.InfoBarSpec{ID: id, Tone: tone, Message: text, Alert: true, AccessibleLabel: text}
		})
	})
}

func (c *Controller) writeBlockNotice() string {
	state := c.snapshot()
	if state.Phase == domainupdates.PhaseReadyToRestart && c.restartBlocked && !state.RestartRequested {
		return "Wait for the current account, mail, or calendar operation to finish before restarting."
	}
	return ""
}

func (c *Controller) windowError() string {
	state := c.snapshot()
	switch {
	case c.preferenceFailure && state.Available.IsSome():
		return "Could not save your update preference. Try again."
	case c.restartFailed || state.FailedOperation == domainupdates.OperationRestart:
		return "Einfach Mail could not restart."
	case state.FailedOperation == domainupdates.OperationInstall:
		return errorMessage(state.Failure, state.FailedOperation)
	default:
		return ""
	}
}

func errorMessage(category domainupdates.ErrorCategory, operation domainupdates.OperationKind) string {
	switch category {
	case domainupdates.ErrorOfflineOrUnavailable:
		if operation == domainupdates.OperationInstall {
			return "Could not download the update. Check your connection and try again."
		}
		return "Could not check for updates. Check your connection and try again."
	case domainupdates.ErrorInvalidReleaseData:
		return "Could not read the update information."
	case domainupdates.ErrorSignatureRejected:
		return "The update could not be verified and was not installed."
	case domainupdates.ErrorDisabled:
		return "Updates are unavailable for this installation."
	default:
		if operation == domainupdates.OperationCheck {
			return "Could not check for updates. Try again."
		}
		return "The update could not be installed."
	}
}
