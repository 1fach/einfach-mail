fn draft_account() -> AccountId {
    AccountId::try_from("synthetic-account".to_owned()).expect("synthetic account ID is valid")
}

fn draft_source(account: &AccountId) -> MailReplySource {
    let folder = FolderReference::new(
        account.clone(),
        FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder is valid"),
    );
    MailReplySource::new(
        folder,
        MessageId::try_from("source/message".to_owned()).expect("synthetic source is valid"),
    )
}

fn reply_all_draft(account: &AccountId) -> einfach_mail_domain::MailReplyAllDraft {
    einfach_mail_domain::MailReplyAllDraft::new(
        draft_source(account),
        einfach_mail_domain::PlainTextBody::new("Synthetic reply-all".to_owned()),
    )
}

fn forward_submission(account: &AccountId) -> einfach_mail_domain::MailForwardSubmission {
    let recipients = einfach_mail_domain::MailRecipients::try_new(vec![
        "forward-recipient@example.test"
            .parse::<einfach_mail_domain::MailRecipient>()
            .expect("synthetic forward recipient is valid"),
    ])
    .expect("forward recipients are non-empty");
    let source_text = einfach_mail_domain::MailForwardSourceText::new(
        einfach_mail_domain::MailForwardHeaders::default()
            .with_from(Some("Synthetic Sender <sender@example.test>".to_owned()))
            .with_subject(Some("Synthetic source subject".to_owned())),
        einfach_mail_domain::PlainTextBody::new("Synthetic source body".to_owned()),
    );
    einfach_mail_domain::MailForwardDraft::new(
        draft_source(account),
        recipients,
        einfach_mail_domain::PlainTextBody::new("Synthetic forward note".to_owned()),
    )
    .compose(&source_text)
}

async fn draft_provider(
    server: &MockServer,
) -> (MicrosoftGraphProvider, AccountId, mpsc::UnboundedReceiver<Url>) {
    let (browser_sender, browser_receiver) = mpsc::unbounded_channel();
    let provider = synthetic_provider(
        server,
        browser_sender,
        Arc::new(MemoryRefreshTokenStore::new(Some(refresh_token(
            "synthetic-refresh-token",
        )))),
    );
    let account = draft_account();
    *provider.config.session.lock().await = Some(ProviderSession {
        account_id: account.clone(),
        access_token: Some(access_token("synthetic-draft-access")),
    });
    (provider, account, browser_receiver)
}

#[tokio::test]
async fn graph_reply_all_forward_capabilities_remain_off() {
    let server = MockServer::start_async().await;
    let (provider, account, _browser_receiver) = draft_provider(&server).await;

    let capabilities = provider
        .mail_capabilities(&account)
        .await
        .expect("Graph capabilities are available");
    assert!(!capabilities.supports(MailAction::ReplyAll));
    assert!(!capabilities.supports(MailAction::Forward));
    assert_eq!(
        capabilities,
        MailCapabilities::from_actions([
            MailAction::SetReadState,
            MailAction::SetFollowUpFlagStatus,
            MailAction::Send,
            MailAction::Reply,
            MailAction::Move,
            MailAction::Delete,
            MailAction::SetJunkStatus,
            MailAction::Copy,
        ])
    );
}

#[tokio::test]
async fn graph_create_and_send_auth_responses_do_not_refresh_or_replay() {
    for (status, expected_error, action) in [
        (401, MailSendProviderError::SignInRequired, "reply-all"),
        (403, MailSendProviderError::PermissionRequired, "reply-all"),
        (401, MailSendProviderError::SignInRequired, "forward"),
        (403, MailSendProviderError::PermissionRequired, "forward"),
        (401, MailSendProviderError::SignInRequired, "send"),
        (403, MailSendProviderError::PermissionRequired, "send"),
    ] {
        let server = MockServer::start_async().await;
        let path = if action == "send" {
            "/v1.0/me/messages/synthetic-draft/send"
        } else if action == "forward" {
            "/v1.0/me/messages/source%2Fmessage/createForward"
        } else {
            "/v1.0/me/messages/source%2Fmessage/createReplyAll"
        };
        let request = server
            .mock_async(move |when, then| {
                when.method(POST).path(path);
                then.status(status);
            })
            .await;
        let refresh = server
            .mock_async(|when, then| {
                when.method(POST).path("/token");
                then.status(200)
                    .header("content-type", "application/json")
                    .body(r#"{"access_token":"synthetic-unexpected-refresh"}"#);
            })
            .await;
        let (provider, account, _browser_receiver) = draft_provider(&server).await;

        let result = if action == "send" {
            provider
                .send_draft(
                    &account,
                    &MessageId::try_from("synthetic-draft".to_owned())
                        .expect("synthetic draft ID is valid"),
                )
                .await
        } else if action == "forward" {
            provider
                .create_forward_draft(&account, forward_submission(&account))
                .await
                .map(|_| ())
        } else {
            provider
                .create_reply_all_draft(&account, reply_all_draft(&account))
                .await
                .map(|_| ())
        };

        assert_eq!(result, Err(expected_error));
        request.assert_calls_async(1).await;
        refresh.assert_calls_async(0).await;
    }
}

#[tokio::test]
async fn graph_reply_all_and_forward_create_uncertain_outcomes_do_not_retry() {
    for (action, status, body, expect_rate_limit) in [
        ("reply-all", 201, "", false),
        ("reply-all", 200, r#"{"id":"synthetic-draft"}"#, false),
        ("reply-all", 408, "synthetic timeout", false),
        ("reply-all", 500, "synthetic server error", false),
        ("reply-all", 429, "synthetic throttled", true),
        ("forward", 201, "{}", false),
        ("forward", 200, r#"{"id":"synthetic-draft"}"#, false),
        ("forward", 408, "synthetic timeout", false),
        ("forward", 500, "synthetic server error", false),
        ("forward", 429, "synthetic throttled", true),
    ] {
        let server = MockServer::start_async().await;
        let path = if action == "reply-all" {
            "/v1.0/me/messages/source%2Fmessage/createReplyAll"
        } else {
            "/v1.0/me/messages/source%2Fmessage/createForward"
        };
        let create = server
            .mock_async(move |when, then| {
                when.method(POST).path(path);
                then.status(status).body(body);
            })
            .await;
        let (provider, account, _browser_receiver) = draft_provider(&server).await;
        let result = if action == "reply-all" {
            provider
                .create_reply_all_draft(&account, reply_all_draft(&account))
                .await
        } else {
            provider
                .create_forward_draft(&account, forward_submission(&account))
                .await
        };

        if expect_rate_limit {
            assert!(matches!(result, Err(MailSendProviderError::RateLimited { .. })));
        } else {
            assert_eq!(result, Err(MailSendProviderError::OutcomeUnknown));
        }
        create.assert_calls_async(1).await;
    }
}

#[tokio::test]
async fn graph_draft_send_429_is_rate_limited_after_one_post() {
    let server = MockServer::start_async().await;
    let send = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/messages/synthetic-draft/send");
            then.status(429)
                .header("retry-after", "0")
                .body("synthetic throttled response");
        })
        .await;
    let (provider, account, _browser_receiver) = draft_provider(&server).await;
    let draft_id = MessageId::try_from("synthetic-draft".to_owned())
        .expect("synthetic draft ID is valid");

    assert!(matches!(
        provider.send_draft(&account, &draft_id).await,
        Err(MailSendProviderError::RateLimited { .. })
    ));
    send.assert_calls_async(1).await;
}

#[tokio::test]
async fn graph_draft_send_uncertain_outcomes_do_not_retry_for_both_operations() {
    for (action, status) in [
        ("reply-all", 408),
        ("reply-all", 500),
        ("forward", 408),
        ("forward", 500),
    ] {
        let server = MockServer::start_async().await;
        let draft_id = if action == "reply-all" {
            "synthetic-reply-all-draft"
        } else {
            "synthetic-forward-draft"
        };
        let send = server
            .mock_async(move |when, then| {
                when.method(POST)
                    .path(format!("/v1.0/me/messages/{draft_id}/send"));
                then.status(status);
            })
            .await;
        let (provider, account, _browser_receiver) = draft_provider(&server).await;
        let draft_id = MessageId::try_from(draft_id.to_owned())
            .expect("synthetic draft ID is valid");

        assert_eq!(
            provider.send_draft(&account, &draft_id).await,
            Err(MailSendProviderError::OutcomeUnknown)
        );
        send.assert_calls_async(1).await;
    }
}

#[tokio::test]
async fn graph_existing_reply_still_uses_one_reply_post() {
    let server = MockServer::start_async().await;
    let reply = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/messages/source%2Fmessage/reply")
                .header("content-type", "application/json")
                .body(
                    r#"{"message":{"body":{"contentType":"Text","content":"Synthetic direct reply"}}}"#,
                );
            then.status(202);
        })
        .await;
    let (provider, account, _browser_receiver) = draft_provider(&server).await;
    let result = provider
        .reply_to_message(
            &account,
            MailReplyDraft::new(draft_source(&account), "Synthetic direct reply".to_owned()),
        )
        .await;

    assert_eq!(result, Ok(()));
    reply.assert_calls_async(1).await;
}
