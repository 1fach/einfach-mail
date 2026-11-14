//! Scrolling and clock behavior of the hour grid: where it opens, keeping the selected event in
//! view, and the now line that moves with the time.

use std::time::Duration;

use einfach_mail_application::CalendarSession;
use gpui_kit::{AsyncApp, Context, Pixels, point, px};

use super::CalendarView;
use super::state::{CalendarLayout, HoursOpening, WeekAgenda};
use super::time_grid::{TIMELINE_PADDING, minutes_to_rems};
use super::timeline::{Placement, minutes_after_midnight, reveal_scroll};

/// How often the now line is redrawn. Its position changes by under a pixel a minute.
const NOW_LINE_INTERVAL: Duration = Duration::from_secs(60);

impl<S> CalendarView<S>
where
    S: CalendarSession + ?Sized + 'static,
{
    /// Brings the event at `event_index` into view in whichever layout is shown.
    pub(super) fn reveal_event(&self, agenda: &WeekAgenda<'_>, event_index: usize) {
        match self.layout {
            CalendarLayout::Agenda => self
                .agenda_scroll
                .scroll_to_item(agenda.agenda_scroll_index(event_index)),
            CalendarLayout::Grid => self.reveal_event_in_hours(agenda, event_index),
        }
    }

    /// Scrolls the hours the least that shows the whole event. An all-day event is always in
    /// view, because its row does not scroll.
    fn reveal_event_in_hours(&self, agenda: &WeekAgenda<'_>, event_index: usize) {
        let Some(Placement::Timed(placement)) = agenda.time.placement(event_index) else {
            return;
        };
        let top = self.minutes_to_pixels(placement.top_minutes);
        let bottom = self.minutes_to_pixels(placement.top_minutes + placement.height_minutes);
        let scrolled = -self.time_scroll.offset().y;
        let viewport_height = self.time_scroll.bounds().size.height;
        let target = reveal_scroll(scrolled, top, bottom, viewport_height);
        if target != scrolled {
            self.time_scroll.set_offset(point(px(0.), -target));
        }
    }

    /// The distance from the top of the scrolling hours to `minutes` after midnight.
    fn minutes_to_pixels(&self, minutes: u32) -> Pixels {
        minutes_to_rems(minutes).to_pixels(self.rem_size)
    }

    /// Opens the hours at the working day, or at the earliest event when that is earlier, once the
    /// week has events or has finished loading, and keeps them there while the window settles to
    /// its size. The first scroll or selection by the person ends that.
    pub(super) fn hold_hours_opening(&mut self) {
        if self.layout != CalendarLayout::Grid {
            return;
        }
        match self.hours_opening {
            HoursOpening::Pending => {
                if self.events.is_empty() && self.status.is_sync_active() {
                    return;
                }
                let minute = self.week_agenda().time.opening_minute();
                self.hours_opening = HoursOpening::Held { minute };
                self.scroll_hours_to_opening(minute);
            }
            HoursOpening::Held { minute } => {
                if self.hours_are_where_opening_left_them(minute) {
                    self.scroll_hours_to_opening(minute);
                } else {
                    self.hours_opening = HoursOpening::Released;
                }
            }
            HoursOpening::Released => {}
        }
    }

    /// The distance from the top of the scrolling hours that puts `minute` at the top edge.
    fn opening_distance(&self, minute: u32) -> Pixels {
        self.minutes_to_pixels(minute) - TIMELINE_PADDING.to_pixels(self.rem_size)
    }

    fn scroll_hours_to_opening(&self, minute: u32) {
        self.time_scroll
            .set_offset(point(px(0.), -self.opening_distance(minute)));
    }

    /// Whether the hours still sit where the opening scrolled them, allowing for the scroll limit
    /// that the last draw applied.
    fn hours_are_where_opening_left_them(&self, minute: u32) -> bool {
        let expected = self
            .opening_distance(minute)
            .min(self.time_scroll.max_offset().y);
        (-self.time_scroll.offset().y - expected).abs() <= px(1.)
    }

    /// The minute of today, in the calendar's zone, that the now line marks.
    pub(super) fn now_minute(&self) -> u32 {
        let now = self.clock.now_in(&self.week.time_zone());
        minutes_after_midnight(now.hour(), now.minute())
    }

    fn shows_now_line(&self) -> bool {
        self.layout == CalendarLayout::Grid && self.shows_today()
    }

    /// Notes that the view was drawn and starts the once-a-minute redraw of the now line if it is
    /// not running. The redraw ends when a whole minute passes without the view being drawn, which
    /// is what happens while another destination is shown, and the next draw starts it again.
    pub(super) fn keep_now_line_current(&mut self, cx: &mut Context<Self>) {
        self.rendered_since_tick = true;
        if self.now_line_ticker.is_some() || !self.shows_now_line() {
            return;
        }
        self.now_line_ticker = Some(cx.spawn(async move |this, cx: &mut AsyncApp| {
            loop {
                cx.background_executor().timer(NOW_LINE_INTERVAL).await;
                let keeps_running = this
                    .update(cx, |view, cx| view.advance_now_line(cx))
                    .unwrap_or(false);
                if !keeps_running {
                    break;
                }
            }
        }));
    }

    #[cfg(test)]
    pub(crate) fn now_line_ticker_running(&self) -> bool {
        self.now_line_ticker.is_some()
    }

    /// Redraws the view for the new minute. Returns whether the ticker should keep running.
    fn advance_now_line(&mut self, cx: &mut Context<Self>) -> bool {
        let was_drawn = std::mem::take(&mut self.rendered_since_tick);
        if was_drawn && self.shows_now_line() {
            cx.notify();
            true
        } else {
            self.now_line_ticker = None;
            false
        }
    }
}
