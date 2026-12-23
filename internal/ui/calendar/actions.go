package calendar

import (
	"context"
	"errors"

	appaccount "einfach-mail/internal/application/account"
	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domainaccount "einfach-mail/internal/domain/account"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/ui/components"
)

// canOpenComposer requires a synced week, and no sync may hold the view's
// reservation.
func (v *View) canOpenComposer() bool {
	return v.composer == nil && v.responder == nil && !v.status.active() && v.workflow != nil &&
		v.writeReadiness == appshared.CalendarWriteReady
}

// canCreate lets a saved creation be resolved even without the create
// capability.
func (v *View) canCreate() bool {
	return (v.pendingCreation.IsSome() || v.supports(domainaccount.CalendarActionCreateEvent)) && v.canOpenComposer()
}

// newEventDay falls back to the period's first day when the anchor lies
// outside it, as a weekend does in a work week.
func (v *View) newEventDay() components.Date {
	if v.period.Kind() == PeriodWeek || !v.period.Contains(v.anchor) {
		return v.period.Start()
	}
	return v.anchor
}

func (v *View) OpenCreateComposer() {
	v.commit(func() {
		if !v.canCreate() {
			return
		}
		pending, hasPending := v.pendingCreation.Get()
		_, title := creationAction(pending, hasPending)
		v.openComposer(newCreateComposer(v.period, v.newEventDay(), pending, hasPending, title))
		if !hasPending {
			v.checkOnlineMeetingSupport()
		}
	})
}

// canOpenEvent refuses an invitation from somebody else and a cancelled event:
// they are answered or read, not edited.
func (v *View) canOpenEvent(event domaincalendar.Occurrence) bool {
	allDayOK := !event.Time().IsAllDay() || v.supports(domainaccount.CalendarActionWriteAllDayEvents)
	recurringOK := !event.IsRecurring() || v.supports(domainaccount.CalendarActionWriteRecurringEvents)
	meetingOK := !event.HasAttendees() || v.supports(domainaccount.CalendarActionWriteMeetingInvites)
	editable := event.Reference().IsPrimaryCalendar() && !event.IsMeetingInvitation() && !event.IsCancelled()
	return editable && allDayOK && recurringOK && meetingOK && v.canOpenComposer() &&
		(v.supports(domainaccount.CalendarActionUpdateEvent) || v.supports(domainaccount.CalendarActionDeleteEvent))
}

// OpenEventComposer loads the provider version before showing, changing or
// deleting an event.
func (v *View) OpenEventComposer(event domaincalendar.Occurrence) {
	v.commit(func() {
		if !v.canOpenEvent(event) {
			return
		}
		title := "Calendar event details"
		if v.supports(domainaccount.CalendarActionUpdateEvent) {
			title = "Edit calendar event"
		}
		c := newEditComposer(title)
		if event.IsRecurring() {
			c.phase, c.source = phaseChooseScope, event
			v.openComposer(c)
			return
		}
		v.openComposer(c)
		v.loadOccurrence(event)
	})
}

func (v *View) chooseScope(scope composerScope) {
	v.commit(func() {
		c := v.composer
		if c == nil || c.phase != phaseChooseScope {
			return
		}
		c.scope, c.phase, c.err = scope, phaseLoading, nil
		if scope == scopeSeries {
			c.title = "Edit repeating event"
			v.loadSeries(c)
			return
		}
		c.title = "Edit this occurrence"
		v.loadOccurrence(c.source)
	})
}

func (v *View) loadOccurrence(event domaincalendar.Occurrence) {
	v.checkOnlineMeetingSupport()
	id, workflow, zone := v.composerID, v.workflow, v.period.Zone()
	v.spawn(func(ctx context.Context) func() {
		versioned, err := workflow.LoadVersionedEvent(ctx, event)
		return func() {
			c := v.composerFor(id)
			if c == nil {
				return
			}
			if err != nil {
				c.setFailure(phaseLoadFailed, err)
				return
			}
			c.loadEvent(versioned, zone)
		}
	})
}

func (v *View) loadSeries(c *composer) {
	masterID, ok := c.source.SeriesMasterID().Get()
	if !ok {
		c.setFailure(phaseLoadFailed, appcalendar.ErrInvalidVersionedEvent)
		return
	}
	v.checkOnlineMeetingSupport()
	id, workflow, view, firstDay := v.composerID, v.workflow, c.source.Reference(), v.period.FirstWeekday()
	v.spawn(func(ctx context.Context) func() {
		versioned, err := workflow.LoadVersionedSeriesMaster(ctx, view, masterID)
		return func() {
			c := v.composerFor(id)
			if c == nil {
				return
			}
			if err != nil {
				c.setFailure(phaseLoadFailed, err)
				return
			}
			c.loadSeriesMaster(versioned, firstDay)
		}
	})
}

// checkOnlineMeetingSupport changes nothing on the server.
func (v *View) checkOnlineMeetingSupport() {
	if !v.supports(domainaccount.CalendarActionWriteOnlineMeetings) {
		return
	}
	id, workflow := v.composerID, v.workflow
	v.spawn(func(ctx context.Context) func() {
		support, err := workflow.OnlineMeetingSupport(ctx)
		return func() {
			if c := v.composerFor(id); c != nil {
				c.applyMeetingSupport(support, err)
			}
		}
	})
}

func (v *View) openComposer(c *composer) {
	v.composerID++
	v.composer = c
}

func (v *View) composerFor(id uint64) *composer {
	if v.composer == nil || v.composerID != id {
		return nil
	}
	return v.composer
}

func (v *View) CloseComposer() {
	v.commit(func() {
		if v.composer == nil || v.composer.writeInFlight() {
			return
		}
		v.composer = nil
	})
}

func (v *View) SubmitComposer() {
	v.commit(func() {
		c := v.composer
		if c == nil || !c.canSubmit(v.capabilities()) {
			return
		}
		switch {
		case c.phase == phaseRejectedPending || c.phase == phaseRejectedCleanupFailed:
			v.discardRejectedCreation(c)
		case c.isPending():
			v.checkPendingCreation(c)
		case c.edit && c.scope == scopeSeries:
			v.submitSeriesUpdate(c)
		case c.edit:
			v.submitUpdate(c)
		default:
			v.submitCreation(c)
		}
	})
}

func (v *View) submitCreation(c *composer) {
	creation, draftErr := c.buildCreation(v.period, v.ownAddresses())
	if draftErr != draftOK {
		c.phase, c.draftErr = phaseInvalidDraft, draftErr
		return
	}
	if !c.confirmedToEmail() {
		return
	}
	c.creation, c.phase, c.err = creation, phaseCreating, nil
	id, workflow := v.composerID, v.workflow
	v.spawn(func(ctx context.Context) func() {
		outcome, err := workflow.CreateEvent(ctx, creation)
		conflict := loadConflictingCreation(ctx, workflow, creation, err)
		return func() {
			if c := v.composerFor(id); c != nil {
				c.applyCreation(outcome, err, conflict)
			}
			v.afterCreation(outcome)
		}
	})
}

// afterCreation syncs after a new series, which is not in the cache until the
// period syncs.
func (v *View) afterCreation(outcome appcalendar.CreationOutcome) {
	if outcome.NeedsSync {
		v.SyncWriteRequired()
		return
	}
	v.reloadCachedView()
}

type pendingLookup struct {
	pending domainshared.Option[domaincalendar.PendingEventCreation]
	err     error
}

func loadConflictingCreation(
	ctx context.Context,
	workflow *appcalendar.CalendarWorkflow,
	creation domaincalendar.EventCreation,
	err error,
) pendingLookup {
	if !errors.Is(err, appcalendar.ErrCreationAlreadyPending) {
		return pendingLookup{}
	}
	snapshot, loadErr := workflow.LoadCachedView(ctx, creation.View())
	return pendingLookup{pending: snapshot.PendingCreation, err: loadErr}
}

func (c *composer) applyCreation(outcome appcalendar.CreationOutcome, err error, conflict pendingLookup) {
	switch {
	case errors.Is(err, appcalendar.ErrCreationAlreadyPending):
		c.resolveConflict(conflict)
	case err != nil && creationWasNotDispatched(err):
		c.creation = domaincalendar.EventCreation{}
		c.setFailure(phaseDraftFailed, err)
	default:
		c.applyCreationOutcome(outcome, err)
	}
}

func (c *composer) applyCreationOutcome(outcome appcalendar.CreationOutcome, err error) {
	switch {
	case errors.Is(err, appcalendar.ErrCreationOutcomeUnknown):
		c.setFailure(phaseStillUnresolved, err)
	case err != nil:
		c.setFailure(phaseRecoveryFailed, err)
	case outcome.Kind == appcalendar.CreationCached:
		c.phase, c.err, c.meetingNotEnabled = phaseCreated, nil, outcome.OnlineMeetingNotEnabled
	case outcome.Kind == appcalendar.CreationConfirmedButNotCached:
		c.setFailure(phaseConfirmedNotCached, outcome.CacheErr)
	case outcome.Kind == appcalendar.CreationRejected:
		c.phase, c.err = phaseRejected, outcome.RejectionErr
	default:
		c.setFailure(phaseRejectedCleanupFailed, outcome.CacheErr)
	}
}

// resolveConflict makes the blocking saved creation be resolved before any
// other.
func (c *composer) resolveConflict(conflict pendingLookup) {
	pending, ok := conflict.pending.Get()
	switch {
	case conflict.err != nil:
		c.setFailure(phaseResolutionFailed, conflict.err)
	case !ok:
		c.phase, c.err = phaseResolutionRequired, nil
	case pending.IsRejected():
		c.creation, c.phase, c.err = pending.Creation(), phaseRejectedPending, nil
	default:
		c.creation, c.phase, c.err = pending.Creation(), phasePendingUnresolved, nil
	}
}

// creationWasNotDispatched reports a refusal before the creation was staged or
// sent, which leaves the draft editable.
func creationWasNotDispatched(err error) bool {
	return isCacheError(err) ||
		errors.Is(err, appshared.ErrAccountMismatch) ||
		errors.Is(err, appshared.ErrOperationInProgress) ||
		errors.Is(err, appshared.ErrUnsupportedOperation) ||
		errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired)
}

// checkPendingCreation asks for the saved creation's outcome without creating
// it again.
func (v *View) checkPendingCreation(c *composer) {
	c.phase, c.err = phaseChecking, nil
	id, workflow, creation := v.composerID, v.workflow, c.creation
	v.spawn(func(ctx context.Context) func() {
		outcome, err := workflow.RecoverEventCreation(ctx, creation)
		return func() {
			if c := v.composerFor(id); c != nil {
				c.applyCreationOutcome(outcome, err)
			}
			v.afterCreation(outcome)
		}
	})
}

func (v *View) discardRejectedCreation(c *composer) {
	c.phase, c.err = phaseDiscarding, nil
	id, workflow, creation := v.composerID, v.workflow, c.creation
	v.spawn(func(ctx context.Context) func() {
		err := workflow.DiscardRejectedEventCreation(ctx, creation)
		return func() {
			if c := v.composerFor(id); c != nil {
				if err != nil {
					c.setFailure(phaseRejectedCleanupFailed, err)
				} else {
					c.phase, c.err = phaseRejected, nil
				}
			}
			v.reloadCachedView()
		}
	})
}

func (v *View) submitUpdate(c *composer) {
	update, draftErr := c.buildUpdate(v.period.Zone())
	if draftErr != draftOK {
		c.phase, c.draftErr = phaseEditInvalid, draftErr
		return
	}
	if !c.confirmedToEmail() {
		return
	}
	c.phase, c.err = phaseSubmitting, nil
	id, workflow := v.composerID, v.workflow
	v.spawn(func(ctx context.Context) func() {
		outcome, err := workflow.UpdateEvent(ctx, update)
		return func() {
			if c := v.composerFor(id); c != nil {
				c.applyUpdate(outcome, err)
			}
			v.afterEventWrite(updateNeedsSync(outcome, err))
		}
	})
}

func (c *composer) applyUpdate(outcome appcalendar.UpdateOutcome, err error) {
	switch {
	case err == nil && outcome.CacheErr == nil:
		c.phase, c.err, c.meetingNotEnabled = phaseUpdated, nil, outcome.OnlineMeetingNotEnabled
	case err == nil:
		c.setFailure(phaseUpdatedNotCached, outcome.CacheErr)
	case appshared.OutcomeUnknown(err, appcalendar.ErrUpdateOutcomeUnknown),
		errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation):
		c.setFailure(phaseUpdateUnknown, err)
	default:
		c.setFailure(phaseUpdateFailed, err)
	}
}

func updateNeedsSync(outcome appcalendar.UpdateOutcome, err error) bool {
	if err == nil {
		return outcome.CacheErr != nil
	}
	return appshared.OutcomeUnknown(err, appcalendar.ErrUpdateOutcomeUnknown) ||
		errors.Is(err, appcalendar.ErrEventChanged) ||
		errors.Is(err, appcalendar.ErrInvalidUpdateConfirmation) ||
		errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired)
}

func (v *View) submitSeriesUpdate(c *composer) {
	update, draftErr := c.buildSeriesUpdate()
	if draftErr != draftOK {
		c.phase, c.draftErr = phaseEditInvalid, draftErr
		return
	}
	if !c.confirmedToEmail() {
		return
	}
	c.phase, c.err = phaseSubmitting, nil
	id, workflow := v.composerID, v.workflow
	v.spawn(func(ctx context.Context) func() {
		outcome, err := workflow.UpdateSeriesMaster(ctx, update)
		return func() {
			if c := v.composerFor(id); c != nil {
				c.applySeriesUpdate(outcome, err)
			}
			if err == nil && outcome.NeedsSync {
				v.SyncWriteRequired()
				return
			}
			v.afterEventWrite(seriesUpdateNeedsSync(outcome, err))
		}
	})
}

// ownAddresses are the account user's addresses, which an event cannot invite.
func (v *View) ownAddresses() []domainmail.Recipient { return v.account.Profile.VerifiedSenders() }

// ConfirmInvites sends the confirmed invitations or updates once.
func (v *View) ConfirmInvites() {
	v.commit(func() {
		c := v.composer
		if c == nil {
			return
		}
		// The alert closed itself, clearing confirmInvites, as it returned the choice.
		c.confirmInvites, c.invitesConfirmed = false, true
		v.SubmitComposer()
	})
}

func (v *View) RequestDelete() {
	v.commit(func() {
		if c := v.composer; c != nil && c.canDelete(v.capabilities()) {
			c.confirmDelete = true
		}
	})
}

// ConfirmDelete deletes the loaded event once.
func (v *View) ConfirmDelete() {
	v.commit(func() {
		c := v.composer
		if c == nil {
			return
		}
		c.confirmDelete = false
		if !c.canDelete(v.capabilities()) {
			return
		}
		c.phase, c.err = phaseDeleting, nil
		id, workflow, event, master := v.composerID, v.workflow, c.versioned, c.master
		series := c.scope == scopeSeries
		v.spawn(func(ctx context.Context) func() {
			var (
				outcome appcalendar.DeletionOutcome
				err     error
			)
			if series {
				outcome, err = workflow.DeleteSeriesMaster(ctx, master)
			} else {
				outcome, err = workflow.DeleteEvent(ctx, event)
			}
			return func() {
				if c := v.composerFor(id); c != nil {
					c.applyDeletion(outcome, err)
				}
				v.afterEventWrite(deletionNeedsSync(outcome, err))
			}
		})
	})
}

func (c *composer) applyDeletion(outcome appcalendar.DeletionOutcome, err error) {
	switch {
	case err == nil && outcome.CacheErr == nil:
		c.phase, c.err = phaseDeleted, nil
	case err == nil:
		c.setFailure(phaseDeletedNotCached, outcome.CacheErr)
	case appshared.OutcomeUnknown(err, appcalendar.ErrDeleteOutcomeUnknown):
		c.setFailure(phaseDeleteUnknown, err)
	default:
		c.setFailure(phaseDeleteFailed, err)
	}
}

func deletionNeedsSync(outcome appcalendar.DeletionOutcome, err error) bool {
	if err == nil {
		return outcome.CacheErr != nil
	}
	return appshared.OutcomeUnknown(err, appcalendar.ErrDeleteOutcomeUnknown) ||
		errors.Is(err, appcalendar.ErrEventChanged) ||
		errors.Is(err, appcalendar.ErrCalendarWriteSyncRequired)
}

// afterEventWrite blocks further writes when the outcome is uncertain.
func (v *View) afterEventWrite(syncRequired bool) {
	v.reloadCachedView()
	if syncRequired {
		v.requireAccountSync()
	}
}

func (v *View) ReviewWritePermission() {
	if v.requestPermission != nil {
		v.requestPermission(appaccount.PermissionCalendarReadWrite)
	}
}

func (v *View) selectedEvent(agenda periodAgenda) (displayEvent, bool) {
	key, ok := v.selected.Get()
	if !ok {
		return displayEvent{}, false
	}
	index := agenda.positionOf(key)
	if index == components.NoSelection {
		return displayEvent{}, false
	}
	return agenda.events[index], true
}

func (v *View) drawnOf(key agendaKey) drawnKey {
	agenda := v.periodAgenda()
	if index := agenda.positionOf(key); index != components.NoSelection {
		return agenda.events[index].drawn()
	}
	return drawnKey{agendaKey: key}
}

func (v *View) selectEvent(key agendaKey) {
	v.commit(func() {
		v.selected = domainshared.Some(key)
		v.anchor = key.date
		v.eventFocus.Focus(v.drawnOf(key))
	})
}

func (v *View) navigateEvents(move components.ListNavigation) {
	v.commit(func() {
		agenda := v.periodAgenda()
		current := components.NoSelection
		if key, ok := v.selected.Get(); ok {
			current = agenda.positionOf(key)
		}
		target, ok := move.Target(current, len(agenda.events))
		if !ok {
			return
		}
		v.selectEvent(agenda.events[target].key)
	})
}

func (v *View) openSelectedEvent() {
	v.commit(func() {
		selected, ok := v.selectedEvent(v.periodAgenda())
		if ok {
			v.OpenEventComposer(selected.event)
		}
	})
}
