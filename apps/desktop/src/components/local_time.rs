//! The local calendar a person reads dates in: the system time zone and today's date.

use std::time::SystemTime;

use jiff::{Timestamp, civil, tz::TimeZone};

/// A time zone and the date that counts as today in it.
///
/// A system clock reads the current date on every call, so labels such as "Today" stay right
/// in a window that stays open past midnight.
#[derive(Clone, Debug)]
pub(crate) struct LocalClock {
    zone: TimeZone,
    pinned_now: Option<civil::DateTime>,
}

impl LocalClock {
    /// The system time zone, or UTC when the system names no IANA zone.
    pub(crate) fn system() -> Self {
        let zone = Self::system_time_zone().unwrap_or(TimeZone::UTC);
        Self {
            pinned_now: preview_now(&zone),
            zone,
        }
    }

    /// A clock that always reports `today`, at noon, so tests do not depend on the current date.
    #[cfg(test)]
    pub(crate) fn fixed(zone: TimeZone, today: civil::Date) -> Self {
        Self::fixed_at(zone, today.at(12, 0, 0, 0))
    }

    /// A clock that always reports `now`, so tests do not depend on the current time.
    #[cfg(test)]
    pub(crate) fn fixed_at(zone: TimeZone, now: civil::DateTime) -> Self {
        Self {
            zone,
            pinned_now: Some(now),
        }
    }

    /// The system time zone when it has an IANA name.
    pub(crate) fn system_time_zone() -> Option<TimeZone> {
        TimeZone::try_system()
            .ok()
            .filter(|time_zone| time_zone.iana_name().is_some())
    }

    /// The current date in `zone`.
    pub(crate) fn today_in(zone: &TimeZone) -> Option<civil::Date> {
        let now = Timestamp::try_from(SystemTime::now()).ok()?;
        Some(now.to_zoned(zone.clone()).date())
    }

    /// The date that counts as today.
    pub(crate) fn today(&self) -> civil::Date {
        self.pinned_now
            .map(civil::DateTime::date)
            .or_else(|| Self::today_in(&self.zone))
            .unwrap_or_else(|| civil::date(1970, 1, 1))
    }

    /// The wall-clock date and time in `zone`, which may differ from this clock's own zone.
    pub(crate) fn now_in(&self, zone: &TimeZone) -> civil::DateTime {
        self.pinned_now
            .unwrap_or_else(|| Timestamp::now().to_zoned(zone.clone()).datetime())
    }

    /// The wall-clock date and time of `instant` in this zone, or `None` when it is out of range.
    pub(crate) fn local_datetime(&self, instant: SystemTime) -> Option<civil::DateTime> {
        let timestamp = Timestamp::try_from(instant).ok()?;
        Some(timestamp.to_zoned(self.zone.clone()).datetime())
    }
}

/// Environment variable that pins the preview's clock to `HH:MM` today, so that the now line of
/// the calendar is in a known place in a screenshot. Anything that is not `HH:MM` is ignored.
#[cfg(feature = "ui-preview")]
pub(crate) const PREVIEW_NOW_ENV: &str = "EINFACH_MAIL_UI_PREVIEW_NOW";

#[cfg(feature = "ui-preview")]
fn preview_now(zone: &TimeZone) -> Option<civil::DateTime> {
    let time = parse_preview_time(&std::env::var(PREVIEW_NOW_ENV).ok()?)?;
    Some(LocalClock::today_in(zone)?.to_datetime(time))
}

#[cfg(not(feature = "ui-preview"))]
fn preview_now(_zone: &TimeZone) -> Option<civil::DateTime> {
    None
}

#[cfg(feature = "ui-preview")]
fn parse_preview_time(value: &str) -> Option<civil::Time> {
    civil::Time::strptime("%H:%M", value).ok()
}

#[cfg(test)]
mod tests;
