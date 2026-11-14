use std::ops::Range;

use einfach_mail_application::CalendarWorkflowError;
use einfach_mail_domain::{CalendarOccurrence, EventId};
use gpui_kit::{Pixels, Rems, rems};
use jiff::civil;

use super::timeline::{EventSpan, TimeLayout};
use crate::components::NavigationPaneMode;

#[derive(Clone, Copy)]
pub(super) enum CalendarStatus {
    Idle,
    LoadingCache,
    Syncing,
    UpToDate,
    Failed(CalendarWorkflowError),
}

impl CalendarStatus {
    pub(super) fn is_sync_active(&self) -> bool {
        match self {
            Self::LoadingCache | Self::Syncing => true,
            Self::Idle | Self::UpToDate | Self::Failed(_) => false,
        }
    }
}

pub(super) struct DisplayEvent<'a> {
    pub(super) event: &'a CalendarOccurrence,
    pub(super) sort_key: EventSortKey,
    /// The time range without a zone, because the view names its zone once.
    pub(super) time_label: String,
    /// The time range with its zone, for the accessible name.
    pub(super) spoken_time_label: String,
    /// What the event occupies on its day, for the time axis.
    pub(super) span: EventSpan,
}

#[derive(Clone, Eq, PartialEq)]
pub(super) struct AgendaEventKey {
    pub(super) date: civil::Date,
    pub(super) event_id: EventId,
}

pub(super) struct AgendaEvent<'a> {
    pub(super) key: AgendaEventKey,
    pub(super) display: DisplayEvent<'a>,
}

/// One day of the week: its date and which events of the flat order fall on it.
#[derive(Clone, Debug, Eq, PartialEq)]
pub(super) struct DayColumn {
    pub(super) date: civil::Date,
    pub(super) is_today: bool,
    /// Indices into [`WeekAgenda::events`]. Events are ordered day by day, so the events of one
    /// day are a contiguous range.
    pub(super) events: Range<usize>,
}

/// The seven days of the week, Monday first.
#[derive(Clone, Debug, Eq, PartialEq)]
pub(super) struct WeekGrid {
    pub(super) days: [DayColumn; 7],
}

/// The week's events in the one order that the keyboard, the screen reader and both layouts
/// share: day by day, then by time. The grid only arranges that order.
pub(super) struct WeekAgenda<'a> {
    pub(super) events: Vec<AgendaEvent<'a>>,
    pub(super) grid: WeekGrid,
    /// Where the grid draws each event. The agenda ignores it.
    pub(super) time: TimeLayout,
}

/// Where the hours of the grid are in being opened at the working day or the earliest event.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum HoursOpening {
    /// The week has not loaded, so the hours do not know where to open.
    Pending,
    /// The hours were scrolled to open at `minute` after midnight and have not been moved since.
    Held { minute: u32 },
    /// The person scrolled or selected an event, so the opening no longer applies.
    Released,
}

/// How the week is laid out.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum CalendarLayout {
    /// Seven day columns side by side.
    Grid,
    /// One column of day headings and events.
    Agenda,
}

/// The narrowest content width that fits seven day columns with readable event titles. Below it
/// the week reads as an agenda. At 44 rem a 760 px window truncated titles to "Team sta".
const GRID_MINIMUM_WIDTH: Rems = rems(50.);

impl CalendarLayout {
    /// The layout for a window `window_width` wide. The navigation pane takes its width first, and
    /// the calendar gets the rest.
    pub(super) fn for_window_width(window_width: Pixels, rem_size: Pixels) -> Self {
        let content_width = NavigationPaneMode::content_width(window_width, rem_size);
        if content_width >= GRID_MINIMUM_WIDTH.to_pixels(rem_size) {
            Self::Grid
        } else {
            Self::Agenda
        }
    }
}

impl WeekAgenda<'_> {
    /// The position of the event identified by `key` in the flat order.
    pub(super) fn position_of(&self, key: &AgendaEventKey) -> Option<usize> {
        self.events.iter().position(|event| &event.key == key)
    }

    /// The index, among the children of the agenda's scrolling listbox, of the child that holds the
    /// event at `event_index`. Each day adds a heading and either its events or one empty caption.
    pub(super) fn agenda_scroll_index(&self, event_index: usize) -> usize {
        let mut children_before = 0;
        for day in &self.grid.days {
            if day.events.contains(&event_index) {
                return children_before + 1 + (event_index - day.events.start);
            }
            children_before += 1 + day.events.len().max(1);
        }
        children_before
    }
}

#[derive(Clone, Copy, Eq, Ord, PartialEq, PartialOrd)]
pub(super) struct EventSortKey {
    pub(super) kind: u8,
    pub(super) seconds: i64,
    pub(super) nanoseconds: i32,
    pub(super) original_index: usize,
}
