//! Keeps semibold and bold text visible on Linux.
//!
//! GPUI's Linux renderer draws every weight of a variable font as Regular, and GNOME ships
//! variable-only UI fonts such as Adwaita Sans. This module swaps the theme's UI family for an
//! installed static-weight family when the platform family cannot show weight. It follows the
//! platform font whenever that font does show weight. See ADR 0066, decision 10.

use gpui_kit::component::{ActiveTheme as _, Theme};
use gpui_kit::{App, Font, FontWeight, SharedString, TextSystem, font};

/// Static-weight families to try, most preferred first.
const STATIC_WEIGHT_FAMILIES: &[&str] = &[
    "Noto Sans",
    "Cantarell",
    "Ubuntu",
    "DejaVu Sans",
    "Liberation Sans",
];

/// Whether a family's regular, semibold and bold requests resolve to different faces.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
enum WeightFaces {
    Distinct,
    Collapsed,
}

/// Replaces the theme's UI family with an installed static-weight family when the current
/// family renders every weight as Regular. Call after the theme has resolved `.SystemUIFont`.
pub(super) fn prefer_static_weight_family(cx: &mut App) {
    let current = cx.theme().font_family.clone();
    let text_system = cx.text_system().clone();
    let installed = text_system.all_font_names();
    let candidates = STATIC_WEIGHT_FAMILIES
        .iter()
        .filter(|family| installed.iter().any(|name| name == *family))
        .filter(|family| **family != current.as_ref())
        .map(|family| (*family, weight_faces(family, &text_system)));
    let Some(family) = replacement_family(weight_faces(&current, &text_system), candidates) else {
        return;
    };
    let family = SharedString::from(family);
    Theme::update(cx, |theme| theme.font_family = family);
}

/// The first candidate to use in place of the current family, or `None` to keep it.
///
/// `candidates` is lazy and ordered by preference, so only the candidates up to the first match
/// are probed.
fn replacement_family<'a>(
    current: WeightFaces,
    candidates: impl IntoIterator<Item = (&'a str, WeightFaces)>,
) -> Option<&'a str> {
    if current == WeightFaces::Distinct {
        return None;
    }
    candidates
        .into_iter()
        .find(|(_, faces)| *faces == WeightFaces::Distinct)
        .map(|(family, _)| family)
}

fn weight_faces(family: &str, text_system: &TextSystem) -> WeightFaces {
    let resolve = |weight| {
        text_system.resolve_font(&Font {
            weight,
            ..font(SharedString::from(family.to_owned()))
        })
    };
    let regular = resolve(FontWeight::NORMAL);
    if [FontWeight::SEMIBOLD, FontWeight::BOLD]
        .into_iter()
        .all(|weight| resolve(weight) != regular)
    {
        WeightFaces::Distinct
    } else {
        WeightFaces::Collapsed
    }
}

#[cfg(test)]
mod tests {
    use std::cell::Cell;

    use super::WeightFaces::{Collapsed, Distinct};
    use super::{WeightFaces, replacement_family};

    #[test]
    fn keeps_a_current_family_that_shows_weight() {
        let candidates = [("Noto Sans", Distinct)];
        assert_eq!(replacement_family(Distinct, candidates), None);
    }

    #[test]
    fn replaces_a_variable_only_family_with_the_first_static_candidate() {
        let candidates = [
            ("Noto Sans", Distinct),
            ("Cantarell", Distinct),
            ("DejaVu Sans", Distinct),
        ];
        assert_eq!(replacement_family(Collapsed, candidates), Some("Noto Sans"));
    }

    #[test]
    fn skips_candidates_that_are_also_variable_only() {
        let candidates = [
            ("Noto Sans", Collapsed),
            ("Cantarell", Collapsed),
            ("DejaVu Sans", Distinct),
        ];
        assert_eq!(
            replacement_family(Collapsed, candidates),
            Some("DejaVu Sans")
        );
    }

    #[test]
    fn keeps_the_family_when_no_candidate_shows_weight() {
        let candidates = [("Noto Sans", Collapsed), ("Cantarell", Collapsed)];
        assert_eq!(replacement_family(Collapsed, candidates), None);
        assert_eq!(replacement_family(Collapsed, []), None);
    }

    #[test]
    fn stops_probing_after_the_first_match() {
        let probed = Cell::new(0);
        let candidates = ["Noto Sans", "Cantarell", "Ubuntu"]
            .into_iter()
            .map(|family| {
                probed.set(probed.get() + 1);
                (family, Distinct)
            });
        assert_eq!(replacement_family(Collapsed, candidates), Some("Noto Sans"));
        assert_eq!(probed.get(), 1);
    }

    #[test]
    fn does_not_probe_candidates_when_the_current_family_shows_weight() {
        let probed = Cell::new(0);
        let candidates = ["Noto Sans"].into_iter().map(|family| {
            probed.set(probed.get() + 1);
            (family, WeightFaces::Distinct)
        });
        assert_eq!(replacement_family(Distinct, candidates), None);
        assert_eq!(probed.get(), 0);
    }
}
