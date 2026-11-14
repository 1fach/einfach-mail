use std::{ops::Deref, sync::Arc};

use super::super::super::week::CalendarWeek;
use super::super::{CalendarNavigation, CalendarView, bind_calendar_event_navigation_keys};
use crate::components::LocalClock;
use crate::test_support::calendar::{
    TestCache, TestProvider, draw_calendar_view, profile, workflow_account_id,
};
use crate::test_support::wait_for_ui_condition;
use einfach_mail_application::{CalendarSession, CalendarWorkflow};
use einfach_mail_domain::{AccountProfile, CalendarOccurrence, CalendarViewReference};
use gpui_kit::{
    Context, Entity, IntoElement, Pixels, Render, Size, TestAppContext, VisualTestContext, Window,
    base::Root, div, prelude::*, rems,
};
use jiff::{civil, tz::TimeZone};

pub(super) fn system_calendar_week(week_start: civil::Date, time_zone: TimeZone) -> CalendarWeek {
    CalendarWeek::in_system_zone(profile().id(), week_start, time_zone)
        .expect("synthetic system calendar week is valid")
}

pub(super) fn utc_fallback_calendar_week(week_start: civil::Date) -> CalendarWeek {
    CalendarWeek::in_utc_fallback(profile().id(), week_start)
        .expect("synthetic UTC fallback calendar week is valid")
}

pub(super) fn system_calendar_view(week_start: civil::Date) -> CalendarViewReference {
    system_calendar_week(week_start, TimeZone::UTC)
        .view()
        .clone()
}

/// The calendar view beside its navigation, in the arrangement the workspace gives them.
struct CalendarWorkspace<S: CalendarSession + ?Sized + 'static> {
    navigation: Entity<CalendarNavigation<S>>,
    calendar: Entity<CalendarView<S>>,
}

impl<S: CalendarSession + ?Sized + 'static> Render for CalendarWorkspace<S> {
    fn render(&mut self, _: &mut Window, _: &mut Context<Self>) -> impl IntoElement {
        div()
            .size_full()
            .flex()
            .child(
                div()
                    .w(rems(16.))
                    .h_full()
                    .flex_shrink_0()
                    .child(self.navigation.clone()),
            )
            .child(
                div()
                    .flex_1()
                    .min_w_0()
                    .h_full()
                    .child(self.calendar.clone()),
            )
    }
}

/// Mounts `calendar` with its navigation as the root of a test window.
pub(super) fn calendar_workspace<S: CalendarSession + ?Sized + 'static>(
    calendar: Entity<CalendarView<S>>,
    window: &mut Window,
    cx: &mut Context<Root>,
) -> Root {
    let navigation = cx.new(|cx| CalendarNavigation::new(calendar.clone(), cx));
    let workspace = cx.new(|_| CalendarWorkspace {
        navigation,
        calendar,
    });
    Root::new(workspace, window, cx)
}

pub(super) type TestWorkflow = CalendarWorkflow<TestProvider, TestCache>;

/// Opens a calendar on the UTC week of `week_start` that holds `events`, with a clock fixed at
/// `now`, and waits until it has loaded and drawn.
pub(super) async fn open_week_view(
    cx: &mut TestAppContext,
    profile: AccountProfile,
    events: Vec<CalendarOccurrence>,
    week_start: civil::Date,
    (now, window_size): (civil::DateTime, Size<Pixels>),
) -> (Entity<CalendarView<TestWorkflow>>, &mut VisualTestContext) {
    cx.update(|app| {
        gpui_kit::init(app);
        bind_calendar_event_navigation_keys(app);
    });
    let provider = TestProvider::default();
    provider.allow_calendar_sync();
    let workflow = Arc::new(CalendarWorkflow::new(
        workflow_account_id(),
        provider,
        TestCache::with_events(events),
    ));
    let mut calendar_view = None;
    let window = cx.open_window(window_size, |window, app| {
        let view = app.new(|app| {
            CalendarView::new_for_week(
                profile,
                workflow,
                system_calendar_week(week_start, TimeZone::UTC),
                app,
            )
        });
        calendar_view = Some(view.clone());
        calendar_workspace(view, window, app)
    });
    cx.run_until_parked();
    let context = VisualTestContext::from_window(*window.deref(), cx).into_mut();
    let view = calendar_view.expect("calendar view is created with the test window");
    context.cx.update(|app| {
        view.update(app, |view, _| {
            view.clock = LocalClock::fixed_at(TimeZone::UTC, now);
        });
    });
    wait_for_ui_condition(context, |_, app| !view.read(app).status.is_sync_active()).await;
    draw_calendar_view(context);
    (view, context)
}
