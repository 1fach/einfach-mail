use std::sync::Arc;

use einfach_mail_application::{CalendarSession, CalendarWriteReadiness};
use einfach_mail_domain::{AccountProfile, CalendarOccurrence, PendingCalendarEventCreation};
use gpui_kit::{Context, EventEmitter, FocusHandle, Pixels, ScrollHandle, Subscription, Task, px};

use self::state::{AgendaEventKey, CalendarLayout, CalendarStatus};
use super::week::CalendarWeek;
use crate::components::LocalClock;

mod actions;
mod agenda;
mod copy;
mod grid;
mod mini_month;
mod navigation;
mod render;
mod state;
mod sync;
mod time_grid;
mod time_scroll;
mod timeline;

pub(crate) use self::actions::bind_calendar_event_navigation_keys;
#[cfg(test)]
use agenda::display_events;

pub(crate) use navigation::CalendarNavigation;

pub(crate) enum CalendarViewEvent {
    ReviewCalendarWritePermission,
}

pub(crate) struct CalendarView<S: CalendarSession + ?Sized = dyn CalendarSession> {
    profile: AccountProfile,
    session: Arc<S>,
    week: CalendarWeek,
    clock: LocalClock,
    layout: CalendarLayout,
    events: Vec<CalendarOccurrence>,
    pending_creation: Option<PendingCalendarEventCreation>,
    event_list_focus: FocusHandle,
    agenda_scroll: ScrollHandle,
    /// The hours of the grid, which scroll apart from the day headers and the all-day row.
    time_scroll: ScrollHandle,
    /// The pixel size of a rem as of the last render, to turn hours into scroll distances.
    rem_size: Pixels,
    /// Whether the hours still have to open at the working day or the earliest event.
    opening_scroll_pending: bool,
    /// Redraws the now line each minute. It ends when a minute passes without a render.
    now_line_ticker: Option<Task<()>>,
    rendered_since_tick: bool,
    selected_agenda_event: Option<AgendaEventKey>,
    sync_state: Option<einfach_mail_application::CalendarSyncState>,
    write_readiness: CalendarWriteReadiness,
    status: CalendarStatus,
    request_id: u64,
    task: Option<Task<()>>,
    composer_subscription: Option<Subscription>,
}

impl<S> CalendarView<S>
where
    S: CalendarSession + ?Sized + 'static,
{
    pub(crate) fn new(profile: AccountProfile, session: Arc<S>, cx: &mut Context<Self>) -> Self {
        let week = CalendarWeek::for_system(profile.id());
        Self::new_for_week(profile, session, week, cx)
    }

    fn new_for_week(
        profile: AccountProfile,
        session: Arc<S>,
        week: CalendarWeek,
        cx: &mut Context<Self>,
    ) -> Self {
        let mut calendar_view = Self::loading_for_week(profile, session, week, cx);
        calendar_view.refresh(cx);
        calendar_view
    }

    fn loading_for_week(
        profile: AccountProfile,
        session: Arc<S>,
        week: CalendarWeek,
        cx: &mut Context<Self>,
    ) -> Self {
        Self {
            profile,
            session,
            week,
            clock: LocalClock::system(),
            layout: CalendarLayout::Grid,
            events: Vec::new(),
            pending_creation: None,
            event_list_focus: cx.focus_handle().tab_stop(true),
            agenda_scroll: ScrollHandle::new(),
            time_scroll: ScrollHandle::new(),
            rem_size: px(16.),
            opening_scroll_pending: true,
            now_line_ticker: None,
            rendered_since_tick: false,
            selected_agenda_event: None,
            sync_state: None,
            write_readiness: CalendarWriteReadiness::ViewSyncRequired,
            status: CalendarStatus::Idle,
            request_id: 0,
            task: None,
            composer_subscription: None,
        }
    }
}

impl<S> EventEmitter<CalendarViewEvent> for CalendarView<S> where
    S: CalendarSession + ?Sized + 'static
{
}

#[cfg(test)]
mod tests;
