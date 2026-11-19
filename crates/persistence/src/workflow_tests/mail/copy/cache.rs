use super::*;

#[test]
fn copy_cache_inserts_new_id_and_retains_source_and_body() {
    smol::block_on(async {
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch(
                "Synthetic source".to_owned(),
                UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS),
            ),
            Vec::new(),
            [],
        )
        .await;
        let source_body =
            MessageBody::new(MessageBodyType::Text, "Synthetic cached body".to_owned());
        fixture
            .cache
            .store_message_body(&fixture.source, &message_id(), source_body.clone())
            .await
            .expect("source body is cached before copy");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Ok(MessageCopyOutcome::ConfirmedAndCached)
        );
        let source = fixture
            .cache
            .read_message(&fixture.source, &message_id())
            .await
            .expect("source lookup succeeds")
            .expect("source remains cached");
        let destination = fixture
            .cache
            .read_message(&fixture.destination, &copy_message_id())
            .await
            .expect("destination lookup succeeds")
            .expect("provider ID is cached in the destination");
        assert_eq!(source.1, Some(source_body.clone()));
        assert_eq!(destination.1, Some(source_body));
        assert_eq!(source.0.id(), &message_id());
        assert_eq!(destination.0.id(), &copy_message_id());
        fixture.close().await;
    });
}
#[test]
fn copy_cache_merge_keeps_existing_destination_values() {
    smol::block_on(async {
        let received_at = UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS);
        let mut source_patch = complete_patch("Synthetic source subject".to_owned(), received_at);
        source_patch.set_preview(Some(
            MessagePreview::from_untrusted("Synthetic source preview")
                .expect("synthetic preview is nonempty"),
        ));
        source_patch.set_follow_up_flag_status(Some(FollowUpFlagStatus::Flagged));
        let mut destination_patch = complete_patch(
            "Synthetic destination subject".to_owned(),
            received_at + Duration::from_secs(10),
        );
        destination_patch.set_preview(None);
        destination_patch.set_follow_up_flag_status(None);
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            source_patch,
            vec![upsert(copy_message_id(), destination_patch)],
            [],
        )
        .await;
        let source_body =
            MessageBody::new(MessageBodyType::Text, "Synthetic source body".to_owned());
        let destination_body = MessageBody::new(
            MessageBodyType::Text,
            "Synthetic existing destination body".to_owned(),
        );
        fixture
            .cache
            .store_message_body(&fixture.source, &message_id(), source_body)
            .await
            .expect("source body is cached");
        fixture
            .cache
            .store_message_body(
                &fixture.destination,
                &copy_message_id(),
                destination_body.clone(),
            )
            .await
            .expect("existing destination body is cached");

        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Ok(MessageCopyOutcome::ConfirmedAndCached)
        );
        let destination = fixture
            .cache
            .read_message(&fixture.destination, &copy_message_id())
            .await
            .expect("destination lookup succeeds")
            .expect("destination stays cached");
        assert_eq!(
            destination.0.metadata().subject(),
            Some("Synthetic destination subject")
        );
        assert_eq!(
            destination.0.metadata().received_at(),
            &(received_at + Duration::from_secs(10))
        );
        assert_eq!(
            destination
                .0
                .metadata()
                .preview()
                .map(MessagePreview::as_str),
            Some("Synthetic source preview")
        );
        assert_eq!(
            destination.0.metadata().follow_up_flag_status(),
            Some(FollowUpFlagStatus::Flagged)
        );
        assert_eq!(destination.1, Some(destination_body));
        fixture.close().await;
    });
}
#[test]
fn copy_delta_upsert_reconciles_one_destination_row() {
    smol::block_on(async {
        let received_at = UNIX_EPOCH + Duration::from_secs(STARTED_AT_SECS);
        let mut delta_patch = complete_patch("Synthetic delta subject".to_owned(), received_at);
        delta_patch.set_from(None);
        let follow_up = [
            completed_page("copy-after-source", Vec::new()),
            completed_page(
                "copy-after-destination",
                vec![upsert(copy_message_id(), delta_patch)],
            ),
        ];
        let fixture = CopyFixture::open(
            MailCapabilities::full_access(),
            Ok(copy_message_id()),
            complete_patch("Synthetic source".to_owned(), received_at),
            Vec::new(),
            follow_up,
        )
        .await;
        assert_eq!(
            fixture
                .workflow
                .copy_message(&fixture.source, &message_id(), &fixture.destination)
                .await,
            Ok(MessageCopyOutcome::ConfirmedAndCached)
        );
        fixture
            .workflow
            .synchronize_account(
                fixture.started_at + Duration::from_secs(1),
                &ignore_sync_progress,
            )
            .await
            .expect("destination delta applies the provider's copy ID");

        let destination_messages = fixture
            .workflow
            .list_cached_messages(&fixture.destination)
            .await
            .expect("destination messages remain readable");
        assert_eq!(destination_messages.len(), 1);
        assert_eq!(destination_messages[0].id(), &copy_message_id());
        assert_eq!(
            destination_messages[0].metadata().subject(),
            Some("Synthetic delta subject")
        );
        assert!(
            fixture
                .cache
                .read_message(&fixture.source, &message_id())
                .await
                .expect("source lookup succeeds")
                .is_some()
        );
        fixture.close().await;
    });
}
