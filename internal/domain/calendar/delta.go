package calendar

import (
	"fmt"
	"slices"

	"einfach-mail/internal/domain/shared"
)

// DeltaChange is a calendar occurrence added, changed, or removed from a view.
type DeltaChange struct {
	id      shared.EventID
	patch   OccurrencePatch
	removed bool
}

// NewUpsertChange applies sparse fields to a known occurrence, or creates a
// new one when the patch is complete.
func NewUpsertChange(id shared.EventID, patch OccurrencePatch) DeltaChange {
	return DeltaChange{id: id, patch: patch}
}

// NewRemovedChange removes an occurrence from the cached view when it is present.
func NewRemovedChange(id shared.EventID) DeltaChange {
	return DeltaChange{id: id, removed: true}
}

// ID returns the provider-issued event identifier.
func (c DeltaChange) ID() shared.EventID { return c.id }

// Upsert returns the patch of an upsert change and reports whether c is one.
func (c DeltaChange) Upsert() (OccurrencePatch, bool) { return c.patch, !c.removed }

// IsRemoved reports whether c removes the occurrence.
func (c DeltaChange) IsRemoved() bool { return c.removed }

func (c DeltaChange) String() string {
	if c.removed {
		return "Removed{id: " + shared.Redacted + "}"
	}
	return fmt.Sprintf("Upsert{id: %s, patch: %v}", shared.Redacted, c.patch)
}

// Format prints the redacted form for every verb.
func (c DeltaChange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// DeltaLink is an opaque continuation URL returned by a calendar delta response.
//
// The constructor does not validate the URL. The provider must validate it
// against its authority before attaching an access token.
type DeltaLink struct{ value string }

// NewDeltaLink keeps the exact provider-issued URL for persistence or resumption.
func NewDeltaLink(opaque string) DeltaLink { return DeltaLink{value: opaque} }

// Value returns the exact URL that must be sent back to its provider.
func (l DeltaLink) Value() string { return l.value }

func (DeltaLink) String() string { return "DeltaLink(" + shared.Redacted + ")" }

// Format prints the redacted form for every verb.
func (l DeltaLink) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, l.String()) }

// DeltaProgress is whether a delta page has another page or finishes the current sync round.
type DeltaProgress struct {
	link     DeltaLink
	complete bool
}

// NextDeltaPage reports that more changes remain in the current round.
func NextDeltaPage(link DeltaLink) DeltaProgress { return DeltaProgress{link: link} }

// CompletedDeltaRound reports that the round is complete and link starts the next round.
func CompletedDeltaRound(link DeltaLink) DeltaProgress {
	return DeltaProgress{link: link, complete: true}
}

// Link returns the continuation link.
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

// DeltaPage holds the changes and continuation state from one calendar delta response page.
type DeltaPage struct {
	changes  []DeltaChange
	progress DeltaProgress
}

// NewDeltaPage creates a page from validated occurrence changes and cursor progress.
func NewDeltaPage(changes []DeltaChange, progress DeltaProgress) DeltaPage {
	return DeltaPage{changes: slices.Clone(changes), progress: progress}
}

// Changes returns a copy of the changes in this page.
func (p DeltaPage) Changes() []DeltaChange { return slices.Clone(p.changes) }

// Progress returns the page's continuation state.
func (p DeltaPage) Progress() DeltaProgress { return p.progress }

func (p DeltaPage) String() string {
	return fmt.Sprintf("DeltaPage{changes: %v, progress: %v}", p.changes, p.progress)
}

// Format prints the redacted form for every verb.
func (p DeltaPage) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
