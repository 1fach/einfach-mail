use std::{
    collections::VecDeque,
    future::{Future, ready},
    sync::{
        Arc, Mutex,
        atomic::{AtomicUsize, Ordering},
    },
    time::SystemTime,
};

use einfach_mail_domain::{
    AccountId, FolderId, FolderReference, FollowUpFlagStatus, MailAction, MailCapabilities,
    MailDraft, MailFolder, MailFolderKind, MailFolderKindResolution, MailMessage, MailReplyDraft,
    MailSendOperationId, MessageBody, MessageDeltaLink, MessageDeltaPage, MessageId,
    PendingMailSend, ReadState,
};

use crate::{
    MailCache, MailCacheError, MailOperationError, MailProvider, MailSendProviderError,
    MailSyncState, MailWorkflow, MessageDeltaRequest, MessageDeltaResponse,
    shared::{recovery::AccountWorkflowRecovery, reservations::OperationReservations},
};

use super::*;

#[derive(Clone)]
struct QueryCache {
    folders: Arc<Vec<MailFolder>>,
    list_calls: Arc<AtomicUsize>,
    mutation_calls: Arc<AtomicUsize>,
}

impl QueryCache {
    fn new(folders: Vec<MailFolder>) -> Self {
        Self {
            folders: Arc::new(folders),
            list_calls: Arc::new(AtomicUsize::new(0)),
            mutation_calls: Arc::new(AtomicUsize::new(0)),
        }
    }
}

macro_rules! unavailable_cache_read {
    ($name:ident($($argument:ident: $argument_type:ty),* $(,)?) -> $output:ty) => {
        fn $name(
            &self,
            $($argument: $argument_type),*
        ) -> impl Future<Output = Result<$output, MailCacheError>> + Send + '_ {
            $(let _ = $argument;)*
            ready(Err(MailCacheError::Unavailable))
        }
    };
}

macro_rules! unavailable_cache_write {
    ($name:ident($($argument:ident: $argument_type:ty),* $(,)?) -> $output:ty) => {
        fn $name(
            &self,
            $($argument: $argument_type),*
        ) -> impl Future<Output = Result<$output, MailCacheError>> + Send + '_ {
            $(let _ = $argument;)*
            self.mutation_calls.fetch_add(1, Ordering::Relaxed);
            ready(Err(MailCacheError::Unavailable))
        }
    };
}

impl MailCache for QueryCache {
    unavailable_cache_write!(
        replace_folders(_account_id: &AccountId, _folders: Vec<MailFolder>) -> ()
    );
    unavailable_cache_read!(has_unresolved_folder_kinds(_account_id: &AccountId) -> bool);
    unavailable_cache_write!(
        store_folder_kinds(_account_id: &AccountId, _resolution: MailFolderKindResolution) -> ()
    );
    unavailable_cache_write!(
        ensure_account_sync_scope(_account_id: &AccountId, _initial_cutoff: SystemTime) -> ()
    );
    unavailable_cache_write!(
        ensure_sync_state(_folder: &FolderReference, _initial_cutoff: SystemTime) -> MailSyncState
    );
    unavailable_cache_read!(load_sync_state(_folder: &FolderReference) -> Option<MailSyncState>);
    unavailable_cache_write!(
        commit_delta_page(
            _folder: &FolderReference,
            _expected_state: &MailSyncState,
            _page: MessageDeltaPage,
            _completed_at: SystemTime,
        ) -> MailSyncState
    );
    unavailable_cache_write!(
        begin_full_resync(
            _folder: &FolderReference,
            _expected_state: &MailSyncState,
            _reset_link: MessageDeltaLink,
        ) -> MailSyncState
    );

    fn list_folders(
        &self,
        _account_id: &AccountId,
    ) -> impl Future<Output = Result<Vec<MailFolder>, MailCacheError>> + Send + '_ {
        self.list_calls.fetch_add(1, Ordering::Relaxed);
        ready(Ok(self.folders.as_ref().clone()))
    }

    unavailable_cache_read!(list_messages(_folder: &FolderReference) -> Vec<MailMessage>);
    unavailable_cache_read!(
        read_message(
            _folder: &FolderReference,
            _message_id: &MessageId,
        ) -> Option<(MailMessage, Option<MessageBody>)>
    );
    unavailable_cache_read!(
        message_read_state(_folder: &FolderReference, _message_id: &MessageId) -> Option<ReadState>
    );
    unavailable_cache_write!(
        set_message_read_state(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _read_state: ReadState,
        ) -> ()
    );
    unavailable_cache_read!(folder_write_sync_required(_folder: &FolderReference) -> bool);
    unavailable_cache_write!(require_folder_write_sync(_folder: &FolderReference) -> ());
    unavailable_cache_write!(clear_folder_write_sync_requirement(_folder: &FolderReference) -> ());
    unavailable_cache_write!(
        set_message_follow_up_flag_status(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _status: FollowUpFlagStatus,
        ) -> ()
    );
    unavailable_cache_write!(
        move_message(
            _source_folder: &FolderReference,
            _destination_folder: &FolderReference,
            _source_message_id: &MessageId,
            _destination_message_id: &MessageId,
        ) -> ()
    );
    unavailable_cache_write!(
        copy_message(
            _source_folder: &FolderReference,
            _destination_folder: &FolderReference,
            _source_message_id: &MessageId,
            _destination_message_id: &MessageId,
        ) -> ()
    );
    unavailable_cache_write!(
        store_message_body(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _body: MessageBody,
        ) -> ()
    );
    unavailable_cache_read!(load_pending_send(_account_id: &AccountId) -> Option<PendingMailSend>);
    unavailable_cache_write!(stage_pending_send(_pending: &PendingMailSend) -> ());
    unavailable_cache_write!(
        clear_pending_send(_account_id: &AccountId, _operation_id: MailSendOperationId) -> ()
    );
}

#[derive(Clone)]
struct QueryProvider {
    account_id: AccountId,
    capabilities: MailCapabilities,
    hierarchy: Arc<Mutex<VecDeque<Result<FolderHierarchySnapshot, MailOperationError>>>>,
    folder_kinds: Arc<Mutex<Result<MailFolderKindResolution, MailOperationError>>>,
    capability_calls: Arc<AtomicUsize>,
    hierarchy_calls: Arc<AtomicUsize>,
    folder_kind_calls: Arc<AtomicUsize>,
    writes: Arc<AtomicUsize>,
}

impl QueryProvider {
    fn new(account_id: AccountId, capabilities: MailCapabilities) -> Self {
        Self {
            account_id,
            capabilities,
            hierarchy: Arc::new(Mutex::new(VecDeque::new())),
            folder_kinds: Arc::new(Mutex::new(Err(MailOperationError::UnsupportedOperation))),
            capability_calls: Arc::new(AtomicUsize::new(0)),
            hierarchy_calls: Arc::new(AtomicUsize::new(0)),
            folder_kind_calls: Arc::new(AtomicUsize::new(0)),
            writes: Arc::new(AtomicUsize::new(0)),
        }
    }

    fn queue_hierarchy(&self, snapshot: Result<FolderHierarchySnapshot, MailOperationError>) {
        self.hierarchy
            .lock()
            .expect("synthetic hierarchy queue mutex is healthy")
            .push_back(snapshot);
    }

    fn set_folder_kinds(&self, resolution: Result<MailFolderKindResolution, MailOperationError>) {
        *self
            .folder_kinds
            .lock()
            .expect("synthetic folder-kind mutex is healthy") = resolution;
    }
}

macro_rules! unsupported_provider_read {
    ($name:ident($($argument:ident: $argument_type:ty),* $(,)?) -> $output:ty) => {
        fn $name(
            &self,
            $($argument: $argument_type),*
        ) -> impl Future<Output = Result<$output, MailOperationError>> + Send + '_ {
            $(let _ = $argument;)*
            ready(Err(MailOperationError::UnsupportedOperation))
        }
    };
}

impl MailProvider for QueryProvider {
    fn mail_capabilities(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailCapabilities, MailOperationError>> + Send + '_ {
        self.capability_calls.fetch_add(1, Ordering::Relaxed);
        if account_id != &self.account_id {
            return ready(Err(MailOperationError::AccountMismatch));
        }
        ready(Ok(self.capabilities))
    }

    unsupported_provider_read!(list_folders(_account_id: &AccountId) -> Vec<MailFolder>);

    fn fresh_folder_hierarchy(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<FolderHierarchySnapshot, MailOperationError>> + Send + '_ {
        self.hierarchy_calls.fetch_add(1, Ordering::Relaxed);
        if account_id != &self.account_id {
            return ready(Err(MailOperationError::AccountMismatch));
        }
        let result = self
            .hierarchy
            .lock()
            .expect("synthetic hierarchy queue mutex is healthy")
            .pop_front()
            .unwrap_or(Err(MailOperationError::UnsupportedOperation));
        ready(result)
    }

    unsupported_provider_read!(
        message_delta_page(
            _folder: &FolderReference,
            _request: MessageDeltaRequest,
        ) -> MessageDeltaResponse
    );
    unsupported_provider_read!(
        fetch_message_body(_folder: &FolderReference, _message_id: &MessageId) -> MessageBody
    );
    unsupported_provider_read!(
        set_message_read_state(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _requested: ReadState,
        ) -> ReadState
    );
    unsupported_provider_read!(
        set_message_follow_up_flag_status(
            _folder: &FolderReference,
            _message_id: &MessageId,
            _status: FollowUpFlagStatus,
        ) -> FollowUpFlagStatus
    );
    unsupported_provider_read!(
        move_message(
            _source_folder: &FolderReference,
            _message_id: &MessageId,
            _destination_folder: &FolderReference,
        ) -> MessageId
    );
    unsupported_provider_read!(
        copy_message(
            _source_folder: &FolderReference,
            _message_id: &MessageId,
            _destination_folder: &FolderReference,
        ) -> MessageId
    );
    unsupported_provider_read!(
        well_known_folder(
            _account_id: &AccountId,
            _folder: MailFolderKind,
        ) -> Option<FolderReference>
    );

    fn folder_kinds(
        &self,
        account_id: &AccountId,
    ) -> impl Future<Output = Result<MailFolderKindResolution, MailOperationError>> + Send + '_
    {
        self.folder_kind_calls.fetch_add(1, Ordering::Relaxed);
        if account_id != &self.account_id {
            return ready(Err(MailOperationError::AccountMismatch));
        }
        let result = self
            .folder_kinds
            .lock()
            .expect("synthetic folder-kind mutex is healthy")
            .clone();
        ready(result)
    }

    fn move_folder(
        &self,
        _account_id: &AccountId,
        _request: FolderMoveRequest,
    ) -> impl Future<Output = Result<FolderReference, MailOperationError>> + Send + '_ {
        self.writes.fetch_add(1, Ordering::Relaxed);
        ready(Err(MailOperationError::UnsupportedOperation))
    }

    fn send_mail(
        &self,
        _account_id: &AccountId,
        _draft: MailDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }

    fn reply_to_message(
        &self,
        _account_id: &AccountId,
        _draft: MailReplyDraft,
    ) -> impl Future<Output = Result<(), MailSendProviderError>> + Send + '_ {
        ready(Err(MailSendProviderError::UnsupportedOperation))
    }
}

struct QueryWorkflow {
    source: FolderReference,
    provider: QueryProvider,
    cache: QueryCache,
    recovery: Arc<AccountWorkflowRecovery>,
    reservations: OperationReservations,
    workflow: MailWorkflow<QueryProvider, QueryCache>,
}

impl QueryWorkflow {
    fn new(
        account_id: AccountId,
        source: FolderReference,
        folders: Vec<MailFolder>,
        folder_kinds: Result<MailFolderKindResolution, MailOperationError>,
        sync_ready: bool,
        supports_move_folder: bool,
    ) -> Self {
        let capabilities = if supports_move_folder {
            MailCapabilities::from_actions([MailAction::MoveFolder])
        } else {
            MailCapabilities::from_actions([])
        };
        let provider = QueryProvider::new(account_id.clone(), capabilities);
        provider.set_folder_kinds(folder_kinds);
        let cache = QueryCache::new(folders);
        let recovery = Arc::new(AccountWorkflowRecovery::default());
        if sync_ready {
            recovery.mark_mail_sync_ready();
        }
        let reservations = OperationReservations::default();
        let workflow = MailWorkflow::with_reservations(
            account_id.clone(),
            provider.clone(),
            cache.clone(),
            reservations.clone(),
            Arc::clone(&recovery),
        );
        Self {
            source,
            provider,
            cache,
            recovery,
            reservations,
            workflow,
        }
    }

    fn query(&self) -> impl Future<Output = Result<Vec<MailFolder>, MailWorkflowError>> + '_ {
        self.workflow.list_folder_move_destinations(&self.source)
    }
}

fn account(id: &str) -> AccountId {
    AccountId::try_from(id.to_owned()).expect("synthetic account ID is valid")
}

fn folder(account_id: &AccountId, id: &str) -> FolderReference {
    FolderReference::new(
        account_id.clone(),
        FolderId::try_from(id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

fn entry(
    reference: &FolderReference,
    parent: Option<FolderReference>,
    hidden: bool,
    kind: FolderHierarchyEntryKind,
) -> FolderHierarchyEntry {
    FolderHierarchyEntry::new(reference.clone(), parent, hidden, kind)
}

fn snapshot(account_id: &AccountId, entries: Vec<FolderHierarchyEntry>) -> FolderHierarchySnapshot {
    FolderHierarchySnapshot::try_new(
        account_id.clone(),
        folder(account_id, "synthetic-mailbox-root"),
        entries,
    )
    .expect("synthetic folder hierarchy is valid")
}

fn ordinary(reference: &FolderReference, parent: Option<FolderReference>) -> FolderHierarchyEntry {
    entry(
        reference,
        parent,
        false,
        FolderHierarchyEntryKind::OrdinaryMailFolder,
    )
}

fn cached_folder(
    reference: &FolderReference,
    parent: Option<FolderReference>,
    display_name: &str,
) -> MailFolder {
    MailFolder::new(reference.clone(), parent, display_name.to_owned())
        .expect("synthetic cached folder is valid")
}

fn resolved_absent_kinds() -> MailFolderKindResolution {
    let mut resolution = MailFolderKindResolution::new();
    for kind in [
        MailFolderKind::Inbox,
        MailFolderKind::SentItems,
        MailFolderKind::Drafts,
        MailFolderKind::DeletedItems,
        MailFolderKind::JunkEmail,
        MailFolderKind::Archive,
    ] {
        resolution.confirm_absent(kind);
    }
    resolution
}

#[test]
fn foreign_source_refuses_before_any_provider_or_cache_read() {
    let account_id = account("synthetic-account");
    let foreign_source = folder(&account("other-account"), "synthetic-source");
    let workflow = QueryWorkflow::new(
        account_id,
        foreign_source,
        Vec::new(),
        Ok(resolved_absent_kinds()),
        true,
        true,
    );

    assert_eq!(
        smol::block_on(workflow.query()),
        Err(MailWorkflowError::AccountMismatch)
    );
    assert_eq!(
        workflow.provider.capability_calls.load(Ordering::Relaxed),
        0
    );
    assert_eq!(workflow.provider.hierarchy_calls.load(Ordering::Relaxed), 0);
    assert_eq!(workflow.cache.list_calls.load(Ordering::Relaxed), 0);
    assert!(workflow.recovery.mail_sync_ready());
}

#[test]
fn move_capability_and_account_readiness_refuse_before_hierarchy_read() {
    let account_id = account("synthetic-account");
    let source = folder(&account_id, "synthetic-source");
    let unavailable_capability = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        Vec::new(),
        Ok(resolved_absent_kinds()),
        true,
        false,
    );

    assert_eq!(
        smol::block_on(unavailable_capability.query()),
        Err(MailWorkflowError::Provider(
            MailOperationError::UnsupportedOperation
        ))
    );
    assert_eq!(
        unavailable_capability
            .provider
            .capability_calls
            .load(Ordering::Relaxed),
        1
    );
    assert_eq!(
        unavailable_capability
            .provider
            .hierarchy_calls
            .load(Ordering::Relaxed),
        0
    );
    assert_eq!(
        unavailable_capability
            .cache
            .list_calls
            .load(Ordering::Relaxed),
        0
    );

    let not_ready = QueryWorkflow::new(
        account_id,
        source,
        Vec::new(),
        Ok(resolved_absent_kinds()),
        false,
        true,
    );
    assert_eq!(
        smol::block_on(not_ready.query()),
        Err(MailWorkflowError::AccountSyncRequired)
    );
    assert_eq!(
        not_ready.provider.capability_calls.load(Ordering::Relaxed),
        1
    );
    assert_eq!(
        not_ready.provider.hierarchy_calls.load(Ordering::Relaxed),
        0
    );
    assert_eq!(not_ready.cache.list_calls.load(Ordering::Relaxed), 0);
    assert!(!not_ready.recovery.mail_sync_ready());
}

#[test]
fn candidates_use_one_fresh_snapshot_and_exclude_source_and_descendants() {
    let account_id = account("synthetic-account");
    let source = folder(&account_id, "synthetic-source");
    let source_child = folder(&account_id, "synthetic-source-child");
    let source_grandchild = folder(&account_id, "synthetic-source-grandchild");
    let destination = folder(&account_id, "synthetic-destination");
    let nested_destination = folder(&account_id, "synthetic-nested-destination");
    let hidden = folder(&account_id, "synthetic-hidden");
    let search = folder(&account_id, "synthetic-search");
    let unsupported = folder(&account_id, "synthetic-unsupported");
    let cache_only = folder(&account_id, "synthetic-cache-only");
    let snapshot = snapshot(
        &account_id,
        vec![
            ordinary(&source, None),
            ordinary(&source_child, Some(source.clone())),
            ordinary(&source_grandchild, Some(source_child.clone())),
            ordinary(&destination, None),
            ordinary(&nested_destination, Some(destination.clone())),
            entry(
                &hidden,
                None,
                true,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
            entry(&search, None, false, FolderHierarchyEntryKind::SearchFolder),
            entry(
                &unsupported,
                None,
                false,
                FolderHierarchyEntryKind::Unsupported,
            ),
        ],
    );
    let destination_row = cached_folder(&destination, None, "Fresh destination label")
        .with_kind(Some(MailFolderKind::Archive));
    let nested_row = cached_folder(
        &nested_destination,
        Some(destination.clone()),
        "Nested destination label",
    );
    let workflow = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        vec![
            cached_folder(&source, None, "Source"),
            cached_folder(&source_child, Some(source.clone()), "Source child"),
            cached_folder(&source_grandchild, Some(source_child), "Source grandchild"),
            destination_row.clone(),
            nested_row.clone(),
            cached_folder(&hidden, None, "Hidden cache row"),
            cached_folder(&search, None, "Search cache row"),
            cached_folder(&unsupported, None, "Unsupported cache row"),
            cached_folder(&cache_only, None, "Cache-only row"),
        ],
        Ok(resolved_absent_kinds()),
        true,
        true,
    );
    workflow.provider.queue_hierarchy(Ok(snapshot));
    let reservation = match workflow.reservations.reserve_account(&account_id) {
        Ok(reservation) => reservation,
        Err(_) => panic!("synthetic account reservation is available"),
    };

    let candidates = smol::block_on(workflow.query()).expect("fresh candidates are available");

    assert_eq!(candidates, vec![destination_row, nested_row]);
    assert_eq!(
        workflow.provider.capability_calls.load(Ordering::Relaxed),
        1
    );
    assert_eq!(workflow.provider.hierarchy_calls.load(Ordering::Relaxed), 1);
    assert_eq!(
        workflow.provider.folder_kind_calls.load(Ordering::Relaxed),
        1
    );
    assert_eq!(workflow.cache.list_calls.load(Ordering::Relaxed), 1);
    assert_eq!(workflow.provider.writes.load(Ordering::Relaxed), 0);
    assert_eq!(workflow.cache.mutation_calls.load(Ordering::Relaxed), 0);
    assert!(workflow.recovery.mail_sync_ready());
    drop(reservation);
}

#[test]
fn source_must_be_visible_ordinary_and_have_resolved_protected_identities() {
    let account_id = account("synthetic-account");
    let source = folder(&account_id, "synthetic-source");
    let hidden_source = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        Vec::new(),
        Ok(resolved_absent_kinds()),
        true,
        true,
    );
    hidden_source.provider.queue_hierarchy(Ok(snapshot(
        &account_id,
        vec![entry(
            &source,
            None,
            true,
            FolderHierarchyEntryKind::OrdinaryMailFolder,
        )],
    )));
    assert_eq!(
        smol::block_on(hidden_source.query()),
        Err(MailWorkflowError::FolderNotFound)
    );
    assert_eq!(
        hidden_source
            .provider
            .hierarchy_calls
            .load(Ordering::Relaxed),
        1
    );
    assert_eq!(hidden_source.cache.list_calls.load(Ordering::Relaxed), 0);

    let unsupported_source = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        Vec::new(),
        Ok(resolved_absent_kinds()),
        true,
        true,
    );
    unsupported_source.provider.queue_hierarchy(Ok(snapshot(
        &account_id,
        vec![entry(
            &source,
            None,
            false,
            FolderHierarchyEntryKind::SearchFolder,
        )],
    )));
    assert_eq!(
        smol::block_on(unsupported_source.query()),
        Err(MailWorkflowError::UnsupportedFolderType)
    );
    assert_eq!(
        unsupported_source.cache.list_calls.load(Ordering::Relaxed),
        0
    );

    let mut protected_kinds = resolved_absent_kinds();
    assert!(protected_kinds.assign(MailFolderKind::Inbox, source.folder_id().clone()));
    let protected_source = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        Vec::new(),
        Ok(protected_kinds),
        true,
        true,
    );
    protected_source
        .provider
        .queue_hierarchy(Ok(snapshot(&account_id, vec![ordinary(&source, None)])));
    assert_eq!(
        smol::block_on(protected_source.query()),
        Err(MailWorkflowError::WellKnownFolder)
    );
    assert_eq!(
        protected_source
            .provider
            .folder_kind_calls
            .load(Ordering::Relaxed),
        1
    );
    assert_eq!(protected_source.cache.list_calls.load(Ordering::Relaxed), 0);

    let unresolved_source = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        Vec::new(),
        Ok(MailFolderKindResolution::new()),
        true,
        true,
    );
    unresolved_source
        .provider
        .queue_hierarchy(Ok(snapshot(&account_id, vec![ordinary(&source, None)])));
    assert_eq!(
        smol::block_on(unresolved_source.query()),
        Err(MailWorkflowError::FolderKindsUnresolved)
    );
    assert_eq!(
        unresolved_source
            .provider
            .folder_kind_calls
            .load(Ordering::Relaxed),
        1
    );
    assert_eq!(
        unresolved_source.cache.list_calls.load(Ordering::Relaxed),
        0
    );
}

#[test]
fn missing_or_changed_cached_labels_refuse_the_whole_candidate_list() {
    let account_id = account("synthetic-account");
    let source = folder(&account_id, "synthetic-source");
    let first = folder(&account_id, "synthetic-first-destination");
    let second = folder(&account_id, "synthetic-second-destination");
    let stale_parent = folder(&account_id, "synthetic-stale-parent");
    let hierarchy = snapshot(
        &account_id,
        vec![
            ordinary(&source, None),
            ordinary(&first, None),
            ordinary(&second, None),
        ],
    );

    let changed_parent = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        vec![
            cached_folder(&first, None, "First label"),
            cached_folder(&second, Some(stale_parent.clone()), "Stale second label"),
        ],
        Ok(resolved_absent_kinds()),
        true,
        true,
    );
    changed_parent
        .provider
        .queue_hierarchy(Ok(hierarchy.clone()));
    assert_eq!(
        smol::block_on(changed_parent.query()),
        Err(MailWorkflowError::FolderHierarchyChanged)
    );
    assert_eq!(
        changed_parent
            .provider
            .hierarchy_calls
            .load(Ordering::Relaxed),
        1
    );
    assert_eq!(changed_parent.cache.list_calls.load(Ordering::Relaxed), 1);
    assert_eq!(
        changed_parent.cache.mutation_calls.load(Ordering::Relaxed),
        0
    );
    assert_eq!(changed_parent.provider.writes.load(Ordering::Relaxed), 0);
    assert!(changed_parent.recovery.mail_sync_ready());

    let foreign_id_row = cached_folder(
        &folder(&account("other-account"), second.folder_id().as_str()),
        None,
        "Wrong account label",
    );
    let missing_reference = QueryWorkflow::new(
        account_id.clone(),
        source.clone(),
        vec![cached_folder(&first, None, "First label"), foreign_id_row],
        Ok(resolved_absent_kinds()),
        true,
        true,
    );
    missing_reference.provider.queue_hierarchy(Ok(hierarchy));
    assert_eq!(
        smol::block_on(missing_reference.query()),
        Err(MailWorkflowError::FolderHierarchyChanged)
    );
    assert_eq!(
        missing_reference.cache.list_calls.load(Ordering::Relaxed),
        1
    );
    assert_eq!(
        missing_reference
            .cache
            .mutation_calls
            .load(Ordering::Relaxed),
        0
    );
    assert_eq!(missing_reference.provider.writes.load(Ordering::Relaxed), 0);
    assert!(missing_reference.recovery.mail_sync_ready());
}
