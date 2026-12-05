package calendar_test

import (
	"context"
	"testing"

	"einfach-mail/internal/application/applicationtest"
	appcalendar "einfach-mail/internal/application/calendar"
)

func TestAllDayEventCreationMarkerSurvivesReopenAsADateRange(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	syncViewDelta(t, env, view)
	creation := applicationtest.AllDayCreation(view, "Synthetic offsite")

	if stage, err := env.cache.StageEventCreation(ctx, creation); err != nil || stage != appcalendar.CreationNewlyStaged {
		t.Fatalf("StageEventCreation(all-day) = (%v, %v), want newly staged", stage, err)
	}
	reopened := env.reopen(t)
	pending, found, err := reopened.PendingEventCreation(ctx, env.accountID)
	if err != nil || !found || pending.IsRejected() {
		t.Fatalf("PendingEventCreation after reopen = (%v, %v, %v)", pending, found, err)
	}
	restored := pending.Creation()
	if restored.ID() != creation.ID() || restored.IsLegacyPending() {
		t.Fatalf("restored creation id/legacy = %v/%v", restored.ID() == creation.ID(), restored.IsLegacyPending())
	}
	want, wantEnd, _ := creation.Draft().Time().AllDay()
	got, gotEnd, allDay := restored.Draft().Time().AllDay()
	if !allDay || got != want || gotEnd != wantEnd {
		t.Fatalf("restored time = (%v, %v, %v), want the all-day dates (%v, %v)", got, gotEnd, allDay, want, wantEnd)
	}
	if restored.Draft().Subject() != creation.Draft().Subject() ||
		restored.Draft().TimeZone() != creation.Draft().TimeZone() ||
		restored.Draft().LocalStart() != creation.Draft().LocalStart() ||
		restored.Draft().LocalEnd() != creation.Draft().LocalEnd() {
		t.Fatal("restored draft lost its subject, zone, or local values")
	}

	if _, err := reopened.StageEventCreation(ctx, creation); err != nil {
		t.Fatalf("restaging the same all-day creation = %v, want an idempotent recovery", err)
	}
	if err := reopened.MarkEventCreationRejected(ctx, creation); err != nil {
		t.Fatalf("MarkEventCreationRejected(all-day) = %v", err)
	}
	if err := reopened.DiscardEventCreation(ctx, creation); err != nil {
		t.Fatalf("DiscardEventCreation(all-day) = %v", err)
	}
	if _, found, err := reopened.PendingEventCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("PendingEventCreation after discard = (%v, %v), want absent", found, err)
	}
}

func TestAllDayEventCreationCommitsAsAnAllDayEvent(t *testing.T) {
	t.Parallel()

	env := newCalendarTestEnv(t)
	ctx := context.Background()
	view := applicationtest.View(env.accountID)
	syncViewDelta(t, env, view)
	creation := applicationtest.AllDayCreation(view, "Synthetic offsite")
	if _, err := env.cache.StageEventCreation(ctx, creation); err != nil {
		t.Fatalf("StageEventCreation: %v", err)
	}
	confirmed := applicationtest.CreatedOccurrence(creation, "created-all-day")
	if err := env.cache.CommitEventCreation(ctx, creation, confirmed); err != nil {
		t.Fatalf("CommitEventCreation: %v", err)
	}
	events, err := env.cache.ListEvents(ctx, view)
	if err != nil || len(events) != 1 || !events[0].Time().IsAllDay() || !events[0].Time().Equal(creation.Draft().Time()) {
		t.Fatalf("ListEvents = (%v, %v), want the all-day event", events, err)
	}
	if _, found, err := env.cache.PendingEventCreation(ctx, env.accountID); err != nil || found {
		t.Fatalf("marker after commit = (%v, %v), want cleared", found, err)
	}
}
