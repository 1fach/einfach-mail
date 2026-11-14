//! The hours of the week: an hour axis, timed events placed by their time, the all-day row above
//! them and the now line.
//!
//! The grid arranges the options of the one event listbox. Hour labels, hour lines and day cells
//! are plain elements and never options.

use einfach_mail_application::CalendarSession;
use gpui_kit::component::scroll::ScrollableElement as _;
use gpui_kit::{
    AnyElement, Context, Div, IntoElement, Rems, div, prelude::*, px, relative, rems,
    transparent_black,
};

use super::CalendarView;
use super::grid::{GridColors, today_tint};
use super::render::EventPresentation;
use super::state::{DayColumn, WeekAgenda};
use super::timeline::{Placement, TimedPlacement};

/// The height of one hour. It follows the text size, as every other measure of the grid does.
pub(super) const HOUR_HEIGHT: Rems = rems(3.25);

/// The width of the column of hour labels.
pub(super) const GUTTER_WIDTH: Rems = rems(3.5);

/// Space above midnight and below the next one, so that the first and last hour lines are not at
/// the very edge of the scrolling region.
pub(super) const TIMELINE_PADDING: Rems = rems(0.5);

/// Events at least this long have room for their time and location under the subject.
const TALL_BLOCK_MINUTES: u32 = 45;

const ONE_LINE_HEIGHT: Rems = rems(1.5);
const NOW_LINE_THICKNESS: Rems = rems(0.125);
const NOW_DOT_SIZE: Rems = rems(0.5);

/// The height of `minutes` on the hour axis.
fn duration_rems(minutes: u32) -> Rems {
    rems(minutes as f32 / 60. * HOUR_HEIGHT.0)
}

/// How far from the top of the canvas `minutes` after midnight sit.
pub(super) fn minutes_to_rems(minutes: u32) -> Rems {
    rems(TIMELINE_PADDING.0 + duration_rems(minutes).0)
}

fn canvas_height() -> Rems {
    rems(TIMELINE_PADDING.0 * 2. + HOUR_HEIGHT.0 * 24.)
}

impl<S> CalendarView<S>
where
    S: CalendarSession + ?Sized + 'static,
{
    /// The week's listbox laid out on the hour axis. The listbox children are the events in
    /// their flat order, so the grid changes where an option is drawn and nothing about how it is
    /// reached.
    pub(super) fn render_event_grid(
        &self,
        agenda: &WeekAgenda<'_>,
        colors: GridColors,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let mut all_day: [Vec<AnyElement>; 7] = std::array::from_fn(|_| Vec::new());
        let mut timed: [Vec<AnyElement>; 7] = std::array::from_fn(|_| Vec::new());
        for (column, day) in agenda.grid.days.iter().enumerate() {
            for event_index in day.events.clone() {
                match agenda.time.placement(event_index) {
                    Some(Placement::AllDay { .. }) => {
                        if let Some(chip) =
                            self.render_week_event(agenda, event_index, EventPresentation::Chip, cx)
                        {
                            all_day[column].push(chip);
                        }
                    }
                    Some(Placement::Timed(placement)) => {
                        let presentation = EventPresentation::Block {
                            short: placement.height_minutes < TALL_BLOCK_MINUTES,
                        };
                        if let Some(option) =
                            self.render_week_event(agenda, event_index, presentation, cx)
                        {
                            timed[column].push(positioned_block(placement, option));
                        }
                    }
                    None => {}
                }
            }
        }
        let all_day_row = (agenda.time.all_day_rows() > 0)
            .then(|| render_all_day_row(&agenda.grid.days, all_day, colors));
        self.event_listbox(cx)
            .flex_1()
            .min_h_0()
            .flex()
            .flex_col()
            .border_1()
            .border_color(transparent_black())
            .children(all_day_row)
            .child(self.render_time_scroll(&agenda.grid.days, timed, colors))
            .into_any_element()
    }

    /// The vertically scrolling hours. `columns` holds each day's positioned blocks.
    pub(super) fn render_time_scroll(
        &self,
        days: &[DayColumn; 7],
        columns: [Vec<AnyElement>; 7],
        colors: GridColors,
    ) -> AnyElement {
        let now_minute = self.now_minute();
        let canvas = div()
            .relative()
            .flex()
            .flex_shrink_0()
            .w_full()
            .h(canvas_height())
            .child(render_hour_lines(colors))
            .child(render_hour_labels(colors))
            .children(days.iter().zip(columns).map(|(day, blocks)| {
                let now_line = day
                    .is_today
                    .then_some(now_minute)
                    .map(|minute| render_now_line(minute, colors));
                day_cell(day, colors)
                    .relative()
                    .h_full()
                    .children(blocks)
                    .children(now_line)
            }));
        let scroll = div()
            .id("calendar-time-scroll")
            .debug_selector(|| "calendar-time-scroll".to_owned())
            .flex_1()
            .min_h_0()
            .track_scroll(&self.time_scroll)
            .overflow_y_scroll()
            .child(canvas);
        scroll
            .vertical_scrollbar(&self.time_scroll)
            .into_any_element()
    }
}

/// One day of a row of the grid: a column with its divider and, for today, its tint.
pub(super) fn day_cell(day: &DayColumn, colors: GridColors) -> Div {
    div()
        .flex_1()
        .min_w_0()
        .border_l_1()
        .border_color(colors.border)
        .when(day.is_today, |cell| cell.bg(today_tint(colors)))
}

/// An option placed in its day column by the minutes it starts and lasts, and in its lane
/// beside the events that overlap it.
fn positioned_block(placement: TimedPlacement, option: AnyElement) -> AnyElement {
    let (lane, lanes) = (placement.lane as f32, placement.lanes.max(1) as f32);
    div()
        .absolute()
        .top(minutes_to_rems(placement.top_minutes))
        .h(duration_rems(placement.height_minutes))
        .left(relative(lane / lanes))
        .w(relative(1. / lanes))
        .p(px(1.))
        .child(option)
        .into_any_element()
}

fn render_hour_lines(colors: GridColors) -> impl IntoElement {
    div()
        .absolute()
        .top_0()
        .bottom_0()
        .right_0()
        .left(GUTTER_WIDTH)
        .children((0..=24).map(move |hour| {
            div()
                .absolute()
                .left_0()
                .right_0()
                .top(minutes_to_rems(hour * 60))
                .border_t_1()
                .border_color(colors.border)
        }))
}

/// The labels of the hours, 24-hour until the app is localized. Midnight has no label, as the
/// first line is the edge of the day.
fn render_hour_labels(colors: GridColors) -> impl IntoElement {
    div()
        .relative()
        .flex_shrink_0()
        .w(GUTTER_WIDTH)
        .h_full()
        .children((1..24).map(move |hour| {
            let selector = format!("calendar-hour-label-{hour:02}");
            div()
                .debug_selector(move || selector.clone())
                .absolute()
                .right_0()
                .pr_2()
                .top(rems(minutes_to_rems(hour * 60).0 - 0.5))
                .h(rems(1.))
                .flex()
                .items_center()
                .text_xs()
                .text_color(colors.muted_foreground)
                .child(format!("{hour:02}:00"))
        }))
}

/// The line across today's column at the time now, with a dot at its start.
fn render_now_line(minute: u32, colors: GridColors) -> AnyElement {
    div()
        .debug_selector(|| "calendar-now-line".to_owned())
        .absolute()
        .left_0()
        .right_0()
        .top(rems(minutes_to_rems(minute).0 - NOW_LINE_THICKNESS.0 / 2.))
        .h(NOW_LINE_THICKNESS)
        .bg(colors.primary)
        .child(
            div()
                .absolute()
                .top(rems((NOW_LINE_THICKNESS.0 - NOW_DOT_SIZE.0) / 2.))
                .left(rems(-NOW_DOT_SIZE.0 / 2.))
                .size(NOW_DOT_SIZE)
                .rounded_full()
                .bg(colors.primary),
        )
        .into_any_element()
}

/// The all-day row above the hours: a label in the gutter and each day's chips under its column.
fn render_all_day_row(
    days: &[DayColumn; 7],
    chips: [Vec<AnyElement>; 7],
    colors: GridColors,
) -> AnyElement {
    div()
        .debug_selector(|| "calendar-all-day-row".to_owned())
        .flex()
        .flex_shrink_0()
        .border_b_1()
        .border_color(colors.border)
        .child(
            div()
                .flex_shrink_0()
                .w(GUTTER_WIDTH)
                .pr_2()
                .pt_1p5()
                .text_right()
                .text_xs()
                .text_color(colors.muted_foreground)
                .child("All day"),
        )
        .children(days.iter().zip(chips).map(|(day, chips)| {
            day_cell(day, colors)
                .flex()
                .flex_col()
                .gap_0p5()
                .p_0p5()
                .children(
                    chips
                        .into_iter()
                        .map(|chip| div().w_full().h(ONE_LINE_HEIGHT).child(chip)),
                )
        }))
        .into_any_element()
}
