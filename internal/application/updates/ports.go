package updates

import (
	"context"

	domainshared "einfach-mail/internal/domain/shared"
	domainupdates "einfach-mail/internal/domain/updates"
)

type PendingRelease interface {
	Release() domainupdates.AvailableUpdate
	Install(ctx context.Context, onProgress func(domainupdates.DownloadProgress)) error
}

type Backend interface {
	CurrentVersion() domainupdates.Version
	Eligibility() domainupdates.InstallEligibility
	ConsumeRolledBackVersion() domainshared.Option[domainupdates.Version]
	Check(ctx context.Context) (PendingRelease, error)
	// Relaunch calls onCanceled at most once, only if this attempt ends without quitting.
	Relaunch(onCanceled func()) error
}

type PreferencesStore interface {
	Load(ctx context.Context) (domainupdates.Preferences, error)
	Save(ctx context.Context, prefs domainupdates.Preferences) error
}

type RestartReservation interface {
	Release()
}

type RestartGuard interface {
	ReserveRestart(confirmDiscardDrafts bool) (RestartReservation, domainupdates.RestartBlocker)
}
