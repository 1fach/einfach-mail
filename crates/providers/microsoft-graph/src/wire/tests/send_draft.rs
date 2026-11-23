use einfach_mail_domain::{
    MailForwardDraft, MailForwardHeaders, MailForwardSourceText, MailRecipients,
    MailReplyAllDraft, PlainTextBody,
};

fn draft_source() -> MailReplySource {
    let account = AccountId::try_from("synthetic-account".to_owned())
        .expect("synthetic account ID is valid");
    let folder = FolderReference::new(
        account,
        FolderId::try_from("synthetic-folder".to_owned()).expect("synthetic folder ID is valid"),
    );
    MailReplySource::new(
        folder,
        MessageId::try_from("source/message".to_owned()).expect("synthetic source ID is valid"),
    )
}

fn forward_submission() -> einfach_mail_domain::MailForwardSubmission {
    let recipients = MailRecipients::try_new(vec![
        "forward-recipient@example.test"
            .parse::<MailRecipient>()
            .expect("synthetic recipient is valid"),
    ])
    .expect("forward recipients are non-empty");
    let source_text = MailForwardSourceText::new(
        MailForwardHeaders::default()
            .with_from(Some("Synthetic Sender <sender@example.test>".to_owned()))
            .with_date(Some("2030-01-02T03:04:05Z".to_owned()))
            .with_to(Some("Original Recipient <to@example.test>".to_owned()))
            .with_cc(Some("Copy Recipient <cc@example.test>".to_owned()))
            .with_subject(Some("Synthetic source subject".to_owned())),
        PlainTextBody::new("Synthetic source body".to_owned()),
    );
    MailForwardDraft::new(
        draft_source(),
        recipients,
        PlainTextBody::new("Synthetic forward note".to_owned()),
    )
    .compose(&source_text)
}

fn forward_source_response(id: &str, content_type: &str) -> serde_json::Value {
    json!({
        "id": id,
        "from": {"emailAddress": {"address": "sender@example.test", "name": "Synthetic Sender"}},
        "toRecipients": [{"emailAddress": {"address": "to@example.test", "name": "Original Recipient"}}],
        "ccRecipients": [{"emailAddress": {"address": "cc@example.test", "name": "Copy Recipient"}}],
        "subject": "Synthetic source subject",
        "sentDateTime": "2030-01-02T03:04:05Z",
        "body": {"contentType": content_type, "content": "Synthetic source body"}
    })
}

#[tokio::test]
async fn graph_reply_all_uses_create_reply_all_v1_and_text_body() {
    let server = MockServer::start_async().await;
    let request = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/messages/source%2Fmessage/createReplyAll")
                .header("prefer", "IdType=\"ImmutableId\"")
                .header("content-type", "application/json")
                .body(
                    r#"{"message":{"body":{"contentType":"Text","content":"Synthetic reply-all body"}}}"#,
                );
            then.status(201)
                .header("content-type", "application/json")
                .body(r#"{"id":"synthetic-reply-all-draft"}"#);
        })
        .await;
    let (api, _transport) = synthetic_graph_api(&server);
    let draft = MailReplyAllDraft::new(
        draft_source(),
        PlainTextBody::new("Synthetic reply-all body".to_owned()),
    );

    assert_eq!(
        api.create_reply_all_draft(&draft, synthetic_access_token())
            .await
            .expect("Graph creates a reply-all draft")
            .as_str(),
        "synthetic-reply-all-draft"
    );
    request.assert_async().await;
}

#[tokio::test]
async fn graph_forward_source_get_requests_text_and_requires_confirmation() {
    let server = MockServer::start_async().await;
    let request = server
        .mock_async(|when, then| {
            when.method(GET)
                .path("/v1.0/me/messages/source%2Fmessage")
                .query_param(
                    "$select",
                    "id,from,toRecipients,ccRecipients,subject,sentDateTime,body",
                )
                .header(
                    "prefer",
                    "IdType=\"ImmutableId\", outlook.body-content-type=\"text\"",
                );
            then.status(200)
                .header(
                    "Preference-Applied",
                    "outlook.body-content-type=\"text\"",
                )
                .json_body(forward_source_response("source/message", "text"));
        })
        .await;
    let (api, _transport) = synthetic_graph_api(&server);
    let source_text = api
        .read_forward_source_text(&draft_source(), synthetic_access_token())
        .await
        .expect("Graph confirms the Text body preference");
    let submission = MailForwardDraft::new(
        draft_source(),
        MailRecipients::try_new(vec![
            "forward-recipient@example.test"
                .parse::<MailRecipient>()
                .expect("synthetic recipient is valid"),
        ])
        .expect("forward recipients are non-empty"),
        PlainTextBody::new("Synthetic forward note".to_owned()),
    )
    .compose(&source_text);

    assert!(submission.body().as_str().contains("From: Synthetic Sender <sender@example.test>"));
    assert!(submission.body().as_str().contains("Synthetic source body"));
    request.assert_async().await;
}

async fn assert_forward_source_rejected(status: u16, preference: Option<&str>, body: String) {
    let server = MockServer::start_async().await;
    let source = server
        .mock_async(move |when, then| {
            when.method(GET).path("/v1.0/me/messages/source%2Fmessage");
            if let Some(preference) = preference {
                then.status(status)
                    .header("Preference-Applied", preference)
                    .body(body);
            } else {
                then.status(status).body(body);
            }
        })
        .await;
    let create = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/messages/source%2Fmessage/createForward");
            then.status(201);
        })
        .await;
    let send = server
        .mock_async(|when, then| {
            when.method(POST).path("/v1.0/me/messages/synthetic-draft/send");
            then.status(202);
        })
        .await;
    let (api, _transport) = synthetic_graph_api(&server);

    assert!(api
        .read_forward_source_text(&draft_source(), synthetic_access_token())
        .await
        .is_err());
    source.assert_async().await;
    create.assert_calls_async(0).await;
    send.assert_calls_async(0).await;
}

#[tokio::test]
async fn graph_forward_unverified_source_text_never_reaches_create_or_send() {
    let text_preference = Some("outlook.body-content-type=\"text\"");
    let text_source = forward_source_response("source/message", "text").to_string();
    let html_source = forward_source_response("source/message", "html").to_string();
    let wrong_id = forward_source_response("another/message", "text").to_string();
    let missing_body = {
        let mut response = forward_source_response("source/message", "text");
        response
            .as_object_mut()
            .expect("synthetic response is an object")
            .remove("body");
        response.to_string()
    };

    assert_forward_source_rejected(200, None, text_source.clone()).await;
    assert_forward_source_rejected(
        200,
        Some("outlook.body-content-type=\"html\""),
        text_source.clone(),
    )
    .await;
    assert_forward_source_rejected(200, text_preference, html_source).await;
    assert_forward_source_rejected(200, text_preference, missing_body).await;
    assert_forward_source_rejected(200, text_preference, wrong_id).await;
    assert_forward_source_rejected(200, text_preference, "not-json".to_owned()).await;
    assert_forward_source_rejected(500, text_preference, text_source).await;
}

#[tokio::test]
async fn graph_forward_uses_create_forward_v1_with_complete_text_body() {
    let server = MockServer::start_async().await;
    let create = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/messages/source%2Fmessage/createForward")
                .header("prefer", "IdType=\"ImmutableId\"")
                .header("content-type", "application/json")
                .body(
                    r#"{"message":{"body":{"contentType":"Text","content":"Synthetic forward note\n\n---------- Forwarded message ----------\nFrom: Synthetic Sender <sender@example.test>\nDate: 2030-01-02T03:04:05Z\nTo: Original Recipient <to@example.test>\nCc: Copy Recipient <cc@example.test>\nSubject: Synthetic source subject\n\nSynthetic source body"},"toRecipients":[{"emailAddress":{"address":"forward-recipient@example.test"}}]}}"#,
                );
            then.status(201)
                .header("content-type", "application/json")
                .body(r#"{"id":"synthetic-forward-draft"}"#);
        })
        .await;
    let (api, _transport) = synthetic_graph_api(&server);

    assert_eq!(
        api.create_forward_draft(&forward_submission(), synthetic_access_token())
            .await
            .expect("Graph creates a complete Text forward draft")
            .as_str(),
        "synthetic-forward-draft"
    );
    create.assert_async().await;
}

#[tokio::test]
async fn graph_draft_create_requires_one_created_message_and_usable_id() {
    for (status, body, expected_error) in [
        (201, "", GraphError::SendOutcomeUnknown),
        (201, "{}", GraphError::SendOutcomeUnknown),
        (201, r#"{"id":""}"#, GraphError::SendOutcomeUnknown),
        (
            201,
            r#"{"id":"synthetic-draft"}{"id":"other-draft"}"#,
            GraphError::SendOutcomeUnknown,
        ),
        (200, r#"{"id":"synthetic-draft"}"#, GraphError::SendOutcomeUnknown),
        (400, r#"{"error":"rejected"}"#, GraphError::SendRejected),
    ] {
        let server = MockServer::start_async().await;
        let reply_all = server
            .mock_async(move |when, then| {
                when.method(POST)
                    .path("/v1.0/me/messages/source%2Fmessage/createReplyAll");
                then.status(status).body(body);
            })
            .await;
        let (api, _transport) = synthetic_graph_api(&server);
        let draft = MailReplyAllDraft::new(
            draft_source(),
            PlainTextBody::new("Synthetic reply-all".to_owned()),
        );

        assert_eq!(
            api.create_reply_all_draft(&draft, synthetic_access_token())
                .await,
            Err(expected_error)
        );
        reply_all.assert_calls_async(1).await;
    }
}

#[tokio::test]
async fn graph_reply_all_and_forward_send_use_zero_length_body() {
    let server = MockServer::start_async().await;
    let reply_all_send = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/messages/synthetic-reply-all-draft/send")
                .header("content-length", "0")
                .body("");
            then.status(202);
        })
        .await;
    let forward_send = server
        .mock_async(|when, then| {
            when.method(POST)
                .path("/v1.0/me/messages/synthetic-forward-draft/send")
                .header("content-length", "0")
                .body("");
            then.status(202);
        })
        .await;
    let (api, _transport) = synthetic_graph_api(&server);

    for draft_id in ["synthetic-reply-all-draft", "synthetic-forward-draft"] {
        api.send_draft(
            &MessageId::try_from(draft_id.to_owned()).expect("synthetic draft ID is valid"),
            synthetic_access_token(),
        )
        .await
        .expect("empty 202 confirms the send request");
    }
    reply_all_send.assert_async().await;
    forward_send.assert_async().await;
}

#[tokio::test]
async fn graph_draft_send_accepts_only_202_empty_body() {
    for (status, body, expected) in [
        (202, "", Ok(())),
        (202, "synthetic response bytes", Err(GraphError::SendOutcomeUnknown)),
        (200, "", Err(GraphError::SendOutcomeUnknown)),
        (204, "", Err(GraphError::SendOutcomeUnknown)),
        (400, "synthetic rejection", Err(GraphError::SendRejected)),
    ] {
        let server = MockServer::start_async().await;
        let send = server
            .mock_async(move |when, then| {
                when.method(POST)
                    .path("/v1.0/me/messages/synthetic-draft/send");
                then.status(status).body(body);
            })
            .await;
        let (api, _transport) = synthetic_graph_api(&server);
        let draft_id = MessageId::try_from("synthetic-draft".to_owned())
            .expect("synthetic draft ID is valid");

        assert_eq!(api.send_draft(&draft_id, synthetic_access_token()).await, expected);
        send.assert_calls_async(1).await;
    }
}
