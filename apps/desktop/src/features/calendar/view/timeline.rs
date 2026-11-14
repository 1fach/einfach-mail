//! Where each event of the week sits on the time axis.
//!
//! The model only positions events. The flat keyboard order in [`WeekAgenda`] stays the single
//! source of order, and a [`Placement`] is stored at the index of its event in that order.
//!
//! Positions follow the wall clock of the calendar's zone. A day that gains or loses an hour at a
//! daylight-saving change keeps 24 hour rows, and an event is drawn at the wall-clock times it
//! shows in its label.

use std::ops::Range;

use gpui_kit::{Pixels, px};

#[cfg(doc)]
use super::state::WeekAgenda;

pub(super) const MINUTES_PER_DAY: u32 = 24 * 60;

/// The shortest an event is drawn, so that a five-minute event still holds a line of text.
pub(super) const MIN_DRAWN_MINUTES: u32 = 30;

/// The wall-clock time the working day starts. The week opens here unless an event starts earlier.
pub(super) const WORKDAY_START_MINUTE: u32 = 8 * 60;

/// How far above the first hour the week opens, so that its hour line and label are not at the
/// very edge.
const OPENING_MARGIN_MINUTES: u32 = 30;

/// Minutes after midnight on the wall clock.
pub(super) fn minutes_after_midnight(hour: i8, minute: i8) -> u32 {
    u32::from(hour.unsigned_abs()) * 60 + u32::from(minute.unsigned_abs())
}

/// What an event occupies on its day.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum EventSpan {
    AllDay,
    /// Minutes after local midnight. A part of the event outside the day is clamped to the day, so
    /// an event that crosses midnight starts at 0 or ends at [`MINUTES_PER_DAY`] on that day.
    Timed {
        start_minute: u32,
        end_minute: u32,
    },
}

/// Where an event is drawn.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum Placement {
    /// A chip in the all-day row, `row` chips below the top of its day.
    AllDay {
        row: usize,
    },
    Timed(TimedPlacement),
}

/// A block in a day column.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) struct TimedPlacement {
    pub(super) top_minutes: u32,
    /// The drawn height, never below [`MIN_DRAWN_MINUTES`].
    pub(super) height_minutes: u32,
    /// The side-by-side slot, counted from the left, within the events that overlap this one.
    pub(super) lane: u32,
    /// The number of slots that the cluster of overlapping events shares, at least 1.
    pub(super) lanes: u32,
}

/// The placement of every event of the week, in the flat order of the week's events.
#[derive(Clone, Debug, Default, Eq, PartialEq)]
pub(super) struct TimeLayout {
    placements: Vec<Placement>,
    all_day_rows: usize,
}

impl TimeLayout {
    /// Places the events of each day. `days` are the ranges of the flat order that hold one day's
    /// events, and `spans[i]` is the span of the event at flat index `i`.
    pub(super) fn new(spans: &[EventSpan], days: impl IntoIterator<Item = Range<usize>>) -> Self {
        let mut placements = Vec::with_capacity(spans.len());
        let mut all_day_rows = 0;
        for day in days {
            let day_placements = place_day(&spans[day]);
            all_day_rows = all_day_rows.max(
                day_placements
                    .iter()
                    .filter(|placement| matches!(placement, Placement::AllDay { .. }))
                    .count(),
            );
            placements.extend(day_placements);
        }
        Self {
            placements,
            all_day_rows,
        }
    }

    pub(super) fn placement(&self, event_index: usize) -> Option<Placement> {
        self.placements.get(event_index).copied()
    }

    /// How many chips the tallest day of the all-day row holds.
    pub(super) fn all_day_rows(&self) -> usize {
        self.all_day_rows
    }

    /// The minute at which the week's hour grid opens: half an hour above the working day or above
    /// the earliest event, whichever is earlier.
    pub(super) fn opening_minute(&self) -> u32 {
        let earliest = self
            .placements
            .iter()
            .filter_map(|placement| match placement {
                Placement::Timed(timed) => Some(timed.top_minutes),
                Placement::AllDay { .. } => None,
            })
            .min()
            .unwrap_or(WORKDAY_START_MINUTE);
        earliest
            .min(WORKDAY_START_MINUTE)
            .saturating_sub(OPENING_MARGIN_MINUTES)
    }
}

/// Places one day's events. Timed events drawn at the same time share the day's width. An
/// all-day event takes the next free row of the all-day row.
fn place_day(spans: &[EventSpan]) -> Vec<Placement> {
    let mut timed = spans
        .iter()
        .enumerate()
        .filter_map(|(index, span)| match *span {
            EventSpan::Timed {
                start_minute,
                end_minute,
            } => Some((index, drawn_extent(start_minute, end_minute))),
            EventSpan::AllDay => None,
        })
        .collect::<Vec<_>>();
    timed.sort_by_key(|(index, extent)| (extent.top, *index));
    let slots = assign_lanes(&timed);
    let mut timed_placements = vec![None; spans.len()];
    for ((index, extent), slot) in timed.iter().zip(slots) {
        timed_placements[*index] = Some(TimedPlacement {
            top_minutes: extent.top,
            height_minutes: extent.height,
            lane: slot.lane,
            lanes: slot.lanes,
        });
    }

    let mut next_all_day_row = 0;
    timed_placements
        .into_iter()
        .map(|timed| match timed {
            Some(timed) => Placement::Timed(timed),
            None => {
                let row = next_all_day_row;
                next_all_day_row += 1;
                Placement::AllDay { row }
            }
        })
        .collect()
}

#[derive(Clone, Copy, Default)]
struct DrawnExtent {
    top: u32,
    height: u32,
}

impl DrawnExtent {
    fn bottom(self) -> u32 {
        self.top + self.height
    }
}

/// The extent an event is drawn with: at least [`MIN_DRAWN_MINUTES`] tall, and moved up when that
/// would reach past the end of the day.
fn drawn_extent(start_minute: u32, end_minute: u32) -> DrawnExtent {
    let height = end_minute
        .saturating_sub(start_minute)
        .clamp(MIN_DRAWN_MINUTES, MINUTES_PER_DAY);
    DrawnExtent {
        top: start_minute.min(MINUTES_PER_DAY - height),
        height,
    }
}

#[derive(Clone, Copy, Default)]
struct LaneSlot {
    lane: u32,
    lanes: u32,
}

/// Sweeps events in order of their top. A cluster is a run of events that each start before the
/// latest bottom so far. Each event takes the first lane of its cluster that is free at its top,
/// and every event of a cluster is given the cluster's lane count.
fn assign_lanes(events: &[(usize, DrawnExtent)]) -> Vec<LaneSlot> {
    let mut slots = Vec::with_capacity(events.len());
    let mut cluster_start = 0;
    let mut lane_bottoms: Vec<u32> = Vec::new();
    let mut cluster_bottom = 0;
    for (position, (_, extent)) in events.iter().enumerate() {
        if position > cluster_start && extent.top >= cluster_bottom {
            finish_cluster(&mut slots, cluster_start, lane_bottoms.len());
            cluster_start = position;
            lane_bottoms.clear();
        }
        let lane = match lane_bottoms.iter().position(|bottom| *bottom <= extent.top) {
            Some(free) => free,
            None => {
                lane_bottoms.push(0);
                lane_bottoms.len() - 1
            }
        };
        lane_bottoms[lane] = extent.bottom();
        cluster_bottom = if position == cluster_start {
            extent.bottom()
        } else {
            cluster_bottom.max(extent.bottom())
        };
        slots.push(LaneSlot {
            lane: u32::try_from(lane).unwrap_or(0),
            lanes: 1,
        });
    }
    finish_cluster(&mut slots, cluster_start, lane_bottoms.len());
    slots
}

fn finish_cluster(slots: &mut [LaneSlot], cluster_start: usize, lane_count: usize) {
    let lanes = u32::try_from(lane_count).unwrap_or(1).max(1);
    for slot in &mut slots[cluster_start..] {
        slot.lanes = lanes;
    }
}

/// How far to scroll so that `top..bottom` is inside a viewport of `viewport_height` that
/// currently starts `scrolled` below the top of the content. Returns the new scroll distance.
///
/// The view scrolls the least it can. A block taller than the viewport lines up its top.
pub(super) fn reveal_scroll(
    scrolled: Pixels,
    top: Pixels,
    bottom: Pixels,
    viewport_height: Pixels,
) -> Pixels {
    if viewport_height <= px(0.) {
        return scrolled;
    }
    if bottom - top >= viewport_height || top < scrolled {
        top
    } else if bottom > scrolled + viewport_height {
        bottom - viewport_height
    } else {
        scrolled
    }
}
