package updates

import (
	"errors"
	"time"

	domainshared "einfach-mail/internal/domain/shared"
)

type AvailableUpdate struct {
	version Version
	notes   ReleaseNotes
	builtAt domainshared.Option[time.Time]
}

func NewAvailableUpdate(current, next Version, notes ReleaseNotes, builtAt domainshared.Option[time.Time]) (AvailableUpdate, error) {
	if current.String() == "" || !next.NewerThan(current) {
		return AvailableUpdate{}, errors.New("update version must be newer than the current version")
	}
	return AvailableUpdate{version: next, notes: notes, builtAt: builtAt}, nil
}

func (u AvailableUpdate) Version() Version                        { return u.version }
func (u AvailableUpdate) Notes() ReleaseNotes                     { return u.notes }
func (u AvailableUpdate) BuiltAt() domainshared.Option[time.Time] { return u.builtAt }

type DownloadProgress struct {
	downloaded int64
	total      int64
}

func NewDownloadProgress(downloaded, total int64) DownloadProgress {
	total = max(total, 0)
	downloaded = max(downloaded, 0)
	if total > 0 {
		downloaded = min(downloaded, total)
	}
	return DownloadProgress{downloaded: downloaded, total: total}
}

func (p DownloadProgress) Downloaded() int64 { return p.downloaded }
func (p DownloadProgress) Total() int64      { return p.total }
func (p DownloadProgress) KnownTotal() bool  { return p.total > 0 }
func (p DownloadProgress) Fraction() float64 {
	if !p.KnownTotal() {
		return 0
	}
	return float64(p.downloaded) / float64(p.total)
}

const DefaultCheckInterval = 24 * time.Hour

type Preferences struct {
	AutomaticChecks bool
	SkippedVersion  domainshared.Option[Version]
	LastCheckAt     domainshared.Option[time.Time]
}

func DefaultPreferences() Preferences { return Preferences{AutomaticChecks: true} }

type CheckTrigger int

const (
	TriggerBackground CheckTrigger = iota
	TriggerManual
)

type OperationKind int

const (
	OperationNone OperationKind = iota
	OperationCheck
	OperationInstall
	OperationRestart
)

type ErrorCategory int

const (
	ErrorNone ErrorCategory = iota
	ErrorDisabled
	ErrorOfflineOrUnavailable
	ErrorInvalidReleaseData
	ErrorSignatureRejected
	ErrorInstallFailed
	ErrorCancelled
	ErrorBusy
	ErrorPreferencesUnavailable
	ErrorRestartBlocked
)

type RestartBlocker int

const (
	RestartAllowed RestartBlocker = iota
	RestartBlockedByActiveWrite
	RestartNeedsDraftConfirmation
	RestartBlockedByNoInstalledUpdate
	RestartFailed
)

type Phase int

const (
	PhaseDisabled Phase = iota
	PhaseIdle
	PhaseChecking
	PhaseUpToDate
	PhaseAvailable
	PhaseDownloading
	PhaseReadyToRestart
	PhaseFailed
)

// Snapshot is a detached value. Changes to a copy cannot affect the workflow.
type Snapshot struct {
	Revision          uint64
	Phase             Phase
	CurrentVersion    Version
	Eligibility       InstallEligibility
	AutomaticChecks   bool
	LastCheckAt       domainshared.Option[time.Time]
	SkippedVersion    domainshared.Option[Version]
	RolledBackVersion domainshared.Option[Version]
	Trigger           CheckTrigger
	Available         domainshared.Option[AvailableUpdate]
	Progress          DownloadProgress
	InstalledVersion  domainshared.Option[Version]
	RestartRequested  bool
	FailedOperation   OperationKind
	Failure           ErrorCategory
}
