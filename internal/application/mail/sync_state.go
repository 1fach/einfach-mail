package mail

import (
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SyncState is one folder's fixed cutoff and message delta checkpoint.
//
// Its links are opaque provider state. Format redacts them.
type SyncState struct {
	cutoff             time.Time
	deltaLink          domainshared.Option[domainmail.DeltaLink]
	nextLink           domainshared.Option[domainmail.DeltaLink]
	lastSynchronizedAt domainshared.Option[time.Time]
	fullSyncGeneration domainshared.Option[uint64]
	checkpointRevision uint64
}

// SyncCheckpoint is a persisted folder checkpoint to restore.
type SyncCheckpoint struct {
	Cutoff             time.Time
	DeltaLink          domainshared.Option[domainmail.DeltaLink]
	NextLink           domainshared.Option[domainmail.DeltaLink]
	LastSynchronizedAt domainshared.Option[time.Time]
	FullSyncGeneration domainshared.Option[uint64]
	CheckpointRevision uint64
}

// InitialSyncState returns the state of a folder whose first delta round has
// not started.
func InitialSyncState(cutoff time.Time) SyncState {
	return SyncState{cutoff: cutoff.UTC()}
}

// RestoreSyncState restores a checkpoint read by the persistence boundary.
//
// It returns appshared.ErrCacheInvalidData when a completion time has no
// delta link, a replacement generation is zero, or a replacement has a
// completed delta link but no in-progress link. A replacement with neither link
// has not made its first request: that request is the folder's initial query.
func RestoreSyncState(checkpoint SyncCheckpoint) (SyncState, error) {
	generation, rebuilding := checkpoint.FullSyncGeneration.Get()
	if (checkpoint.LastSynchronizedAt.IsSome() && !checkpoint.DeltaLink.IsSome()) ||
		(rebuilding && (generation == 0 || (!checkpoint.NextLink.IsSome() && checkpoint.DeltaLink.IsSome()))) {
		return SyncState{}, appshared.ErrCacheInvalidData
	}
	return SyncState{
		cutoff:             checkpoint.Cutoff.UTC(),
		deltaLink:          checkpoint.DeltaLink,
		nextLink:           checkpoint.NextLink,
		lastSynchronizedAt: checkpoint.LastSynchronizedAt,
		fullSyncGeneration: checkpoint.FullSyncGeneration,
		checkpointRevision: checkpoint.CheckpointRevision,
	}, nil
}

// Checkpoint returns the values the persistence boundary stores.
func (s SyncState) Checkpoint() SyncCheckpoint {
	return SyncCheckpoint{
		Cutoff:             s.cutoff,
		DeltaLink:          s.deltaLink,
		NextLink:           s.nextLink,
		LastSynchronizedAt: s.lastSynchronizedAt,
		FullSyncGeneration: s.fullSyncGeneration,
		CheckpointRevision: s.checkpointRevision,
	}
}

// Cutoff returns the fixed cutoff shared by the account's mail folders.
func (s SyncState) Cutoff() time.Time { return s.cutoff }

// DeltaLink returns the completed round's link, if one exists.
func (s SyncState) DeltaLink() domainshared.Option[domainmail.DeltaLink] { return s.deltaLink }

// NextLink returns the in-progress page link of an interrupted round, if one exists.
func (s SyncState) NextLink() domainshared.Option[domainmail.DeltaLink] { return s.nextLink }

// LastSynchronizedAt returns when the last complete round committed.
func (s SyncState) LastSynchronizedAt() domainshared.Option[time.Time] { return s.lastSynchronizedAt }

// IsRebuilding reports whether the folder is replacing its cached message snapshot.
func (s SyncState) IsRebuilding() bool { return s.fullSyncGeneration.IsSome() }

// FullSyncGeneration returns the active replacement snapshot generation, if one exists.
func (s SyncState) FullSyncGeneration() domainshared.Option[uint64] { return s.fullSyncGeneration }

// CheckpointRevision returns the revision of the persisted checkpoint.
func (s SyncState) CheckpointRevision() uint64 { return s.checkpointRevision }

// Request returns the link the next delta request resumes from, preferring
// an interrupted round. None means the folder's initial query.
func (s SyncState) Request() domainshared.Option[domainmail.DeltaLink] {
	if s.nextLink.IsSome() {
		return s.nextLink
	}
	return s.deltaLink
}

// IsSynchronized reports whether a complete delta link is committed with no pending page.
func (s SyncState) IsSynchronized() bool { return s.deltaLink.IsSome() && !s.nextLink.IsSome() }

func (s SyncState) String() string {
	return fmt.Sprintf(
		"SyncState{delta_link: %v, next_link: %v, rebuilding: %t, checkpoint_revision: %d}",
		s.deltaLink,
		s.nextLink,
		s.IsRebuilding(),
		s.checkpointRevision,
	)
}

// Format prints the redacted form for every verb.
func (s SyncState) Format(state fmt.State, _ rune) { domainshared.WriteFormatted(state, s.String()) }
