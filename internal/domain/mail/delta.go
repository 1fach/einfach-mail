package mail

import (
	"fmt"
	"slices"

	"einfach-mail/internal/domain/shared"
)

// DeltaChange is one message change returned by a folder's delta query.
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

// ID returns the provider-issued message identifier.
func (c DeltaChange) ID() shared.MessageID { return c.id }

// Upsert returns the patch of an upsert change and reports whether c is one.
func (c DeltaChange) Upsert() (MessageMetadataPatch, bool) { return c.patch, !c.removed }

// IsRemoved reports whether c removes the message.
func (c DeltaChange) IsRemoved() bool { return c.removed }

func (c DeltaChange) String() string {
	if c.removed {
		return fmt.Sprintf("Removed{id: %v}", c.id)
	}
	return fmt.Sprintf("Upsert{id: %v, patch: %v}", c.id, c.patch)
}

// Format prints the redacted form for every verb.
func (c DeltaChange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// DeltaLink is an opaque URL returned by a folder message delta response.
//
// It carries provider state and must only be sent back to the provider that
// created it, after that provider validates it against its authority.
type DeltaLink struct{ value string }

// NewDeltaLink keeps a provider-issued link without inspecting or normalizing it.
func NewDeltaLink(opaque string) DeltaLink { return DeltaLink{value: opaque} }

// Value returns the exact link for persistence or provider resumption.
func (l DeltaLink) Value() string { return l.value }

func (DeltaLink) String() string { return "DeltaLink(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (l DeltaLink) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, l.String()) }

// DeltaProgress is whether a delta response has another page or completed its round.
type DeltaProgress struct {
	link     DeltaLink
	complete bool
}

// NextDeltaPage reports that more changes remain in this sync round.
func NextDeltaPage(link DeltaLink) DeltaProgress { return DeltaProgress{link: link} }

// CompletedDeltaRound reports that the round is complete and link starts the next round.
func CompletedDeltaRound(link DeltaLink) DeltaProgress {
	return DeltaProgress{link: link, complete: true}
}

// Link returns the link to checkpoint with the page.
func (p DeltaProgress) Link() DeltaLink { return p.link }

// IsComplete reports whether this page finished the sync round.
func (p DeltaProgress) IsComplete() bool { return p.complete }

func (p DeltaProgress) String() string {
	if p.complete {
		return "Complete(" + shared.Redacted + ")"
	}
	return "Next(" + shared.Redacted + ")"
}

// Format prints the redacted form for every verb.
func (p DeltaProgress) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }

// DeltaPage holds the changes and continuation state from one delta response page.
type DeltaPage struct {
	changes  []DeltaChange
	progress DeltaProgress
}

// NewDeltaPage creates one provider page without interpreting its opaque link.
func NewDeltaPage(changes []DeltaChange, progress DeltaProgress) DeltaPage {
	return DeltaPage{changes: slices.Clone(changes), progress: progress}
}

// Changes returns a copy of the page's changes in provider order.
func (p DeltaPage) Changes() []DeltaChange { return slices.Clone(p.changes) }

// Progress returns the link that must be checkpointed with this page.
func (p DeltaPage) Progress() DeltaProgress { return p.progress }

func (p DeltaPage) String() string {
	return fmt.Sprintf("DeltaPage{changes: %v, progress: %v}", p.changes, p.progress)
}

// Format prints the redacted form for every verb.
func (p DeltaPage) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
