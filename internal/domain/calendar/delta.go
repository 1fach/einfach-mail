package calendar

import (
	"fmt"
	"slices"

	"einfach-mail/internal/domain/shared"
)

type deltaChangeKind int

const (
	changeUpsert deltaChangeKind = iota
	changeRemoved
	changeSeriesMaster
	changeSeriesInstance
)

// DeltaChange is an occurrence added, changed, or removed from a view, or a
// series template or instance that the cache resolves into occurrences.
type DeltaChange struct {
	id       shared.EventID
	kind     deltaChangeKind
	patch    OccurrencePatch
	template SeriesTemplatePatch
	instance SeriesInstance
	master   shared.Option[shared.EventID]
}

// NewUpsertChange applies sparse fields to a known occurrence, or creates one
// when the patch is complete.
func NewUpsertChange(id shared.EventID, patch OccurrencePatch) DeltaChange {
	return DeltaChange{id: id, kind: changeUpsert, patch: patch}
}

// NewSeriesExceptionChange upserts an exception of series masterID. It has every
// field of its own and inherits nothing from the template. Providers remove a
// master without naming its exceptions, so the link lets them be removed too.
func NewSeriesExceptionChange(id, masterID shared.EventID, patch OccurrencePatch) DeltaChange {
	return DeltaChange{id: id, kind: changeUpsert, patch: patch, master: shared.Some(masterID)}
}

// NewRemovedChange removes a cached occurrence. Removing a series master also
// removes the series' occurrences and exceptions.
func NewRemovedChange(id shared.EventID) DeltaChange {
	return DeltaChange{id: id, kind: changeRemoved}
}

// NewSeriesMasterChange updates a series template. A series master is never
// shown as an occurrence.
func NewSeriesMasterChange(id shared.EventID, patch SeriesTemplatePatch) DeltaChange {
	return DeltaChange{id: id, kind: changeSeriesMaster, template: patch}
}

// NewSeriesInstanceChange sets the instants of one occurrence. The occurrence
// takes every other field from its series template.
func NewSeriesInstanceChange(id shared.EventID, instance SeriesInstance) DeltaChange {
	return DeltaChange{id: id, kind: changeSeriesInstance, instance: instance}
}

func (c DeltaChange) ID() shared.EventID { return c.id }

func (c DeltaChange) Upsert() (OccurrencePatch, bool) { return c.patch, c.kind == changeUpsert }

func (c DeltaChange) IsRemoved() bool { return c.kind == changeRemoved }

func (c DeltaChange) ExceptionOf() (shared.EventID, bool) { return c.master.Get() }

func (c DeltaChange) SeriesMaster() (SeriesTemplatePatch, bool) {
	return c.template, c.kind == changeSeriesMaster
}

func (c DeltaChange) SeriesInstance() (SeriesInstance, bool) {
	return c.instance, c.kind == changeSeriesInstance
}

func (c DeltaChange) String() string {
	switch c.kind {
	case changeRemoved:
		return "Removed{id: " + shared.Redacted + "}"
	case changeSeriesMaster:
		return fmt.Sprintf("SeriesMaster{id: %s, template: %v}", shared.Redacted, c.template)
	case changeSeriesInstance:
		return fmt.Sprintf("SeriesInstance{id: %s, instance: %v}", shared.Redacted, c.instance)
	default:
		return fmt.Sprintf("Upsert{id: %s, patch: %v}", shared.Redacted, c.patch)
	}
}

func (c DeltaChange) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, c.String()) }

// DeltaLink is an opaque continuation URL from a calendar delta response.
//
// It is not validated here. The provider must validate it against its authority
// before attaching an access token.
type DeltaLink struct{ value string }

func NewDeltaLink(opaque string) DeltaLink { return DeltaLink{value: opaque} }

func (l DeltaLink) Value() string { return l.value }

func (DeltaLink) String() string { return "DeltaLink(" + shared.Redacted + ")" }

func (l DeltaLink) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, l.String()) }

type DeltaProgress struct {
	link     DeltaLink
	complete bool
}

// NextDeltaPage means more changes remain in the current round.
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

func (p DeltaPage) Changes() []DeltaChange { return slices.Clone(p.changes) }

func (p DeltaPage) Progress() DeltaProgress { return p.progress }

func (p DeltaPage) String() string {
	return fmt.Sprintf("DeltaPage{changes: %v, progress: %v}", p.changes, p.progress)
}

func (p DeltaPage) Format(state fmt.State, _ rune) { shared.WriteFormatted(state, p.String()) }
