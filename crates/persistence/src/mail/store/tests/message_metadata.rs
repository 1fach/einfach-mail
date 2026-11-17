use super::*;

const MESSAGE: &str = "message-1";

fn mailbox(address: &str, display_name: &str) -> Mailbox {
    Mailbox::try_new(address.to_owned(), Some(display_name.to_owned()))
        .expect("synthetic mailbox is valid")
}

fn preview(text: &str) -> Option<MessagePreview> {
    MessagePreview::from_untrusted(text)
}

fn fully_populated_patch() -> MessageMetadataPatch {
    let mut patch = MessageMetadataPatch::new();
    patch.set_subject(Some("Synthetic subject".to_owned()));
    patch.set_from(Some(mailbox("from@example.test", "Synthetic From")));
    patch.set_sender(Some(mailbox("sender@example.test", "Synthetic Sender")));
    patch.set_received_at(received_at());
    patch.set_read_state(ReadState::Read);
    patch.set_follow_up_flag_status(Some(FollowUpFlagStatus::Flagged));
    patch.set_preview(preview("Synthetic preview"));
    patch
}

fn patch_with_preview(text: &str) -> MessageMetadataPatch {
    let mut patch = complete_patch("Synthetic subject".to_owned(), received_at());
    patch.set_preview(preview(text));
    patch
}

/// Returns the name of each `mail_messages` column that is NULL in the one cached message.
///
/// The column names come from the schema, so a column that a migration adds and the store
/// statement leaves out appears here.
async fn null_message_columns(cache: &SqliteAccountCache) -> Vec<String> {
    cache
        .client
        .conn_and_then(|connection| {
            let mut columns =
                connection.prepare("SELECT name FROM pragma_table_info('mail_messages')")?;
            let names = columns
                .query_map([], |row| row.get::<_, String>(0))?
                .collect::<Result<Vec<_>, _>>()?;
            let name_when_null = names
                .iter()
                .map(|name| format!("CASE WHEN {name} IS NULL THEN '{name}' END"))
                .collect::<Vec<_>>()
                .join(", ");
            let null_columns = connection.query_row(
                &format!("SELECT {name_when_null} FROM mail_messages"),
                [],
                |row| {
                    (0..names.len())
                        .map(|index| row.get::<_, Option<String>>(index))
                        .collect::<Result<Vec<_>, _>>()
                },
            )?;
            Ok::<_, CacheFailure>(null_columns.into_iter().flatten().collect())
        })
        .await
        .expect("synthetic message row is readable")
}

async fn stored_preview(cache: &SqliteAccountCache, folder: &FolderReference) -> Option<String> {
    let (stored, _) = cache
        .read_message(folder, &message(MESSAGE))
        .await
        .expect("cached message is readable")
        .expect("message is cached");
    stored
        .metadata()
        .preview()
        .map(|preview| preview.as_str().to_owned())
}

#[test]
fn every_metadata_field_survives_store_list_read_and_move() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account).reference().clone();
        let archive = archive_folder(&account).reference().clone();
        let cache =
            cache_with_folders(&directory, vec![folder(&account), archive_folder(&account)]).await;
        let patch = fully_populated_patch();
        let stored = patch
            .clone()
            .into_complete_message(inbox.clone(), message(MESSAGE))
            .expect("synthetic patch sets every required field");
        let body = MessageBody::new(MessageBodyType::Text, "Synthetic body".to_owned());

        complete_round(&cache, &inbox, vec![upsert(MESSAGE, patch)]).await;
        cache
            .store_message_body(&inbox, &message(MESSAGE), body.clone())
            .await
            .expect("synthetic body is cached");

        assert_eq!(
            null_message_columns(&cache).await,
            ["full_sync_generation"],
            "the synthetic message must set every stored column"
        );
        assert_eq!(cache.list_messages(&inbox).await, Ok(vec![stored.clone()]));
        assert_eq!(
            cache.read_message(&inbox, &message(MESSAGE)).await,
            Ok(Some((stored.clone(), Some(body.clone()))))
        );

        cache
            .move_message(&inbox, &archive, &message(MESSAGE), &message(MESSAGE))
            .await
            .expect("synthetic message moves");

        let moved = MailMessage::new(archive.clone(), message(MESSAGE), stored.metadata().clone());
        assert_eq!(cache.list_messages(&inbox).await, Ok(Vec::new()));
        assert_eq!(cache.list_messages(&archive).await, Ok(vec![moved.clone()]));
        assert_eq!(
            cache.read_message(&archive, &message(MESSAGE)).await,
            Ok(Some((moved, Some(body))))
        );
        cache.close_for_tests().await;
    });
}

#[test]
fn a_patch_changes_the_stored_preview_only_when_it_sets_one() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account).reference().clone();
        let cache = cache_with_folders(&directory, vec![folder(&account)]).await;
        complete_round(
            &cache,
            &inbox,
            vec![upsert(MESSAGE, patch_with_preview("First preview"))],
        )
        .await;

        let mut read_state_only = MessageMetadataPatch::new();
        read_state_only.set_read_state(ReadState::Read);
        complete_round(&cache, &inbox, vec![upsert(MESSAGE, read_state_only)]).await;
        assert_eq!(
            stored_preview(&cache, &inbox).await.as_deref(),
            Some("First preview")
        );

        let mut replaced = MessageMetadataPatch::new();
        replaced.set_preview(preview("Second preview"));
        complete_round(&cache, &inbox, vec![upsert(MESSAGE, replaced)]).await;
        assert_eq!(
            stored_preview(&cache, &inbox).await.as_deref(),
            Some("Second preview")
        );

        let mut cleared = MessageMetadataPatch::new();
        cleared.set_preview(None);
        complete_round(&cache, &inbox, vec![upsert(MESSAGE, cleared)]).await;
        assert_eq!(stored_preview(&cache, &inbox).await, None);
        cache.close_for_tests().await;
    });
}

#[test]
fn a_move_keeps_the_destination_preview_and_fills_a_missing_one() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account).reference().clone();
        let archive = archive_folder(&account).reference().clone();
        let cache =
            cache_with_folders(&directory, vec![folder(&account), archive_folder(&account)]).await;
        complete_round(
            &cache,
            &archive,
            vec![upsert(MESSAGE, patch_with_preview("Destination preview"))],
        )
        .await;
        complete_round(
            &cache,
            &inbox,
            vec![upsert(MESSAGE, patch_with_preview("Source preview"))],
        )
        .await;

        cache
            .move_message(&inbox, &archive, &message(MESSAGE), &message(MESSAGE))
            .await
            .expect("synthetic message moves onto the destination copy");
        assert_eq!(
            stored_preview(&cache, &archive).await.as_deref(),
            Some("Destination preview")
        );

        let mut cleared = MessageMetadataPatch::new();
        cleared.set_preview(None);
        complete_round(&cache, &archive, vec![upsert(MESSAGE, cleared)]).await;
        complete_round(
            &cache,
            &inbox,
            vec![upsert(MESSAGE, patch_with_preview("Source preview"))],
        )
        .await;
        cache
            .move_message(&inbox, &archive, &message(MESSAGE), &message(MESSAGE))
            .await
            .expect("synthetic message moves onto the destination copy");
        assert_eq!(
            stored_preview(&cache, &archive).await.as_deref(),
            Some("Source preview")
        );
        cache.close_for_tests().await;
    });
}

#[test]
fn a_stored_preview_is_normalized_again_when_it_is_read() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let account = account_id();
        let inbox = folder(&account).reference().clone();
        let cache = cache_with_folders(&directory, vec![folder(&account)]).await;
        complete_round(
            &cache,
            &inbox,
            vec![upsert(MESSAGE, patch_with_preview("Synthetic preview"))],
        )
        .await;

        cache
            .execute_batch_for_tests(
                "UPDATE mail_messages
                 SET preview = '  Synthetic' || char(10) || char(8238) || 'preview  ';",
            )
            .await
            .expect("synthetic unnormalized preview is written");
        assert_eq!(
            stored_preview(&cache, &inbox).await.as_deref(),
            Some("Synthetic preview")
        );
        assert_eq!(
            cache
                .list_messages(&inbox)
                .await
                .expect("cached messages are readable")[0]
                .metadata()
                .preview()
                .map(MessagePreview::as_str),
            Some("Synthetic preview")
        );

        cache
            .execute_batch_for_tests("UPDATE mail_messages SET preview = '   ';")
            .await
            .expect("synthetic blank preview is written");
        assert_eq!(stored_preview(&cache, &inbox).await, None);
        cache.close_for_tests().await;
    });
}

const MOVED: &str = "message-2";

async fn cache_with_inbox_and_archive(
    directory: &TempDir,
) -> (SqliteAccountCache, FolderReference, FolderReference) {
    let account = account_id();
    let inbox = folder(&account).reference().clone();
    let archive = archive_folder(&account).reference().clone();
    let cache =
        cache_with_folders(directory, vec![folder(&account), archive_folder(&account)]).await;
    (cache, inbox, archive)
}

#[test]
fn move_rekeys_the_row_and_the_body_to_the_destination_id() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let (cache, inbox, archive) = cache_with_inbox_and_archive(&directory).await;
        let patch = fully_populated_patch();
        let stored = patch
            .clone()
            .into_complete_message(inbox.clone(), message(MESSAGE))
            .expect("synthetic patch sets every required field");
        let body = MessageBody::new(MessageBodyType::Text, "Synthetic body".to_owned());
        complete_round(&cache, &inbox, vec![upsert(MESSAGE, patch)]).await;
        cache
            .store_message_body(&inbox, &message(MESSAGE), body.clone())
            .await
            .expect("synthetic body is cached");

        cache
            .move_message(&inbox, &archive, &message(MESSAGE), &message(MOVED))
            .await
            .expect("synthetic message moves under a new ID");

        let moved = MailMessage::new(archive.clone(), message(MOVED), stored.metadata().clone());
        assert_eq!(cache.list_messages(&inbox).await, Ok(Vec::new()));
        assert_eq!(cache.list_messages(&archive).await, Ok(vec![moved.clone()]));
        assert_eq!(
            cache.read_message(&archive, &message(MOVED)).await,
            Ok(Some((moved, Some(body))))
        );
        assert_eq!(
            cache.read_message(&archive, &message(MESSAGE)).await,
            Ok(None),
            "the source ID is not stored in the destination folder"
        );
        cache.close_for_tests().await;
    });
}

#[test]
fn move_into_an_existing_destination_id_keeps_destination_values_and_fills_gaps() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let (cache, inbox, archive) = cache_with_inbox_and_archive(&directory).await;
        let mut destination_patch = patch_with_preview("Destination preview");
        destination_patch.set_read_state(ReadState::Read);
        destination_patch.set_follow_up_flag_status(None);
        complete_round(&cache, &archive, vec![upsert(MOVED, destination_patch)]).await;
        let mut source_patch = patch_with_preview("Source preview");
        source_patch.set_read_state(ReadState::Unread);
        source_patch.set_follow_up_flag_status(Some(FollowUpFlagStatus::Flagged));
        complete_round(&cache, &inbox, vec![upsert(MESSAGE, source_patch)]).await;
        cache
            .store_message_body(
                &inbox,
                &message(MESSAGE),
                MessageBody::new(MessageBodyType::Text, "Source body".to_owned()),
            )
            .await
            .expect("synthetic source body is cached");

        cache
            .move_message(&inbox, &archive, &message(MESSAGE), &message(MOVED))
            .await
            .expect("synthetic message moves onto the destination row");

        let (merged, body) = cache
            .read_message(&archive, &message(MOVED))
            .await
            .expect("destination row is readable")
            .expect("destination row remains");
        assert_eq!(
            merged.metadata().preview().map(MessagePreview::as_str),
            Some("Destination preview")
        );
        assert_eq!(merged.metadata().read_state(), ReadState::Read);
        assert_eq!(
            merged.metadata().follow_up_flag_status(),
            Some(FollowUpFlagStatus::Flagged),
            "a NULL destination flag takes the source value"
        );
        assert_eq!(
            body.map(|body| body.content().to_owned()).as_deref(),
            Some("Source body"),
            "a destination without a body takes the source body"
        );
        assert_eq!(cache.list_messages(&inbox).await, Ok(Vec::new()));
        assert_eq!(
            cache
                .list_messages(&archive)
                .await
                .expect("destination folder is readable")
                .len(),
            1,
            "the source ID is never written into the destination folder"
        );
        cache.close_for_tests().await;
    });
}

#[test]
fn move_with_a_missing_source_row_changes_nothing() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let (cache, inbox, archive) = cache_with_inbox_and_archive(&directory).await;
        complete_round(
            &cache,
            &archive,
            vec![upsert(MOVED, patch_with_preview("Destination preview"))],
        )
        .await;
        let destination_before = cache.list_messages(&archive).await;

        assert_eq!(
            cache
                .move_message(&inbox, &archive, &message(MESSAGE), &message(MOVED))
                .await,
            Err(MailCacheError::MessageNotCached)
        );

        assert_eq!(cache.list_messages(&archive).await, destination_before);
        assert_eq!(cache.list_messages(&inbox).await, Ok(Vec::new()));
        cache.close_for_tests().await;
    });
}

#[test]
fn a_failed_remap_leaves_the_source_row_and_creates_no_destination_row() {
    smol::block_on(async {
        let directory = TempDir::new().expect("temporary directory is created");
        let (cache, inbox, archive) = cache_with_inbox_and_archive(&directory).await;
        complete_round(
            &cache,
            &inbox,
            vec![upsert(MESSAGE, fully_populated_patch())],
        )
        .await;
        let body = MessageBody::new(MessageBodyType::Text, "Synthetic body".to_owned());
        cache
            .store_message_body(&inbox, &message(MESSAGE), body.clone())
            .await
            .expect("synthetic body is cached");
        let source_before = cache.read_message(&inbox, &message(MESSAGE)).await;
        cache.set_message_move_failure_for_tests(true).await;

        assert_eq!(
            cache
                .move_message(&inbox, &archive, &message(MESSAGE), &message(MOVED))
                .await,
            Err(MailCacheError::Unavailable)
        );

        assert_eq!(
            cache.read_message(&inbox, &message(MESSAGE)).await,
            source_before,
            "the source row keeps its metadata and body"
        );
        assert_eq!(cache.list_messages(&archive).await, Ok(Vec::new()));
        cache.set_message_move_failure_for_tests(false).await;
        cache
            .move_message(&inbox, &archive, &message(MESSAGE), &message(MOVED))
            .await
            .expect("the move succeeds once the failure is removed");
        assert_eq!(
            cache
                .read_message(&archive, &message(MOVED))
                .await
                .expect("destination row is readable")
                .and_then(|(_, body)| body),
            Some(body)
        );
        cache.close_for_tests().await;
    });
}
