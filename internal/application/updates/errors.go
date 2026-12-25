package updates

import (
	"context"
	"errors"
	"fmt"

	domainupdates "einfach-mail/internal/domain/updates"
)

var (
	ErrUpdatesDisabled               = errors.New("updates are disabled")
	ErrOperationInProgress           = errors.New("an update operation is already in progress")
	ErrNoAvailableUpdate             = errors.New("no update is available")
	ErrOfflineOrUnavailable          = errors.New("the update service is unavailable")
	ErrInvalidReleaseData            = errors.New("invalid update release data")
	ErrSignatureRejected             = errors.New("the update signature could not be verified")
	ErrInstallFailed                 = errors.New("the update could not be installed")
	ErrPreferencesUnavailable        = errors.New("update preferences are unavailable")
	ErrPreferencesSyncUncertain      = fmt.Errorf("update preferences were replaced, but directory sync failed: %w", ErrPreferencesUnavailable)
	ErrRestartBlockedByActiveWrite   = errors.New("restart is blocked by an active write")
	ErrRestartNeedsDraftConfirmation = errors.New("restart requires confirmation to discard drafts")
	ErrNoInstalledUpdate             = errors.New("no update is ready for restart")
	ErrRestartFailed                 = errors.New("the app could not restart")
)

func safePreferenceError(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrPreferencesSyncUncertain):
		return ErrPreferencesSyncUncertain
	case errors.Is(err, context.Canceled):
		return context.Canceled
	default:
		return ErrPreferencesUnavailable
	}
}

func ClassifyError(err error) domainupdates.ErrorCategory {
	switch {
	case err == nil:
		return domainupdates.ErrorNone
	case errors.Is(err, context.Canceled):
		return domainupdates.ErrorCancelled
	case errors.Is(err, ErrUpdatesDisabled):
		return domainupdates.ErrorDisabled
	case errors.Is(err, ErrOperationInProgress):
		return domainupdates.ErrorBusy
	case errors.Is(err, ErrInvalidReleaseData):
		return domainupdates.ErrorInvalidReleaseData
	case errors.Is(err, ErrSignatureRejected):
		return domainupdates.ErrorSignatureRejected
	case errors.Is(err, ErrPreferencesUnavailable):
		return domainupdates.ErrorPreferencesUnavailable
	case errors.Is(err, ErrRestartBlockedByActiveWrite), errors.Is(err, ErrRestartNeedsDraftConfirmation),
		errors.Is(err, ErrNoInstalledUpdate), errors.Is(err, ErrRestartFailed):
		return domainupdates.ErrorRestartBlocked
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrOfflineOrUnavailable):
		return domainupdates.ErrorOfflineOrUnavailable
	default:
		return domainupdates.ErrorInstallFailed
	}
}

func safeOperationError(err, fallback error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return ErrOfflineOrUnavailable
	}
	for _, safe := range []error{
		ErrUpdatesDisabled, ErrOperationInProgress, ErrOfflineOrUnavailable,
		ErrInvalidReleaseData, ErrSignatureRejected, ErrInstallFailed, ErrPreferencesUnavailable,
	} {
		if errors.Is(err, safe) {
			return safe
		}
	}
	return fallback
}
