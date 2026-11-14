//! The week as seven day columns: a header row with the days, and the hours below them.

use einfach_mail_application::CalendarSession;
use gpui_kit::component::{ActiveTheme, StyledExt, v_flex};
#[cfg(test)]
use gpui_kit::test::TestSupportExt as _;
use gpui_kit::{AnyElement, App, Context, Hsla, IntoElement, Role, div, prelude::*};

use super::CalendarView;
use super::copy::{day_header_label, weekday_abbreviation};
use super::render::render_empty_agenda;
use super::state::{DayColumn, WeekAgenda, WeekGrid};
use super::time_grid::GUTTER_WIDTH;

/// The strength of the tint that marks today's column.
const TODAY_COLUMN_TINT_OPACITY: f32 = 0.06;

/// The colors the grid takes from the theme.
#[derive(Clone, Copy)]
pub(super) struct GridColors {
    pub(super) border: Hsla,
    pub(super) muted_foreground: Hsla,
    pub(super) primary: Hsla,
    primary_foreground: Hsla,
}

/// The tint that marks today's column.
pub(super) fn today_tint(colors: GridColors) -> Hsla {
    colors.primary.opacity(TODAY_COLUMN_TINT_OPACITY)
}

impl GridColors {
    fn from_theme(cx: &App) -> Self {
        let theme = cx.theme();
        Self {
            border: theme.border,
            muted_foreground: theme.muted_foreground,
            primary: theme.primary,
            primary_foreground: theme.primary_foreground,
        }
    }
}

impl<S> CalendarView<S>
where
    S: CalendarSession + ?Sized + 'static,
{
    pub(super) fn render_week_grid(
        &self,
        agenda: &WeekAgenda<'_>,
        cx: &mut Context<Self>,
    ) -> AnyElement {
        let colors = GridColors::from_theme(cx);
        let body = if agenda.events.is_empty() {
            let message = render_empty_agenda(self.status, cx.theme().semantic_tokens().colors);
            let no_blocks = std::array::from_fn(|_| Vec::new());
            v_flex()
                .flex_1()
                .min_h_0()
                .child(message)
                .child(self.render_time_scroll(&agenda.grid.days, no_blocks, colors))
                .into_any_element()
        } else {
            self.render_event_grid(agenda, colors, cx)
        };
        v_flex()
            .flex_1()
            .min_h_0()
            .child(render_day_headers(&agenda.grid, colors))
            .child(body)
            .into_any_element()
    }
}

fn render_day_headers(grid: &WeekGrid, colors: GridColors) -> impl IntoElement {
    div()
        .flex()
        .flex_shrink_0()
        .border_b_1()
        .border_color(colors.border)
        .child(div().flex_shrink_0().w(GUTTER_WIDTH))
        .children(grid.days.iter().map(|day| render_day_header(day, colors)))
}

fn render_day_header(day: &DayColumn, colors: GridColors) -> impl IntoElement {
    let date_id = day.date.strftime("%Y-%m-%d").to_string();
    let selector = format!("calendar-day-header-{date_id}");
    let number_selector = format!("calendar-day-number-{date_id}");
    let weekday_color = if day.is_today {
        colors.primary
    } else {
        colors.muted_foreground
    };
    let header = div()
        .id(selector.clone())
        .debug_selector(move || selector.clone())
        .role(Role::Group)
        .aria_label(day_header_label(day.date, day.is_today));
    #[cfg(test)]
    let header = header.test_support();
    header
        .flex_1()
        .min_w_0()
        .flex()
        .flex_col()
        .items_center()
        .gap_0p5()
        .py_2()
        .border_l_1()
        .border_color(colors.border)
        .when(day.is_today, |header| header.bg(today_tint(colors)))
        .child(
            div()
                .text_xs()
                .font_semibold()
                .text_color(weekday_color)
                .child(weekday_abbreviation(day.date)),
        )
        .child(
            div()
                .debug_selector(move || number_selector.clone())
                .size_8()
                .flex()
                .items_center()
                .justify_center()
                .rounded_full()
                .text_sm()
                .font_semibold()
                .when(day.is_today, |number| {
                    number
                        .bg(colors.primary)
                        .text_color(colors.primary_foreground)
                })
                .child(day.date.day().to_string()),
        )
}
