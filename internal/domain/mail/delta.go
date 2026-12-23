package mail

import (
	"fmt"
	"slices"

	"einfach-mail/internal/domain/shared"
)

type DeltaChange struct {
	id      shared.MessageID
	patch   MessageMetadataPatch
	removed bool
}

// NewUpsertChange updates a known message, or creates it when patch is complete.
func NewUpsertChange(id shared.MessageID, patch MessageMetadataPatch) DeltaChange {
	return DeltaChange{id: id, patch: patch}
}

// NewRemovedChange removes a message from the folder's local view when it is cached.
func NewRemovedChange(id shared.MessageID) DeltaChange {
	return DeltaChange{id: id, removed: true}
}

func (c DeltaChange) ID() shared.MessageID { return c.id }

func (c DeltaChange) Upsert() (MessageMetadataPatch, bool) { return c.patch, !c.removed }

func (c DeltaChange) IsRemoved() bool { return c.removed }

func (c DeltaChange) String() string {
	if c.removed {
		return fmt.Sprintf("Removed{id: %v}", c.id)
	}
	return fmt.Sprintf("Upsert{id: %v, patch: %v}", c.id, c.patch)
}

func (c DeltaChange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// DeltaLink is an opaque URL from a delta response. Send it back only to the
// provider that created it, after that provider validates it against its
// authority.
type DeltaLink struct{ value string }

func NewDeltaLink(opaque string) DeltaLink { return DeltaLink{value: opaque} }

func (l DeltaLink) Value() string { return l.value }

func (DeltaLink) String() string { return "DeltaLink(" + shared.Redacted + ")" }

func (l DeltaLink) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, l.String()) }

type DeltaProgress struct {
	link     DeltaLink
	complete bool
}

// NextDeltaPage means more changes remain in this sync round.
func NextDeltaPage(link DeltaLink) DeltaProgress { return DeltaProgress{link: link} }

// CompletedDeltaRound means the round is complete and link starts the next one.
func CompletedDeltaRound(link DeltaLink) DeltaProgress {
	return DeltaProgress{link: link, complete: true}
}

func (p DeltaProgress) Link() DeltaLink { return p.link }

func (p DeltaProgress) IsComplete() bool { return p.complete }

func (p DeltaProgress) String() string {
	if p.complete {
		return "Complete(" + shared.Redacted + ")"
	}
	return "Next(" + shared.Redacted + ")"
}

func (p DeltaProgress) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

type DeltaPage struct {
	changes  []DeltaChange
	progress DeltaProgress
}

func NewDeltaPage(changes []DeltaChange, progress DeltaProgress) DeltaPage {
	return DeltaPage{changes: slices.Clone(changes), progress: progress}
}

// Changes returns a copy in provider order.
func (p DeltaPage) Changes() []DeltaChange { return slices.Clone(p.changes) }

// Progress returns the link that must be checkpointed with this page.
func (p DeltaPage) Progress() DeltaProgress { return p.progress }

func (p DeltaPage) String() string {
	return fmt.Sprintf("DeltaPage{changes: %v, progress: %v}", p.changes, p.progress)
}

func (p DeltaPage) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
