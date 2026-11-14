use einfach_mail_domain::{CalendarOccurrence, CalendarOccurrenceTime};
use jiff::{Span, Timestamp, civil, tz::TimeZone};
use time::{Date, OffsetDateTime};

use super::super::time::{to_calendar_date, to_timestamp};
use super::CalendarView;
use super::state::{
    AgendaEvent, AgendaEventKey, DayColumn, DisplayEvent, EventSortKey, WeekAgenda, WeekGrid,
};
use super::timeline::{EventSpan, MINUTES_PER_DAY, TimeLayout, minutes_after_midnight};

impl<S> CalendarView<S>
where
    S: einfach_mail_application::CalendarSession + ?Sized + 'static,
{
    pub(super) fn week_agenda(&self) -> WeekAgenda<'_> {
        week_agenda(
            &self.events,
            self.week.start(),
            &self.week.time_zone(),
            self.clock.today(),
        )
    }
}

/// Groups `events` into the seven days that start at `week_start`, ordered day by day and then
/// by time.
pub(super) fn week_agenda<'a>(
    events: &'a [CalendarOccurrence],
    week_start: civil::Date,
    time_zone: &TimeZone,
    today: civil::Date,
) -> WeekAgenda<'a> {
    let mut ordered = Vec::new();
    let days = [0_i64, 1, 2, 3, 4, 5, 6].map(|offset| {
        let date = week_start.saturating_add(Span::new().days(offset));
        let first = ordered.len();
        ordered.extend(
            display_events(events, date, time_zone)
                .into_iter()
                .map(|display| AgendaEvent {
                    key: AgendaEventKey {
                        date,
                        event_id: display.event.id().clone(),
                    },
                    display,
                }),
        );
        DayColumn {
            date,
            is_today: date == today,
            events: first..ordered.len(),
        }
    });
    let spans = ordered
        .iter()
        .map(|event| event.display.span)
        .collect::<Vec<_>>();
    let time = TimeLayout::new(&spans, days.iter().map(|day| day.events.clone()));
    WeekAgenda {
        events: ordered,
        grid: WeekGrid { days },
        time,
    }
}

struct CalendarDayRange {
    date: Date,
    start: Timestamp,
    end: Timestamp,
    time_zone: TimeZone,
}

struct TimedEventDisplayRange {
    sort_start: Timestamp,
    local_start: jiff::Zoned,
    local_end: jiff::Zoned,
    starts_before_day: bool,
    ends_after_day: bool,
    /// Minutes after local midnight, clamped to the day.
    start_minute: u32,
    end_minute: u32,
}

impl CalendarDayRange {
    fn new(date: civil::Date, time_zone: &TimeZone) -> Option<Self> {
        let domain_date = to_calendar_date(date)?;
        let next_date = date.checked_add(Span::new().days(1)).ok()?;
        let start = date.to_zoned(time_zone.clone()).ok()?.timestamp();
        let end = next_date.to_zoned(time_zone.clone()).ok()?.timestamp();
        Some(Self {
            date: domain_date,
            start,
            end,
            time_zone: time_zone.clone(),
        })
    }
}

impl TimedEventDisplayRange {
    fn new(start: OffsetDateTime, end: OffsetDateTime, day: &CalendarDayRange) -> Option<Self> {
        let start = to_timestamp(start)?;
        let end = to_timestamp(end)?;
        if start >= day.end || end <= day.start {
            return None;
        }
        Some(Self {
            sort_start: if start < day.start { day.start } else { start },
            local_start: start.to_zoned(day.time_zone.clone()),
            local_end: end.to_zoned(day.time_zone.clone()),
            starts_before_day: start < day.start,
            ends_after_day: end > day.end,
            start_minute: if start < day.start {
                0
            } else {
                minute_of_day(&start.to_zoned(day.time_zone.clone()))
            },
            end_minute: if end >= day.end {
                MINUTES_PER_DAY
            } else {
                minute_of_day(&end.to_zoned(day.time_zone.clone()))
            },
        })
    }
}

pub(super) fn display_events<'a>(
    events: &'a [CalendarOccurrence],
    date: civil::Date,
    time_zone: &TimeZone,
) -> Vec<DisplayEvent<'a>> {
    let Some(day_range) = CalendarDayRange::new(date, time_zone) else {
        return Vec::new();
    };
    let mut display_events = events
        .iter()
        .enumerate()
        .filter_map(|(index, event)| display_event_for_day(event, index, &day_range))
        .collect::<Vec<_>>();
    display_events.sort_by_key(|display_event| display_event.sort_key);
    display_events
}

/// What one event shows on one day: how it sorts, how its time reads, and what it occupies.
struct EventDayDisplay {
    sort_key: EventSortKey,
    /// The time without a time zone, because the view names its zone once.
    shown: String,
    /// The time with its zone, for the accessible name.
    spoken: String,
    span: EventSpan,
}

fn minute_of_day(time: &jiff::Zoned) -> u32 {
    minutes_after_midnight(time.hour(), time.minute())
}

fn display_event_for_day<'a>(
    event: &'a CalendarOccurrence,
    original_index: usize,
    day: &CalendarDayRange,
) -> Option<DisplayEvent<'a>> {
    let day_display = match event.time() {
        CalendarOccurrenceTime::AllDay {
            start,
            end_exclusive,
        } => all_day_event_display(*start, *end_exclusive, original_index, day)?,
        CalendarOccurrenceTime::Timed { start, end } => {
            timed_event_display(*start, *end, original_index, day)?
        }
    };
    Some(DisplayEvent {
        event,
        sort_key: day_display.sort_key,
        time_label: day_display.shown,
        spoken_time_label: day_display.spoken,
        span: day_display.span,
    })
}

fn all_day_event_display(
    start: Date,
    end_exclusive: Date,
    original_index: usize,
    day: &CalendarDayRange,
) -> Option<EventDayDisplay> {
    if start > day.date || day.date >= end_exclusive {
        return None;
    }
    Some(EventDayDisplay {
        sort_key: EventSortKey {
            kind: 0,
            seconds: 0,
            nanoseconds: 0,
            original_index,
        },
        shown: "All day".to_owned(),
        spoken: "All day".to_owned(),
        span: EventSpan::AllDay,
    })
}

fn timed_event_display(
    start: OffsetDateTime,
    end: OffsetDateTime,
    original_index: usize,
    day: &CalendarDayRange,
) -> Option<EventDayDisplay> {
    let display_range = TimedEventDisplayRange::new(start, end, day)?;
    Some(EventDayDisplay {
        sort_key: EventSortKey {
            kind: 1,
            seconds: display_range.sort_start.as_second(),
            nanoseconds: display_range.sort_start.subsec_nanosecond(),
            original_index,
        },
        shown: timed_event_time_label(&display_range, "%H:%M"),
        spoken: timed_event_time_label(&display_range, "%H:%M %Z"),
        span: EventSpan::Timed {
            start_minute: display_range.start_minute,
            end_minute: display_range.end_minute,
        },
    })
}

fn timed_event_time_label(display_range: &TimedEventDisplayRange, time_format: &str) -> String {
    match (
        display_range.starts_before_day,
        display_range.ends_after_day,
    ) {
        (true, true) => "Continues".to_owned(),
        (true, false) => format!("Until {}", display_range.local_end.strftime(time_format)),
        (false, true) => format!(
            "{} · continues",
            display_range.local_start.strftime(time_format)
        ),
        (false, false) => format!(
            "{}–{}",
            display_range.local_start.strftime(time_format),
            display_range.local_end.strftime(time_format)
        ),
    }
}
