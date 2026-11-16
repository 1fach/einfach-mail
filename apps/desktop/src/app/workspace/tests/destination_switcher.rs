use einfach_mail_application::{
    AccountCacheRemovalError, AccountSessionFuture, CalendarSession, CalendarWorkflow, MailSession,
    MailWorkflow,
};
use einfach_mail_domain::CalendarOccurrence;
use gpui_kit::Role;
use gpui_kit::test::TestWindowExt as _;

use super::initial_focus::open_like_bootstrap;
use super::navigation_rail::{is_focused, press_binding};
use super::*;
use crate::test_support::calendar::{
    TestCache as CalendarTestCache, TestProvider as CalendarTestProvider,
};
use crate::test_support::focus_ring::focus_ring_is_painted_around;
use crate::test_support::mail::{OfflineProvider, append_synthetic_messages, fixture};
use crate::test_support::wait_for_ui_condition;

const DESTINATIONS: [(&str, &str, &str); 4] = [
    ("Mail", "nav-mail", "nav-mail-pill"),
    ("Calendar", "nav-calendar", "nav-calendar-pill"),
    ("Accounts", "nav-accounts", "nav-accounts-pill"),
    ("Settings", "nav-settings", "nav-settings-pill"),
];

fn full_access_profile() -> AccountProfile {
    synthetic_account_profile(
        synthetic_account_id(),
        Some("ada@tenant.example.test".to_owned()),
        AccountCapabilities::full_access(),
    )
    .expect("synthetic account profile is valid")
}

pub(super) fn connect(
    view: &WorkspaceTestView,
    profile: AccountProfile,
    context: &mut VisualTestContext,
) {
    context.cx.update(|cx| {
        view.update(cx, |view, cx| {
            view.test_set_connected_account(connected_account(profile), cx);
            cx.notify();
        });
    });
    context.run_until_parked();
    draw_account_view(context);
}

type WorkspaceTestView = gpui_kit::Entity<Workspace<TestProvider>>;

#[gpui_kit::test]
fn the_destination_switcher_names_each_destination_and_shows_no_pill(cx: &mut TestAppContext) {
    cx.update(gpui_kit::init);
    let workflow = Arc::new(AccountWorkflow::new(TestProvider::default()));
    let factory = unused_account_session_factory();
    let (view, context) =
        cx.add_window_view(|_, cx| Workspace::new(Ok(AccountServices::new(workflow, factory)), cx));
    connect(&view, full_access_profile(), context);

    let (identity, switcher, items) = context.update(|window, _| {
        let items = DESTINATIONS.map(|(label, id, pill)| {
            let item = window.find_by_label(label);
            assert_eq!(item.role(), Some(Role::Button), "{label} is a button");
            assert_eq!(item.description(), Some(label), "{label} has a tooltip");
            assert_ne!(item.disabled(), Some(true), "{label} is available");
            (label, id, pill, item.bounds())
        });
        (
            window.find_by_label("Active account: Ada Example").bounds(),
            window.find_by_label("Destinations").bounds(),
            items,
        )
    });

    for (label, id, pill, bounds) in items {
        assert_eq!(context.debug_bounds(id), Some(bounds), "{label} keeps {id}");
        assert!(
            context.debug_bounds(pill).is_none(),
            "{label} shows selection with its fill, not a pill"
        );
        assert!(bounds.top() >= switcher.top() && bounds.bottom() <= switcher.bottom());
        assert!(bounds.top() > identity.bottom());
    }
    assert!(
        items
            .windows(2)
            .all(|pair| pair[0].3.right() <= pair[1].3.left() && pair[0].3.top() == pair[1].3.top()),
        "the destinations sit in one row in menu order"
    );
}

struct FolderAccountSession {
    mail: Arc<dyn MailSession>,
    calendar: Arc<dyn CalendarSession>,
}

impl AccountSession for FolderAccountSession {
    fn mail_session(&self) -> Arc<dyn MailSession> {
        Arc::clone(&self.mail)
    }

    fn calendar_session(&self) -> Arc<dyn CalendarSession> {
        Arc::clone(&self.calendar)
    }

    fn remove_account_cache(
        &self,
    ) -> AccountSessionFuture<'_, Result<(), AccountCacheRemovalError>> {
        Box::pin(std::future::ready(Ok(())))
    }
}

/// A session factory whose mail session has synthetic folders, and the profile that owns them.
pub(super) fn folder_session_factory() -> (Arc<dyn AccountSessionFactory>, AccountProfile) {
    session_factory_with_lists(1, None)
}

/// Like `folder_session_factory`, with `message_count` messages in the Inbox. Given `events`, the
/// calendar session serves them from its cache instead of failing every call.
pub(super) fn session_factory_with_lists(
    message_count: usize,
    events: Option<Vec<CalendarOccurrence>>,
) -> (Arc<dyn AccountSessionFactory>, AccountProfile) {
    let (profile, cache, _) = fixture(synthetic_account_id());
    append_synthetic_messages(&cache, message_count);
    let mail: Arc<dyn MailSession> = Arc::new(MailWorkflow::new(
        profile.id().clone(),
        OfflineProvider {
            body_fetches: Arc::new(AtomicUsize::new(0)),
        },
        cache,
    ));
    let calendar: Arc<dyn CalendarSession> = match events {
        Some(events) => {
            let provider = CalendarTestProvider::default();
            provider.allow_calendar_sync();
            Arc::new(CalendarWorkflow::new(
                profile.id().clone(),
                provider,
                CalendarTestCache::with_events(events),
            ))
        }
        None => Arc::new(TestCalendarSession),
    };
    let factory: Arc<dyn AccountSessionFactory> = Arc::new(TestAccountSessionFactory {
        session: Arc::new(FolderAccountSession { mail, calendar }),
        fallback_removals: Arc::new(AtomicBool::new(false)),
        session_open_attempts: Arc::new(AtomicUsize::new(0)),
        opened_account_ids: Arc::new(Mutex::new(Vec::new())),
    });
    (factory, profile)
}

/// A workspace on Mail with synthetic folders, once the Inbox has loaded and sending is allowed.
pub(super) async fn open_mail_workspace(
    cx: &mut TestAppContext,
) -> (WorkspaceTestView, &mut VisualTestContext) {
    let (factory, profile) = folder_session_factory();
    let (view, context) = open_like_bootstrap(cx, factory);
    connect(&view, profile, context);
    click(context, "nav-mail");
    wait_for_ui_condition(context, |window, _| {
        window.try_find("folder:inbox").is_some()
            && window.find_by_label("New mail").disabled() != Some(true)
    })
    .await;
    (view, context)
}

fn destinations_pressed(context: &mut VisualTestContext) -> [(&'static str, Option<bool>); 4] {
    context.update(|window, _| {
        DESTINATIONS.map(|(label, _, _)| (label, window.find_by_label(label).checked()))
    })
}

fn folders_pressed(context: &mut VisualTestContext) -> [Option<bool>; 2] {
    context
        .update(|window, _| ["Inbox", "Archive"].map(|label| window.find_by_label(label).checked()))
}

#[gpui_kit::test]
async fn the_current_destination_and_folder_are_pressed_and_the_state_follows_selection(
    cx: &mut TestAppContext,
) {
    let (_view, context) = open_mail_workspace(cx).await;

    assert_eq!(
        destinations_pressed(context),
        [
            ("Mail", Some(true)),
            ("Calendar", Some(false)),
            ("Accounts", Some(false)),
            ("Settings", Some(false)),
        ]
    );
    assert_eq!(folders_pressed(context), [Some(true), Some(false)]);

    click(context, "folder:archive");
    assert_eq!(folders_pressed(context), [Some(false), Some(true)]);

    click(context, "nav-settings");
    assert_eq!(
        destinations_pressed(context),
        [
            ("Mail", Some(false)),
            ("Calendar", Some(false)),
            ("Accounts", Some(false)),
            ("Settings", Some(true)),
        ]
    );
}

#[gpui_kit::test]
async fn tab_order_follows_the_pane_from_top_to_bottom(cx: &mut TestAppContext) {
    let (_view, context) = open_mail_workspace(cx).await;

    for label in [
        "New mail", "Inbox", "Archive", "Mail", "Calendar", "Accounts", "Settings",
    ] {
        context.update(|window, cx| window.focus_next(cx));
        let focused = context.update(|window, _| window.find_by_label(label).focused());
        assert_eq!(focused, Some(true), "Tab reaches {label} in pane order");
    }
}

#[gpui_kit::test]
async fn clicking_another_folder_after_keyboard_focus_leaves_no_ring(cx: &mut TestAppContext) {
    let (_view, context) = open_mail_workspace(cx).await;
    for _ in 0..3 {
        press_binding(context, "tab");
    }
    assert!(is_focused(context, "Archive"), "Tab reached Archive");
    assert!(focus_ring_is_painted_around(context, "folder:archive"));

    click(context, "folder:inbox");

    assert!(!focus_ring_is_painted_around(context, "folder:inbox"));
    assert!(!focus_ring_is_painted_around(context, "folder:archive"));
}
