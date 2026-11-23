#[test]
fn a_throttled_read_state_write_is_a_known_failure_and_never_unknown() {
    let throttled = EwsStateWriteError::Throttled(Throttle::advised(Duration::from_secs(4)));

    assert_eq!(
        state_write_failure(throttled),
        MailOperationError::RateLimited {
            retry_after: Some(Duration::from_secs(4)),
        }
    );
    assert_eq!(
        state_write_failure(EwsStateWriteError::OutcomeUnknown),
        MailOperationError::MessageUpdateOutcomeUnknown
    );
    assert_eq!(
        state_write_failure(EwsStateWriteError::NotDispatched(
            EwsError::ServiceUnavailable
        )),
        MailOperationError::ServiceUnavailable
    );
}

#[tokio::test]
async fn ews_read_state_rejects_accounts_without_capability_before_network_access() {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let profile = profile_for(&settings, None).expect("synthetic EWS profile is valid");
    let account_id = profile.id().clone();
    let transport = EwsTransport::new(
        settings.endpoint(),
        settings.username().to_owned(),
        SecretString::from("synthetic-only"),
    )
    .expect("synthetic EWS transport starts without connecting");
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await =
        Some(std::sync::Arc::new(EwsSession { profile, transport }));
    let folder = FolderReference::new(
        account_id.clone(),
        FolderId::try_from("synthetic-folder".to_owned())
            .expect("synthetic folder ID is valid"),
    );
    let message_id = MessageId::try_from("synthetic-message-id".to_owned())
        .expect("synthetic message ID is valid");

    assert_eq!(
        provider
            .set_message_read_state(&folder, &message_id, ReadState::Read)
            .await,
        Err(MailOperationError::UnsupportedOperation)
    );
}

#[tokio::test]
async fn ews_folder_kinds_require_the_signed_in_account_before_network_access() {
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");
    assert_eq!(
        provider.folder_kinds(&other_account).await,
        Err(MailOperationError::SignInRequired)
    );

    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let profile = profile_for(&settings, None).expect("synthetic EWS profile is valid");
    let transport = EwsTransport::new(
        settings.endpoint(),
        settings.username().to_owned(),
        SecretString::from("synthetic-only"),
    )
    .expect("synthetic EWS transport starts without connecting");
    *provider.session.write().await =
        Some(std::sync::Arc::new(EwsSession { profile, transport }));

    assert_eq!(
        provider.folder_kinds(&other_account).await,
        Err(MailOperationError::AccountMismatch)
    );
}

async fn provider_with_session(
    server_version: Option<ExchangeProductVersion>,
) -> (ExchangeEwsProvider<EmptySettingsStore>, AccountId) {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let profile = profile_for(&settings, server_version).expect("synthetic EWS profile is valid");
    let account_id = profile.id().clone();
    let transport = EwsTransport::new(
        settings.endpoint(),
        settings.username().to_owned(),
        SecretString::from("synthetic-only"),
    )
    .expect("synthetic EWS transport starts without connecting");
    let provider = ExchangeEwsProvider::new(EmptySettingsStore);
    *provider.session.write().await =
        Some(std::sync::Arc::new(EwsSession { profile, transport }));
    (provider, account_id)
}

#[tokio::test]
async fn ews_mail_capabilities_follow_the_session_profile() {
    let (without_evidence, account_id) = provider_with_session(None).await;
    assert_eq!(
        without_evidence.mail_capabilities(&account_id).await,
        Ok(MailCapabilities::read_only())
    );

    let info = ServerVersionInfo {
        major_version: Some("15".to_owned()),
        minor_version: Some("0".to_owned()),
        major_build_number: Some("847".to_owned()),
        minor_build_number: Some("32".to_owned()),
        version: Some("Exchange2013_SP1".to_owned()),
    };
    let version = ExchangeProductVersion::from_server_version_info(&info)
        .expect("synthetic Exchange product version parses");
    let (with_evidence, account_id) = provider_with_session(Some(version)).await;
    let capabilities = with_evidence
        .mail_capabilities(&account_id)
        .await
        .expect("EWS capabilities are available");
    assert!(
        capabilities.supports(MailAction::RenameFolder),
        "RenameFolder is available at the minimum build",
    );
    assert!(
        capabilities.supports(MailAction::MoveFolder),
        "MoveFolder is available at the minimum build",
    );
    assert_eq!(
        capabilities,
        MailCapabilities::from_actions([
            MailAction::SetReadState,
            MailAction::SetFollowUpFlagStatus,
            MailAction::Move,
            MailAction::Delete,
            MailAction::SetJunkStatus,
            MailAction::Copy,
            MailAction::CreateFolder,
            MailAction::RenameFolder,
            MailAction::MoveFolder,
        ])
    );
}

#[test]
fn ews_folder_read_capability_stays_off_at_and_above_minimum_build() {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let capabilities = |version| {
        profile_for(&settings, version)
            .expect("synthetic EWS profile is valid")
            .capabilities()
            .mail()
    };

    for (case, version) in [
        ("unknown version", None),
        ("below minimum", Some(product_version(("847", "31")))),
        ("minimum build", Some(product_version(("847", "32")))),
        ("newer build", Some(product_version(("2507", "10")))),
    ] {
        assert!(
            !capabilities(version).supports(MailAction::MarkFolderRead),
            "MarkFolderRead stays off for {case}"
        );
    }
}

fn product_version(build: (&str, &str)) -> ExchangeProductVersion {
    let info = ServerVersionInfo {
        major_version: Some("15".to_owned()),
        minor_version: Some("0".to_owned()),
        major_build_number: Some(build.0.to_owned()),
        minor_build_number: Some(build.1.to_owned()),
        version: Some("Exchange2013_SP1".to_owned()),
    };
    ExchangeProductVersion::from_server_version_info(&info)
        .expect("synthetic Exchange product version parses")
}

#[test]
fn ews_copy_capability_requires_known_minimum_build() {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let capabilities = |version| {
        profile_for(&settings, version)
            .expect("synthetic EWS profile is valid")
            .capabilities()
            .mail()
    };
    let enabled = MailCapabilities::from_actions([
        MailAction::SetReadState,
        MailAction::SetFollowUpFlagStatus,
        MailAction::Move,
        MailAction::Delete,
        MailAction::SetJunkStatus,
        MailAction::Copy,
        MailAction::CreateFolder,
        MailAction::RenameFolder,
        MailAction::MoveFolder,
    ]);

    assert_eq!(capabilities(Some(product_version(("847", "32")))), enabled);
    assert_eq!(capabilities(Some(product_version(("2507", "10")))), enabled);
    for below in [
        Some(product_version(("847", "31"))),
        Some(product_version(("516", "32"))),
        None,
    ] {
        assert_eq!(capabilities(below), MailCapabilities::read_only());
    }
    for action in [MailAction::Send, MailAction::Reply] {
        assert!(
            !capabilities(Some(product_version(("847", "32")))).supports(action),
            "{action:?} stays off"
        );
    }
}

#[test]
fn ews_profile_advertises_move_folder_only_at_or_above_the_minimum_build() {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let supports_move_folder = |version| {
        profile_for(&settings, version)
            .expect("synthetic EWS profile is valid")
            .capabilities()
            .mail()
            .supports(MailAction::MoveFolder)
    };

    assert!(
        !supports_move_folder(None),
        "MoveFolder stays off when the Exchange version is unknown",
    );
    assert!(
        !supports_move_folder(Some(product_version(("847", "31")))),
        "MoveFolder stays off below the minimum build",
    );
    assert!(
        supports_move_folder(Some(product_version(("847", "32")))),
        "MoveFolder is available at the minimum build",
    );
    assert!(
        supports_move_folder(Some(product_version(("2507", "10")))),
        "MoveFolder is available above the minimum build",
    );
}

#[test]
fn ews_profile_advertises_move_at_or_above_the_minimum_build() {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let supports_move = |version| {
        profile_for(&settings, version)
            .expect("synthetic EWS profile is valid")
            .capabilities()
            .mail()
            .supports(MailAction::Move)
    };

    assert!(supports_move(Some(product_version(("847", "32")))));
    assert!(supports_move(Some(product_version(("2507", "10")))));
    for below in [
        Some(product_version(("847", "31"))),
        Some(product_version(("516", "32"))),
        None,
    ] {
        assert!(!supports_move(below));
    }
}

#[test]
fn ews_profile_advertises_create_folder_only_at_or_above_the_minimum_build() {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let supports_create_folder = |version| {
        profile_for(&settings, version)
            .expect("synthetic EWS profile is valid")
            .capabilities()
            .mail()
            .supports(MailAction::CreateFolder)
    };

    assert!(supports_create_folder(Some(product_version(("847", "32")))));
    assert!(supports_create_folder(Some(product_version(("2507", "10")))));
    for below in [
        Some(product_version(("847", "31"))),
        Some(product_version(("516", "32"))),
        None,
    ] {
        assert!(!supports_create_folder(below));
    }
}

#[test]
fn ews_profile_advertises_rename_folder_only_at_or_above_the_minimum_build() {
    let settings = ExchangeEwsAccountSettings::new(
        "https://exchange.example.test/EWS/Exchange.asmx".to_owned(),
        "ada@example.test".to_owned(),
        "EXAMPLE\\ada".to_owned(),
    );
    let supports_rename_folder = |version| {
        profile_for(&settings, version)
            .expect("synthetic EWS profile is valid")
            .capabilities()
            .mail()
            .supports(MailAction::RenameFolder)
    };

    assert!(supports_rename_folder(Some(product_version(("847", "32")))));
    assert!(supports_rename_folder(Some(product_version(("2507", "10")))));
    for below in [
        Some(product_version(("847", "31"))),
        Some(product_version(("516", "32"))),
        None,
    ] {
        assert!(!supports_rename_folder(below));
    }
}

#[tokio::test]
async fn ews_flag_write_rejects_accounts_without_capability_before_network_access() {
    let (provider, account_id) = provider_with_session(None).await;
    let folder = FolderReference::new(
        account_id,
        FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID is valid"),
    );
    let message_id = MessageId::try_from("synthetic-message-id".to_owned())
        .expect("synthetic message ID is valid");

    for status in [FollowUpFlagStatus::Flagged, FollowUpFlagStatus::NotFlagged] {
        assert_eq!(
            provider
                .set_message_follow_up_flag_status(&folder, &message_id, status)
                .await,
            Err(MailOperationError::UnsupportedOperation)
        );
    }
}

#[tokio::test]
async fn complete_status_is_unsupported_before_network_access() {
    let (provider, account_id) = provider_with_session(Some(product_version(("847", "32")))).await;
    let folder = FolderReference::new(
        account_id,
        FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID is valid"),
    );
    let message_id = MessageId::try_from("synthetic-message-id".to_owned())
        .expect("synthetic message ID is valid");

    assert_eq!(
        provider
            .set_message_follow_up_flag_status(&folder, &message_id, FollowUpFlagStatus::Complete)
            .await,
        Err(MailOperationError::UnsupportedOperation)
    );
}

#[tokio::test]
async fn ews_flag_write_requires_the_signed_in_account() {
    let (provider, _) = provider_with_session(Some(product_version(("847", "32")))).await;
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");
    let folder = FolderReference::new(
        other_account,
        FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID is valid"),
    );
    let message_id = MessageId::try_from("synthetic-message-id".to_owned())
        .expect("synthetic message ID is valid");

    assert_eq!(
        provider
            .set_message_follow_up_flag_status(&folder, &message_id, FollowUpFlagStatus::Flagged)
            .await,
        Err(MailOperationError::AccountMismatch)
    );
}

#[tokio::test]
async fn ews_mail_capabilities_require_the_signed_in_account() {
    let signed_out = ExchangeEwsProvider::new(EmptySettingsStore);
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");
    assert_eq!(
        signed_out.mail_capabilities(&other_account).await,
        Err(MailOperationError::SignInRequired)
    );

    let (provider, _) = provider_with_session(None).await;
    assert_eq!(
        provider.mail_capabilities(&other_account).await,
        Err(MailOperationError::AccountMismatch)
    );
}

#[tokio::test]
async fn ews_move_rejects_accounts_without_capability_before_network_access() {
    for version in [None, Some(product_version(("847", "31")))] {
        let (provider, account_id) = provider_with_session(version).await;
        let capabilities = provider
            .mail_capabilities(&account_id)
            .await
            .expect("the signed-in account has mail capabilities");
        assert!(!capabilities.supports(MailAction::Move), "{version:?}");
        assert!(!capabilities.supports(MailAction::Delete), "{version:?}");
        let source = FolderReference::new(
            account_id.clone(),
            FolderId::try_from("synthetic-source".to_owned())
                .expect("synthetic folder ID is valid"),
        );
        let destination = FolderReference::new(
            account_id,
            FolderId::try_from("synthetic-destination".to_owned())
                .expect("synthetic folder ID is valid"),
        );
        let message_id = MessageId::try_from("synthetic-message-id".to_owned())
            .expect("synthetic message ID is valid");

        assert_eq!(
            provider
                .move_message(&source, &message_id, &destination)
                .await,
            Err(MailOperationError::UnsupportedOperation),
            "{version:?}"
        );
    }
}

#[tokio::test]
async fn ews_move_requires_both_folders_in_the_signed_in_account() {
    let (provider, account_id) = provider_with_session(Some(product_version(("847", "32")))).await;
    let other_account = AccountId::try_from("synthetic-other-account".to_owned())
        .expect("synthetic account ID is valid");
    let folder_in = |account: &AccountId| {
        FolderReference::new(
            account.clone(),
            FolderId::try_from("synthetic-folder".to_owned())
                .expect("synthetic folder ID is valid"),
        )
    };
    let message_id = MessageId::try_from("synthetic-message-id".to_owned())
        .expect("synthetic message ID is valid");

    for (name, source, destination) in [
        (
            "source elsewhere",
            folder_in(&other_account),
            folder_in(&account_id),
        ),
        (
            "destination elsewhere",
            folder_in(&account_id),
            folder_in(&other_account),
        ),
    ] {
        assert_eq!(
            provider
                .move_message(&source, &message_id, &destination)
                .await,
            Err(MailOperationError::AccountMismatch),
            "{name}"
        );
    }
}

#[test]
fn cursor_is_scoped_to_one_folder_and_rejects_unknown_versions() {
    let cursor = encode_cursor("folder-1", Some("server-state".to_owned()))
        .expect("synthetic server cursor is encoded");
    assert_eq!(
        decode_cursor(cursor.as_str())
            .expect("encoded cursor is valid")
            .folder_id,
        "folder-1"
    );
    for version in [0, 3] {
        assert_eq!(
            decode_cursor(&format!(
                r#"{{"version":{version},"folder_id":"folder-1","sync_state":null}}"#
            )),
            Err(MailOperationError::InvalidResponse),
            "version {version}"
        );
    }
    assert_eq!(
        decode_cursor("x".repeat(300_000).as_str()),
        Err(MailOperationError::ResourceLimitExceeded)
    );
}

#[test]
fn new_cursors_carry_version_2_and_round_trip() {
    let cursor = encode_cursor("folder-1", Some("server-state".to_owned()))
        .expect("synthetic server cursor is encoded");
    assert_eq!(
        decode_cursor(cursor.as_str()),
        Ok(EwsSyncCursor {
            version: 2,
            folder_id: "folder-1".to_owned(),
            sync_state: Some("server-state".to_owned()),
        })
    );
    let reset = encode_cursor("folder-1", None).expect("reset cursor is encoded");
    assert!(reset.as_str().contains(r#""version":2"#), "{}", reset.as_str());
}

fn version_1_cursor(folder_id: &str, sync_state: Option<&str>) -> MessageDeltaLink {
    MessageDeltaLink::from_opaque(
        serde_json::json!({"version": 1, "folder_id": folder_id, "sync_state": sync_state})
            .to_string(),
    )
}

#[test]
fn a_version_1_cursor_with_a_sync_state_resets_and_the_next_request_has_no_state() {
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    let stored = version_1_cursor("synthetic-folder", Some("synthetic-old-state"));
    assert_eq!(
        request_sync_state(&folder_id, MessageDeltaRequest::Continue(stored)),
        Ok(SyncRequestState::Reset)
    );

    let reset = encode_cursor("synthetic-folder", None).expect("reset cursor encodes");
    let SyncRequestState::Send(sync_state) =
        request_sync_state(&folder_id, MessageDeltaRequest::Continue(reset))
            .expect("the reset cursor names this folder")
    else {
        panic!("the reset cursor is sent as an enumeration");
    };
    let document = serialize_soap_request(message_sync_request(&folder_id, sync_state))
        .expect("synthetic SyncFolderItems request serializes");
    let xml = String::from_utf8(document).expect("SOAP request is UTF-8");
    assert!(!xml.contains("SyncState"), "{xml}");
    assert!(xml.contains("FieldURI=\"item:Flag\""), "{xml}");
}

#[test]
fn a_version_1_cursor_without_a_sync_state_continues_the_enumeration() {
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    let stored = version_1_cursor("synthetic-folder", None);
    assert_eq!(
        request_sync_state(&folder_id, MessageDeltaRequest::Continue(stored)),
        Ok(SyncRequestState::Send(None))
    );
}

#[test]
fn a_version_2_cursor_sends_its_sync_state() {
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    let stored = encode_cursor("synthetic-folder", Some("synthetic-state".to_owned()))
        .expect("synthetic cursor encodes");
    assert_eq!(
        request_sync_state(&folder_id, MessageDeltaRequest::Continue(stored)),
        Ok(SyncRequestState::Send(Some("synthetic-state".to_owned())))
    );
}

#[test]
fn a_foreign_or_malformed_version_1_cursor_is_refused_not_reset() {
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    for stored in [
        version_1_cursor("synthetic-other-folder", Some("synthetic-old-state")),
        MessageDeltaLink::from_opaque(
            r#"{"version":1,"folder_id":"synthetic-folder","sync_state":5}"#.to_owned(),
        ),
        MessageDeltaLink::from_opaque("not a cursor".to_owned()),
    ] {
        assert_eq!(
            request_sync_state(&folder_id, MessageDeltaRequest::Continue(stored)),
            Err(MailOperationError::InvalidResponse)
        );
    }
}

#[tokio::test]
async fn the_provider_answers_a_version_1_cursor_with_a_reset_before_any_request() {
    let (provider, account_id) = provider_with_session(None).await;
    let folder = FolderReference::new(
        account_id,
        FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID is valid"),
    );
    let stored = version_1_cursor("synthetic-folder", Some("synthetic-old-state"));

    let response = provider
        .message_delta_page(&folder, MessageDeltaRequest::Continue(stored))
        .await
        .expect("the reset needs no connection to the unreachable synthetic host");
    let MessageDeltaResponse::Reset(link) = response else {
        panic!("a version 1 cursor with a sync state resets the folder");
    };
    assert_eq!(
        decode_cursor(link.as_str()),
        Ok(EwsSyncCursor {
            version: 2,
            folder_id: "synthetic-folder".to_owned(),
            sync_state: None,
        })
    );
}

#[test]
fn initial_cursor_has_no_sync_state_and_message_requests_omit_bodies() {
    let cursor = encode_cursor("folder-1", None).expect("initial cursor is encoded");
    assert_eq!(
        decode_cursor(cursor.as_str())
            .expect("cursor is valid")
            .sync_state,
        None
    );
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    let document = serialize_soap_request(message_sync_request(&folder_id, None))
        .expect("synthetic SyncFolderItems request serializes");
    let xml = String::from_utf8(document).expect("SOAP request is UTF-8");

    assert!(xml.contains("<t:BaseShape>IdOnly</t:BaseShape>"), "{xml}");
    assert!(
        xml.contains("<t:IncludeMimeContent>false</t:IncludeMimeContent>"),
        "{xml}"
    );
    let fields = [
        "item:ItemClass",
        "item:Subject",
        "item:DateTimeReceived",
        "item:Preview",
        "message:From",
        "message:Sender",
        "message:IsRead",
        "item:Flag",
    ];
    for field in fields {
        assert!(xml.contains(&format!("FieldURI=\"{field}\"")), "{xml}");
    }
    assert_eq!(xml.matches("FieldURI=").count(), fields.len(), "{xml}");
    assert!(!xml.contains("SyncState"), "{xml}");
}

#[test]
fn maps_read_flag_changes_without_requesting_a_full_message() {
    let change = Change::ReadFlagChange {
        item_id: ews::ItemId {
            id: "message-1".to_owned(),
            change_key: None,
        },
        is_read: true,
    };
    let mapped = map_item_change(change)
        .expect("synthetic read flag change maps")
        .expect("read flag change is retained");
    assert!(matches!(mapped, MessageDeltaChange::Upsert { .. }));
}

#[test]
fn maps_a_synthetic_message_page_and_preserves_its_continuation_cursor() {
    let responses = parse_soap_response::<SyncFolderItems>(SYNC_FOLDER_ITEMS_PAGE)
        .expect("synthetic EWS page fixture parses");
    let response = map_sync_responses(
        responses.messages,
        "synthetic-folder",
        SYNC_FOLDER_ITEMS_PAGE.len(),
    )
    .expect("synthetic EWS page maps");
    let MessageDeltaResponse::Page(response) = response else {
        panic!("successful EWS page maps to a message page");
    };
    let (page, response_bytes) = response.into_parts();
    assert_eq!(response_bytes, SYNC_FOLDER_ITEMS_PAGE.len());
    let (mut changes, progress) = page.into_parts();
    let MessageDeltaProgress::Next(link) = progress else {
        panic!("fixture indicates another page remains");
    };
    let cursor = decode_cursor(link.as_str()).expect("continuation cursor decodes");
    assert_eq!(cursor.folder_id, "synthetic-folder");
    assert_eq!(cursor.sync_state.as_deref(), Some("synthetic-page-cursor"));

    let Some(MessageDeltaChange::Upsert { id, patch }) = changes.pop() else {
        panic!("fixture includes one message upsert");
    };
    assert_eq!(id.as_str(), "synthetic-message-id");
    let account_id = AccountId::try_from("synthetic-account".to_owned())
        .expect("synthetic account ID is valid");
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    let message = patch
        .into_complete_message(FolderReference::new(account_id, folder_id), id)
        .expect("fixture includes complete metadata");
    assert_eq!(message.metadata().subject(), Some("Synthetic EWS fixture"));
    assert_eq!(message.metadata().read_state(), ReadState::Unread);
    assert_eq!(message.metadata().preview(), None);
    assert_eq!(
        message
            .metadata()
            .origin()
            .from_mailbox()
            .map(|mailbox| mailbox.address()),
        Some("ada@example.test")
    );
}

#[test]
fn maps_a_synthetic_expired_cursor_response_to_a_reset() {
    let responses = parse_soap_response::<SyncFolderItems>(SYNC_STATE_EXPIRED)
        .expect("expired-state EWS fixture parses");
    let response = map_sync_responses(
        responses.messages,
        "synthetic-folder",
        SYNC_STATE_EXPIRED.len(),
    )
    .expect("expired EWS cursor requests a replacement snapshot");
    let MessageDeltaResponse::Reset(link) = response else {
        panic!("expired EWS cursor maps to a reset link");
    };
    let cursor = decode_cursor(link.as_str()).expect("reset cursor decodes");
    assert_eq!(cursor.folder_id, "synthetic-folder");
    assert_eq!(cursor.sync_state, None);
}

#[test]
fn a_documented_error_response_with_an_empty_sync_state_maps_to_a_reset() {
    let responses = parse_soap_response::<SyncFolderItems>(SYNC_STATE_EXPIRED_DOCUMENTED_SHAPE)
        .expect("documented-shape expired-state fixture parses");
    let response = map_sync_responses(
        responses.messages,
        "synthetic-folder",
        SYNC_STATE_EXPIRED_DOCUMENTED_SHAPE.len(),
    )
    .expect("an empty SyncState in the error response does not hide the reset");
    let MessageDeltaResponse::Reset(link) = response else {
        panic!("expired EWS cursor maps to a reset link");
    };
    let cursor = decode_cursor(link.as_str()).expect("reset cursor decodes");
    assert_eq!(cursor.folder_id, "synthetic-folder");
    assert_eq!(cursor.sync_state, None);
}

/// Runs one request through the provider's real request, SOAP, and response mapping code.
///
/// The synthetic server rejects any request that carries a sync state and serves
/// a page for a request without one.
fn exchange_with_synthetic_server(
    folder_id: &FolderId,
    request: MessageDeltaRequest,
    sent_requests: &mut Vec<String>,
) -> MessageDeltaResponse {
    let SyncRequestState::Send(sync_state) =
        request_sync_state(folder_id, request).expect("synthetic request names this folder")
    else {
        panic!("the synthetic cursor holds a version 2 state");
    };
    let document = serialize_soap_request(message_sync_request(folder_id, sync_state))
        .expect("synthetic SyncFolderItems request serializes");
    let xml = String::from_utf8(document).expect("SOAP request is UTF-8");
    let reply = if xml.contains("SyncState") {
        SYNC_STATE_EXPIRED_DOCUMENTED_SHAPE
    } else {
        SYNC_FOLDER_ITEMS_PAGE
    };
    sent_requests.push(xml);
    let responses =
        parse_soap_response::<SyncFolderItems>(reply).expect("synthetic server reply parses");
    map_sync_responses(responses.messages, folder_id.as_str(), reply.len())
        .expect("synthetic server reply maps")
}

#[test]
fn a_rejected_page_state_resets_to_a_request_without_sync_state() {
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    let page_cursor = encode_cursor(
        folder_id.as_str(),
        Some("synthetic-stored-page-state".to_owned()),
    )
    .expect("synthetic page cursor encodes");
    let mut sent_requests = Vec::new();

    let first = exchange_with_synthetic_server(
        &folder_id,
        MessageDeltaRequest::Continue(page_cursor),
        &mut sent_requests,
    );
    let MessageDeltaResponse::Reset(reset_link) = first else {
        panic!("the server rejected the stored page state");
    };
    let second = exchange_with_synthetic_server(
        &folder_id,
        MessageDeltaRequest::Continue(reset_link),
        &mut sent_requests,
    );

    assert!(
        matches!(second, MessageDeltaResponse::Page(_)),
        "the state-less request starts a fresh enumeration"
    );
    assert_eq!(sent_requests.len(), 2);
    assert!(
        sent_requests[0].contains("synthetic-stored-page-state"),
        "the first request carried the stored state: {}",
        sent_requests[0]
    );
    assert!(
        !sent_requests[1].contains("SyncState"),
        "the replacement scan carries no state: {}",
        sent_requests[1]
    );
}

#[test]
fn an_initial_request_sends_no_sync_state_and_a_foreign_cursor_is_refused() {
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    assert_eq!(
        request_sync_state(&folder_id, MessageDeltaRequest::Initial),
        Ok(SyncRequestState::Send(None))
    );
    let foreign = encode_cursor("synthetic-other-folder", Some("synthetic-state".to_owned()))
        .expect("synthetic cursor encodes");
    assert_eq!(
        request_sync_state(&folder_id, MessageDeltaRequest::Continue(foreign)),
        Err(MailOperationError::InvalidResponse)
    );
}

#[test]
fn maps_access_denied_codes_and_preserves_other_mail_response_errors() {
    for (response_code, expected_error) in [
        ("ErrorAccessDenied", MailOperationError::AccessDenied),
        (
            "ErrorImpersonateUserDenied",
            MailOperationError::AccessDenied,
        ),
        (
            "ErrorInternalServerError",
            MailOperationError::InvalidResponse,
        ),
    ] {
        let document = String::from_utf8_lossy(SYNC_STATE_EXPIRED)
            .replace("ErrorInvalidSyncStateData", response_code);
        let response = parse_soap_response::<SyncFolderItems>(document.as_bytes())
            .expect("synthetic EWS error response parses");

        assert_eq!(
            map_sync_responses(response.messages, "synthetic-folder", document.len()),
            Err(expected_error)
        );
    }
}

#[test]
fn message_changes_set_a_sanitized_preview_and_read_flag_changes_keep_it() {
    let responses = parse_soap_response::<SyncFolderItems>(SYNC_FOLDER_ITEMS_PREVIEWS)
        .expect("synthetic EWS preview page parses");
    let response = map_sync_responses(
        responses.messages,
        "synthetic-folder",
        SYNC_FOLDER_ITEMS_PREVIEWS.len(),
    )
    .expect("synthetic EWS preview page maps");
    let MessageDeltaResponse::Page(response) = response else {
        panic!("successful EWS page maps to a message page");
    };
    let (page, _) = response.into_parts();
    let (changes, _) = page.into_parts();

    let mut previews = Vec::new();
    for change in changes {
        let MessageDeltaChange::Upsert { id, patch } = change else {
            panic!("fixture holds only message upserts");
        };
        let mut cached = MessageMetadata::new(
            None,
            MessageOrigin::new(None, None),
            SystemTime::UNIX_EPOCH,
            ReadState::Unread,
            None,
        )
        .with_preview(MessagePreview::from_untrusted("Synthetic cached preview"));
        cached.apply_patch(patch);
        previews.push((
            id.as_str().to_owned(),
            cached.preview().map(|preview| preview.as_str().to_owned()),
            cached.read_state(),
        ));
    }

    let preview = |text: &str| Some(text.to_owned());
    assert_eq!(
        previews,
        [
            (
                "synthetic-created-id".to_owned(),
                preview("Synthetic created preview"),
                ReadState::Unread,
            ),
            (
                "synthetic-updated-id".to_owned(),
                preview("Synthetic updated preview"),
                ReadState::Read,
            ),
            (
                "synthetic-flagged-id".to_owned(),
                preview("Synthetic cached preview"),
                ReadState::Read,
            ),
            ("synthetic-emptied-id".to_owned(), None, ReadState::Unread),
        ]
    );
}

#[test]
fn message_requests_ask_for_the_follow_up_flag() {
    let folder_id = FolderId::try_from("synthetic-folder".to_owned())
        .expect("synthetic folder ID is valid");
    let document = serialize_soap_request(message_sync_request(&folder_id, None))
        .expect("synthetic SyncFolderItems request serializes");
    let xml = String::from_utf8(document).expect("SOAP request is UTF-8");
    assert_eq!(xml.matches("FieldURI=\"item:Flag\"").count(), 1, "{xml}");
}

#[test]
fn message_changes_set_the_follow_up_flag_and_read_flag_changes_keep_it() {
    let responses = parse_soap_response::<SyncFolderItems>(SYNC_FOLDER_ITEMS_FLAGS)
        .expect("synthetic EWS flag page parses");
    let response = map_sync_responses(
        responses.messages,
        "synthetic-folder",
        SYNC_FOLDER_ITEMS_FLAGS.len(),
    )
    .expect("synthetic EWS flag page maps");
    let MessageDeltaResponse::Page(response) = response else {
        panic!("successful EWS page maps to a message page");
    };
    let (page, _) = response.into_parts();
    let (changes, _) = page.into_parts();

    let mut flags = Vec::new();
    for change in changes {
        let MessageDeltaChange::Upsert { id, patch } = change else {
            panic!("fixture holds only message upserts");
        };
        let mut cached = MessageMetadata::new(
            None,
            MessageOrigin::new(None, None),
            SystemTime::UNIX_EPOCH,
            ReadState::Unread,
            Some(FollowUpFlagStatus::Complete),
        );
        cached.apply_patch(patch);
        flags.push((id.as_str().to_owned(), cached.follow_up_flag_status()));
    }

    assert_eq!(
        flags,
        [
            (
                "synthetic-flagged-id".to_owned(),
                Some(FollowUpFlagStatus::Flagged)
            ),
            (
                "synthetic-cleared-id".to_owned(),
                Some(FollowUpFlagStatus::NotFlagged)
            ),
            (
                "synthetic-unflagged-id".to_owned(),
                Some(FollowUpFlagStatus::NotFlagged)
            ),
            (
                "synthetic-complete-id".to_owned(),
                Some(FollowUpFlagStatus::Complete)
            ),
            (
                "synthetic-read-change-id".to_owned(),
                Some(FollowUpFlagStatus::Complete)
            ),
        ],
        "the read flag change keeps the cached status, which the fixture sets to Complete"
    );
}

#[test]
fn hierarchy_listing_reports_unread_counts_only_for_plain_mail_folders() {
    let response = parse_soap_response::<SyncFolderHierarchy>(SYNC_FOLDER_HIERARCHY_UNREAD_COUNTS)
        .expect("synthetic EWS hierarchy fixture parses");
    let mut messages = response.messages;
    assert_eq!(messages.len(), 1);
    let Some(ews::ResponseClass::Success(page)) = messages.pop() else {
        panic!("synthetic hierarchy has a successful response class");
    };
    let account_id = AccountId::try_from("synthetic-account".to_owned())
        .expect("synthetic account ID is valid");

    let mut counts = Vec::new();
    for change in page.changes.inner {
        if let Some(folder) =
            map_folder_change(&account_id, change).expect("synthetic folder change maps")
        {
            counts.push((
                folder.reference().folder_id().as_str().to_owned(),
                folder.unread_count().map(UnreadCount::get),
            ));
        }
    }

    assert_eq!(
        counts,
        [
            ("synthetic-inbox-id".to_owned(), Some(12)),
            ("synthetic-uncounted-id".to_owned(), None),
            ("synthetic-search-id".to_owned(), None),
            ("synthetic-read-id".to_owned(), Some(0)),
        ]
    );
}
