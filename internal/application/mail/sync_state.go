package mail

import (
	"fmt"
	"time"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// SyncState is one folder's fixed cutoff and message delta checkpoint. Its links
// are opaque provider state.
type SyncState struct {
	cutoff             time.Time
	deltaLink          domainshared.Option[domainmail.DeltaLink]
	nextLink           domainshared.Option[domainmail.DeltaLink]
	lastSynchronizedAt domainshared.Option[time.Time]
	fullSyncGeneration domainshared.Option[uint64]
	checkpointRevision uint64
}

type SyncCheckpoint struct {
	Cutoff             time.Time
	DeltaLink          domainshared.Option[domainmail.DeltaLink]
	NextLink           domainshared.Option[domainmail.DeltaLink]
	LastSynchronizedAt domainshared.Option[time.Time]
	FullSyncGeneration domainshared.Option[uint64]
	CheckpointRevision uint64
}

func InitialSyncState(cutoff time.Time) SyncState {
	return SyncState{cutoff: cutoff.UTC()}
}

// RestoreSyncState accepts a replacement with neither link: it has not made its
// first request, which is the folder's initial query. Inconsistent checkpoints
// are appshared.ErrCacheInvalidData.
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

// Cutoff is shared by all the account's mail folders.
func (s SyncState) Cutoff() time.Time { return s.cutoff }

func (s SyncState) DeltaLink() domainshared.Option[domainmail.DeltaLink] { return s.deltaLink }

func (s SyncState) NextLink() domainshared.Option[domainmail.DeltaLink] { return s.nextLink }

func (s SyncState) LastSynchronizedAt() domainshared.Option[time.Time] { return s.lastSynchronizedAt }

func (s SyncState) IsRebuilding() bool { return s.fullSyncGeneration.IsSome() }

func (s SyncState) FullSyncGeneration() domainshared.Option[uint64] { return s.fullSyncGeneration }

func (s SyncState) CheckpointRevision() uint64 { return s.checkpointRevision }

// Request returns None for the folder's initial query.
func (s SyncState) Request() domainshared.Option[domainmail.DeltaLink] {
	if s.nextLink.IsSome() {
		return s.nextLink
	}
	return s.deltaLink
}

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

func (s SyncState) Format(state fmt.State, _ rune) { domainshared.WriteFormatted(state, s.String()) }
