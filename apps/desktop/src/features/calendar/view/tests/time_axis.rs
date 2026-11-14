use std::time::Duration;

use einfach_mail_domain::CalendarOccurrence;
use gpui_kit::{Bounds, Pixels, Role, Size};

use super::super::agenda::week_agenda;
use super::super::state::WeekAgenda;
use super::super::timeline::{Placement, TimedPlacement, reveal_scroll};
use super::support::{TestWorkflow, open_week_view};
use super::*;
use crate::components::LocalClock;
use crate::test_support::calendar::all_day_event_with_id;

fn january(day: i8) -> civil::Date {
    civil::date(2030, 1, day)
}

/// The UTC instant of a wall-clock time in `zone`.
fn instant_in(zone: &str, wall_clock: civil::DateTime) -> time::OffsetDateTime {
    let zone = TimeZone::get(zone).expect("the synthetic IANA zone exists in Linux zoneinfo");
    let timestamp = wall_clock
        .to_zoned(zone)
        .expect("the synthetic wall-clock time exists in the zone")
        .timestamp();
    time::OffsetDateTime::from_unix_timestamp(timestamp.as_second())
        .expect("the synthetic instant is in range")
}

fn utc_instant(date: civil::Date, hour: i8, minute: i8) -> time::OffsetDateTime {
    instant_in("UTC", date.at(hour, minute, 0, 0))
}

/// A timed event on one day of the synthetic week, from `start` to `end` as (hour, minute).
fn timed_on(
    id: &str,
    day: i8,
    start: (i8, i8),
    end: (i8, i8),
) -> einfach_mail_domain::CalendarOccurrence {
    timed_event_with_id(
        id,
        utc_instant(january(day), start.0, start.1),
        utc_instant(january(day), end.0, end.1),
    )
}

fn utc_week(events: &[CalendarOccurrence]) -> WeekAgenda<'_> {
    week_agenda(events, january(7), &TimeZone::UTC, january(9))
}

fn placement_of(agenda: &WeekAgenda<'_>, date: civil::Date, id: &str) -> Placement {
    let index = agenda
        .events
        .iter()
        .position(|event| event.key.date == date && event.key.event_id.as_str() == id)
        .unwrap_or_else(|| panic!("{id} is listed on {date}"));
    agenda
        .time
        .placement(index)
        .expect("every listed event has a placement")
}

fn block(top_minutes: u32, height_minutes: u32, lane: u32, lanes: u32) -> Placement {
    Placement::Timed(TimedPlacement {
        top_minutes,
        height_minutes,
        lane,
        lanes,
    })
}

#[test]
fn timed_events_are_placed_and_sized_by_their_time() {
    let events = [
        timed_on("morning", 7, (9, 0), (9, 30)),
        timed_on("afternoon", 7, (14, 0), (15, 30)),
    ];
    let agenda = utc_week(&events);

    assert_eq!(
        placement_of(&agenda, january(7), "morning"),
        block(9 * 60, 30, 0, 1)
    );
    assert_eq!(
        placement_of(&agenda, january(7), "afternoon"),
        block(14 * 60, 90, 0, 1)
    );
}

#[test]
fn two_overlapping_events_share_the_width_of_their_day() {
    let events = [
        timed_on("first", 8, (9, 0), (10, 0)),
        timed_on("second", 8, (9, 30), (10, 30)),
    ];
    let agenda = utc_week(&events);

    assert_eq!(
        placement_of(&agenda, january(8), "first"),
        block(540, 60, 0, 2)
    );
    assert_eq!(
        placement_of(&agenda, january(8), "second"),
        block(570, 60, 1, 2)
    );
}

#[test]
fn three_overlapping_events_take_three_lanes_and_a_later_event_takes_the_full_width() {
    let events = [
        timed_on("a", 8, (9, 0), (11, 0)),
        timed_on("b", 8, (9, 30), (10, 30)),
        timed_on("c", 8, (10, 0), (10, 45)),
        timed_on("later", 8, (13, 0), (14, 0)),
    ];
    let agenda = utc_week(&events);

    let lanes = ["a", "b", "c"].map(|id| placement_of(&agenda, january(8), id));
    assert_eq!(
        lanes,
        [
            block(540, 120, 0, 3),
            block(570, 60, 1, 3),
            block(600, 45, 2, 3)
        ]
    );
    assert_eq!(
        placement_of(&agenda, january(8), "later"),
        block(780, 60, 0, 1)
    );
}

#[test]
fn events_that_end_when_the_next_starts_do_not_share_lanes() {
    let events = [
        timed_on("first", 8, (9, 0), (9, 30)),
        timed_on("second", 8, (9, 30), (10, 0)),
    ];
    let agenda = utc_week(&events);

    assert_eq!(
        placement_of(&agenda, january(8), "first"),
        block(540, 30, 0, 1)
    );
    assert_eq!(
        placement_of(&agenda, january(8), "second"),
        block(570, 30, 0, 1)
    );
}

#[test]
fn a_lane_is_reused_once_its_event_has_ended() {
    let events = [
        timed_on("long", 8, (9, 0), (11, 0)),
        timed_on("short", 8, (9, 30), (10, 0)),
        timed_on("after-short", 8, (10, 0), (10, 30)),
    ];
    let agenda = utc_week(&events);

    let lanes =
        ["long", "short", "after-short"].map(|id| match placement_of(&agenda, january(8), id) {
            Placement::Timed(timed) => (timed.lane, timed.lanes),
            Placement::AllDay { .. } => panic!("{id} is timed"),
        });
    assert_eq!(lanes, [(0, 2), (1, 2), (1, 2)]);
}

#[test]
fn short_events_are_drawn_with_a_readable_height_inside_their_day() {
    let events = [
        timed_on("five-minutes", 8, (9, 0), (9, 5)),
        timed_on("last-minutes", 8, (23, 50), (23, 55)),
    ];
    let agenda = utc_week(&events);

    assert_eq!(
        placement_of(&agenda, january(8), "five-minutes"),
        block(540, 30, 0, 1)
    );
    assert_eq!(
        placement_of(&agenda, january(8), "last-minutes"),
        block(1410, 30, 0, 1),
        "an event at the end of the day moves up so that its block stays inside the day"
    );
}

#[test]
fn all_day_events_take_rows_of_the_all_day_row_and_leave_the_hours() {
    let events = [
        timed_on("meeting", 9, (9, 0), (10, 0)),
        all_day_event_with_id(
            "trip",
            Date::from_calendar_date(2030, Month::January, 9).expect("synthetic date"),
            2,
        ),
        all_day_event_with_id(
            "holiday",
            Date::from_calendar_date(2030, Month::January, 9).expect("synthetic date"),
            1,
        ),
    ];
    let agenda = utc_week(&events);

    assert_eq!(
        placement_of(&agenda, january(9), "trip"),
        Placement::AllDay { row: 0 }
    );
    assert_eq!(
        placement_of(&agenda, january(9), "holiday"),
        Placement::AllDay { row: 1 }
    );
    assert_eq!(
        placement_of(&agenda, january(10), "trip"),
        Placement::AllDay { row: 0 },
        "a multi-day event shows on each of its days"
    );
    assert_eq!(
        placement_of(&agenda, january(9), "meeting"),
        block(540, 60, 0, 1),
        "all-day events do not take lanes from timed events"
    );
    assert_eq!(agenda.time.all_day_rows(), 2);
    let wednesday_order = agenda.grid.days[2]
        .events
        .clone()
        .map(|index| agenda.events[index].key.event_id.as_str().to_owned())
        .collect::<Vec<_>>();
    assert_eq!(
        wednesday_order,
        ["trip", "holiday", "meeting"],
        "the flat order lists the all-day row before the hours"
    );
}

#[test]
fn an_event_that_crosses_midnight_is_clamped_to_each_day() {
    let events = [
        timed_event_with_id(
            "multi-day",
            utc_instant(january(10), 20, 0),
            utc_instant(january(13), 4, 0),
        ),
        timed_event_with_id(
            "night-shift",
            utc_instant(january(7), 22, 0),
            utc_instant(january(8), 2, 0),
        ),
    ];
    let agenda = utc_week(&events);

    assert_eq!(
        placement_of(&agenda, january(7), "night-shift"),
        block(1320, 120, 0, 1),
        "the first day runs to midnight"
    );
    assert_eq!(
        placement_of(&agenda, january(8), "night-shift"),
        block(0, 120, 0, 1),
        "the second day starts at midnight"
    );
    assert_eq!(
        placement_of(&agenda, january(10), "multi-day"),
        block(1200, 240, 0, 1)
    );
    for middle_day in [11, 12] {
        assert_eq!(
            placement_of(&agenda, january(middle_day), "multi-day"),
            block(0, 1440, 0, 1),
            "a day between the start and the end is filled"
        );
    }
    assert_eq!(
        placement_of(&agenda, january(13), "multi-day"),
        block(0, 240, 0, 1)
    );
}

#[test]
fn events_follow_the_wall_clock_on_the_day_the_clocks_go_forward() {
    let zone = TimeZone::get("America/New_York").expect("the synthetic IANA zone exists");
    let sunday = civil::date(2030, 3, 10);
    let events = [
        timed_event_with_id(
            "over-the-gap",
            instant_in("America/New_York", sunday.at(1, 30, 0, 0)),
            instant_in("America/New_York", sunday.at(3, 30, 0, 0)),
        ),
        timed_event_with_id(
            "after-the-gap",
            instant_in("America/New_York", sunday.at(4, 0, 0, 0)),
            instant_in("America/New_York", sunday.at(5, 0, 0, 0)),
        ),
    ];
    let agenda = week_agenda(&events, civil::date(2030, 3, 4), &zone, sunday);

    assert_eq!(
        placement_of(&agenda, sunday, "over-the-gap"),
        block(90, 120, 0, 1),
        "01:30 to 03:30 on the wall clock, though only an hour passes"
    );
    assert_eq!(
        placement_of(&agenda, sunday, "after-the-gap"),
        block(4 * 60, 60, 0, 1),
        "04:00 is the fourth hour row, not the third that UTC would give"
    );
}

#[test]
fn events_follow_the_wall_clock_on_the_day_the_clocks_go_back() {
    let zone = TimeZone::get("America/New_York").expect("the synthetic IANA zone exists");
    let sunday = civil::date(2030, 11, 3);
    let events = [
        timed_event_with_id(
            "repeated-hour",
            instant_in("America/New_York", sunday.at(0, 15, 0, 0)),
            instant_in("America/New_York", sunday.at(1, 15, 0, 0)),
        ),
        timed_event_with_id(
            "across-the-repeat",
            instant_in("America/New_York", sunday.at(1, 30, 0, 0)),
            instant_in("America/New_York", sunday.at(1, 30, 0, 0)) + time::Duration::hours(1),
        ),
        timed_event_with_id(
            "morning",
            instant_in("America/New_York", sunday.at(5, 0, 0, 0)),
            instant_in("America/New_York", sunday.at(6, 0, 0, 0)),
        ),
    ];
    let agenda = week_agenda(&events, civil::date(2030, 10, 28), &zone, sunday);

    assert_eq!(
        placement_of(&agenda, sunday, "repeated-hour"),
        block(15, 60, 0, 1)
    );
    assert_eq!(
        placement_of(&agenda, sunday, "across-the-repeat"),
        block(90, 30, 0, 1),
        "an event from 01:30 to 01:30 on the wall clock still gets a readable block"
    );
    assert_eq!(
        placement_of(&agenda, sunday, "morning"),
        block(300, 60, 0, 1),
        "05:00 on the wall clock is the fifth hour row, not the sixth that UTC would give"
    );
}

#[test]
fn the_week_opens_at_the_working_day_or_at_the_earliest_event() {
    let opening = |events: &[CalendarOccurrence]| utc_week(events).time.opening_minute();

    assert_eq!(opening(&[]), 7 * 60 + 30, "an empty week opens at 08:00");
    assert_eq!(
        opening(&[timed_on("noon", 8, (12, 0), (13, 0))]),
        7 * 60 + 30,
        "later events do not move the opening"
    );
    assert_eq!(
        opening(&[
            timed_on("noon", 8, (12, 0), (13, 0)),
            timed_on("early", 9, (5, 0), (5, 30)),
        ]),
        4 * 60 + 30,
        "an event before the working day moves the opening up"
    );
    assert_eq!(opening(&[timed_on("midnight", 8, (0, 10), (0, 40))]), 0);
}

#[test]
fn revealing_scrolls_the_least_distance() {
    let top = |pixels: f32| px(pixels);
    let reveal = |scrolled, from, to| reveal_scroll(top(scrolled), top(from), top(to), top(300.));

    assert_eq!(reveal(100., 150., 200.), top(100.), "already visible");
    assert_eq!(reveal(100., 50., 80.), top(50.), "above: line up its top");
    assert_eq!(
        reveal(100., 350., 420.),
        top(120.),
        "below: line up its bottom"
    );
    assert_eq!(
        reveal(0., 100., 500.),
        top(100.),
        "taller than the viewport"
    );
    assert_eq!(
        reveal_scroll(top(40.), top(900.), top(950.), px(0.)),
        top(40.),
        "an unmeasured viewport leaves the scroll alone"
    );
}

fn grid_window() -> Size<Pixels> {
    size(px(1280.), px(800.))
}

async fn open_grid(
    cx: &mut TestAppContext,
    events: Vec<CalendarOccurrence>,
    now: civil::DateTime,
) -> (Entity<CalendarView<TestWorkflow>>, &mut VisualTestContext) {
    open_week_view(cx, profile(), events, january(7), (now, grid_window())).await
}

fn wednesday_afternoon() -> civil::DateTime {
    january(9).at(14, 30, 0, 0)
}

/// A selector built from test data. The few that a test builds live until the process ends.
fn selector(selector: String) -> &'static str {
    Box::leak(selector.into_boxed_str())
}

fn bounds_of(context: &mut VisualTestContext, selector: &'static str) -> Bounds<Pixels> {
    context
        .debug_bounds(selector)
        .unwrap_or_else(|| panic!("{selector} is drawn"))
}

fn event_bounds(context: &mut VisualTestContext, day: i8, id: &str) -> Bounds<Pixels> {
    bounds_of(
        context,
        selector(format!("calendar-event-row-2030-01-{day:02}-{id}")),
    )
}

fn hour_line_y(context: &mut VisualTestContext, hour: u8) -> Pixels {
    bounds_of(context, selector(format!("calendar-hour-label-{hour:02}")))
        .center()
        .y
}

fn hour_height(context: &mut VisualTestContext) -> Pixels {
    hour_line_y(context, 10) - hour_line_y(context, 9)
}

fn assert_close(actual: Pixels, expected: Pixels, what: &str) {
    assert!(
        (actual - expected).abs() <= px(3.),
        "{what}: expected about {expected:?}, found {actual:?}"
    );
}

#[gpui_kit::test]
async fn hours_are_labelled_on_a_24_hour_axis_that_holds_no_options(cx: &mut TestAppContext) {
    let events = vec![timed_on("meeting", 7, (9, 0), (10, 0))];
    let (_, context) = open_grid(cx, events, wednesday_afternoon()).await;

    let hour = hour_height(context);
    for label_hour in 1..23 {
        assert_close(
            hour_line_y(context, label_hour + 1) - hour_line_y(context, label_hour),
            hour,
            "the labels are one hour apart",
        );
    }
    assert!(
        context.debug_bounds("calendar-hour-label-00").is_none(),
        "midnight is the top edge and has no label"
    );
    let first_day = bounds_of(context, "calendar-day-header-2030-01-07");
    assert!(
        bounds_of(context, "calendar-hour-label-09").right() <= first_day.left() + px(1.),
        "the axis sits left of the first day"
    );
    let (listboxes, options) = context.update(|window, _| {
        (
            window.find_all_by_role(Role::ListBox).len(),
            window.find_all_by_role(Role::ListBoxOption).len(),
        )
    });
    assert_eq!((listboxes, options), (1, 1), "only the event is an option");
}

#[gpui_kit::test]
async fn timed_events_are_drawn_where_their_time_is_on_the_axis(cx: &mut TestAppContext) {
    let events = vec![
        timed_on("morning", 7, (9, 0), (9, 30)),
        timed_on("afternoon", 7, (14, 0), (15, 30)),
    ];
    let (_, context) = open_grid(cx, events, wednesday_afternoon()).await;

    let hour = hour_height(context);
    let morning = event_bounds(context, 7, "morning");
    let afternoon = event_bounds(context, 7, "afternoon");
    assert_close(
        morning.top() - hour_line_y(context, 9),
        px(1.),
        "09:00 starts at the 09:00 line",
    );
    assert_close(
        afternoon.top() - hour_line_y(context, 14),
        px(1.),
        "14:00 starts at the 14:00 line",
    );
    assert_close(
        afternoon.size.height + px(2.),
        hour * 1.5,
        "an hour and a half is as tall as one and a half hours",
    );
    assert_close(
        morning.size.height + px(2.),
        hour * 0.5,
        "half an hour is as tall as half an hour",
    );
    let day = bounds_of(context, "calendar-day-header-2030-01-07");
    assert!(
        morning.left() >= day.left() && morning.right() <= day.right(),
        "the event stays inside the column of its day"
    );
}

#[gpui_kit::test]
async fn overlapping_events_are_drawn_side_by_side(cx: &mut TestAppContext) {
    let events = vec![
        timed_on("a", 8, (10, 0), (11, 0)),
        timed_on("b", 8, (10, 30), (11, 30)),
        timed_on("c", 8, (10, 45), (11, 15)),
        timed_on("alone", 8, (13, 0), (14, 0)),
    ];
    let (_, context) = open_grid(cx, events, wednesday_afternoon()).await;

    let [a, b, c] = ["a", "b", "c"].map(|id| event_bounds(context, 8, id));
    assert!(
        a.right() <= b.left() + px(1.) && b.right() <= c.left() + px(1.),
        "overlapping events sit in lanes from left to right; a={a:?}, b={b:?}, c={c:?}"
    );
    assert_close(a.size.width, b.size.width, "the lanes are equally wide");
    let alone = event_bounds(context, 8, "alone");
    assert_close(
        alone.size.width + px(2.),
        (a.size.width + px(2.)) * 3.,
        "an event that overlaps nothing takes the whole day",
    );
    let day = bounds_of(context, "calendar-day-header-2030-01-08");
    assert!(
        a.left() >= day.left() && c.right() <= day.right(),
        "the lanes stay inside their day"
    );
}

#[gpui_kit::test]
async fn all_day_events_sit_in_a_row_above_the_hours(cx: &mut TestAppContext) {
    let events = vec![
        timed_on("meeting", 9, (9, 0), (10, 0)),
        all_day_event_with_id(
            "trip",
            Date::from_calendar_date(2030, Month::January, 10).expect("synthetic date"),
            2,
        ),
    ];
    let (_, context) = open_grid(cx, events, wednesday_afternoon()).await;

    let row = bounds_of(context, "calendar-all-day-row");
    let hours = bounds_of(context, "calendar-time-scroll");
    assert!(
        row.bottom() <= hours.top() + px(1.),
        "the all-day row is above the hours; row={row:?}, hours={hours:?}"
    );
    for day in [10, 11] {
        let chip = event_bounds(context, day, "trip");
        let header = bounds_of(
            context,
            selector(format!("calendar-day-header-2030-01-{day}")),
        );
        assert!(
            chip.top() >= row.top() && chip.bottom() <= row.bottom(),
            "the chip of January {day} is inside the all-day row"
        );
        assert!(
            chip.left() >= header.left() && chip.right() <= header.right(),
            "the chip of January {day} is under its day"
        );
    }
    let options = context.update(|window, _| window.find_all_by_role(Role::ListBoxOption).len());
    assert_eq!(options, 3, "the meeting and the trip on its two days");
}

#[gpui_kit::test]
async fn the_now_line_marks_the_time_in_todays_column(cx: &mut TestAppContext) {
    let (view, context) = open_grid(cx, Vec::new(), wednesday_afternoon()).await;

    let line = bounds_of(context, "calendar-now-line");
    let expected = (hour_line_y(context, 14) + hour_line_y(context, 15)) / 2.;
    assert_close(
        line.center().y,
        expected,
        "14:30 is between 14:00 and 15:00",
    );
    let today = bounds_of(context, "calendar-day-header-2030-01-09");
    assert!(
        line.left() >= today.left() - px(1.) && line.right() <= today.right() + px(1.),
        "the line crosses today's column only; line={line:?}, today={today:?}"
    );

    view.update(context, |view, cx| view.change_week(1, cx));
    wait_for_ui_condition(context, |_, app| !view.read(app).status.is_sync_active()).await;
    draw_calendar_view(context);
    assert!(
        context.debug_bounds("calendar-now-line").is_none(),
        "another week has no today"
    );
}

#[gpui_kit::test]
async fn the_now_line_follows_the_clock(cx: &mut TestAppContext) {
    let (view, context) = open_grid(cx, Vec::new(), wednesday_afternoon()).await;
    view.update(context, |_, cx| cx.notify());
    draw_calendar_view(context);

    view.update(context, |view, _| {
        view.clock = LocalClock::fixed_at(TimeZone::UTC, january(9).at(15, 0, 0, 0));
    });
    context.cx.executor().advance_clock(Duration::from_secs(60));
    context.run_until_parked();
    draw_calendar_view(context);
    let line = bounds_of(context, "calendar-now-line");
    assert_close(
        line.center().y,
        hour_line_y(context, 15),
        "the line moved to 15:00 on the next tick",
    );
}

#[gpui_kit::test]
async fn the_hours_open_at_the_working_day_or_the_earliest_event(cx: &mut TestAppContext) {
    let (_, context) = open_grid(
        cx,
        vec![timed_on("meeting", 8, (11, 0), (12, 0))],
        wednesday_afternoon(),
    )
    .await;
    let hours = bounds_of(context, "calendar-time-scroll");
    let hour = hour_height(context);
    let padding = px(8.);
    assert_close(
        hour_line_y(context, 8) - hours.top(),
        padding + hour / 2.,
        "08:00 is half an hour below the top when the week has nothing earlier",
    );
}

#[gpui_kit::test]
async fn the_hours_open_above_an_event_earlier_than_the_working_day(cx: &mut TestAppContext) {
    let (_, context) = open_grid(
        cx,
        vec![timed_on("early", 8, (5, 0), (5, 30))],
        wednesday_afternoon(),
    )
    .await;
    let hours = bounds_of(context, "calendar-time-scroll");
    let hour = hour_height(context);
    assert_close(
        hour_line_y(context, 5) - hours.top(),
        px(8.) + hour / 2.,
        "05:00 is half an hour below the top",
    );
}

#[gpui_kit::test]
async fn selecting_with_the_keyboard_scrolls_the_hours_to_the_event(cx: &mut TestAppContext) {
    let events = vec![
        timed_on("early", 7, (8, 0), (8, 30)),
        timed_on("late", 7, (22, 0), (23, 0)),
    ];
    let (view, context) = open_grid(cx, events, wednesday_afternoon()).await;
    let hours = bounds_of(context, "calendar-time-scroll");
    let late = event_bounds(context, 7, "late");
    assert!(
        late.bottom() > hours.bottom(),
        "the late event starts below the visible hours; hours={hours:?}, late={late:?}"
    );
    context.update(|window, app| {
        let focus = view.read(app).event_list_focus.clone();
        focus.focus(window, app);
    });

    context.simulate_keystrokes("down down");
    let late = event_bounds(context, 7, "late");
    assert!(
        late.top() >= hours.top() && late.bottom() <= hours.bottom(),
        "the selected late event is scrolled into view; hours={hours:?}, late={late:?}"
    );

    context.simulate_keystrokes("home");
    let early = event_bounds(context, 7, "early");
    assert!(
        early.top() >= hours.top() && early.bottom() <= hours.bottom(),
        "Home scrolls back up to the first event; hours={hours:?}, early={early:?}"
    );
}

#[gpui_kit::test]
async fn keyboard_order_runs_through_each_day_with_the_all_day_row_first(cx: &mut TestAppContext) {
    let events = vec![
        timed_on("tuesday", 8, (8, 0), (9, 0)),
        timed_on("monday", 7, (9, 0), (10, 0)),
        all_day_event_with_id(
            "monday-all-day",
            Date::from_calendar_date(2030, Month::January, 7).expect("synthetic date"),
            1,
        ),
    ];
    let (view, context) = open_grid(cx, events, wednesday_afternoon()).await;
    context.update(|window, app| {
        let focus = view.read(app).event_list_focus.clone();
        focus.focus(window, app);
    });

    let mut visited = Vec::new();
    for _ in 0..3 {
        context.simulate_keystrokes("down");
        visited.push(context.cx.update(|app| {
            view.read(app)
                .selected_agenda_event
                .as_ref()
                .map(|key| key.event_id.as_str().to_owned())
        }));
    }

    assert_eq!(
        visited,
        [
            Some("monday-all-day".to_owned()),
            Some("monday".to_owned()),
            Some("tuesday".to_owned())
        ]
    );
}

#[gpui_kit::test]
async fn the_compact_agenda_has_no_hour_axis(cx: &mut TestAppContext) {
    let events = vec![timed_on("meeting", 7, (9, 0), (10, 0))];
    let (_, context) = open_week_view(
        cx,
        profile(),
        events,
        january(7),
        (wednesday_afternoon(), size(px(700.), px(800.))),
    )
    .await;

    assert!(context.debug_bounds("calendar-hour-label-09").is_none());
    assert!(context.debug_bounds("calendar-time-scroll").is_none());
    assert!(context.debug_bounds("calendar-now-line").is_none());
    assert!(
        context
            .debug_bounds("calendar-day-header-2030-01-07")
            .is_some(),
        "the agenda groups events under day headings"
    );
}

#[gpui_kit::test]
async fn the_opening_holds_while_the_window_settles_to_its_size(cx: &mut TestAppContext) {
    let events = vec![timed_on("meeting", 8, (11, 0), (12, 0))];
    let (_, context) = open_week_view(
        cx,
        profile(),
        events,
        january(7),
        (wednesday_afternoon(), size(px(1280.), px(1400.))),
    )
    .await;
    context.simulate_resize(size(px(1280.), px(800.)));
    draw_calendar_view(context);
    draw_calendar_view(context);

    let hours = bounds_of(context, "calendar-time-scroll");
    let hour = hour_height(context);
    assert_close(
        hour_line_y(context, 8) - hours.top(),
        px(8.) + hour / 2.,
        "a window that was taller at first still opens at 08:00",
    );
}

#[gpui_kit::test]
async fn scrolling_ends_the_opening(cx: &mut TestAppContext) {
    let events = vec![timed_on("meeting", 8, (11, 0), (12, 0))];
    let (_, context) = open_grid(cx, events, wednesday_afternoon()).await;
    let hours = bounds_of(context, "calendar-time-scroll");
    let before = hour_line_y(context, 8);

    context.simulate_event(gpui_kit::ScrollEvent {
        position: hours.center(),
        delta: gpui_kit::ScrollDelta::Pixels(gpui_kit::point(px(0.), px(-100.))),
        ..Default::default()
    });
    draw_calendar_view(context);
    draw_calendar_view(context);

    assert_close(
        before - hour_line_y(context, 8),
        px(100.),
        "the hours stay where the wheel left them",
    );
}
