#[test]
fn graph_profile_advertises_the_expected_mail_and_calendar_actions() {
    let profile = AccountProfile::try_from(super::GraphUserProfile {
        id: Some("synthetic-account".to_owned()),
        display_name: Some("Ada Example".to_owned()),
        mail: Some("ada@example.test".to_owned()),
        user_principal_name: Some("ada@example.test".to_owned()),
    })
    .expect("synthetic Graph profile is valid");

    let capabilities = profile.capabilities();
    assert!(capabilities.can_review_mail_write_permission());
    assert!(capabilities.mail().supports(MailAction::CreateFolder));
    assert_eq!(
        capabilities.mail(),
        MailCapabilities::from_actions([
            MailAction::SetReadState,
            MailAction::SetFollowUpFlagStatus,
            MailAction::Send,
            MailAction::Reply,
            MailAction::Move,
            MailAction::Delete,
            MailAction::SetJunkStatus,
            MailAction::Copy,
            MailAction::CreateFolder,
        ])
    );
    assert!(capabilities.mail().supports(MailAction::Copy));
    assert_eq!(capabilities.calendar(), CalendarCapabilities::full_access());
}

#[tokio::test]
async fn profile_read_does_not_follow_a_graph_redirect() {
    let server = MockServer::start_async().await;
    let redirect = server
        .mock_async(|when, then| {
            when.method(GET).path("/v1.0/me");
            then.status(302).header("Location", "/redirected");
        })
        .await;
    let redirect_target = server
        .mock_async(|when, then| {
            when.method(GET).path("/redirected");
            then.status(200)
                .header("content-type", "application/json")
                .body(r#"{"id":"synthetic-account"}"#);
        })
        .await;
    let (api, transport) = synthetic_graph_api(&server);
    let profile_endpoint = Url::parse(&http_url(&server, "/v1.0/me"))
        .expect("synthetic Graph profile endpoint is valid");

    assert_eq!(
        api.load_profile(&profile_endpoint, synthetic_access_token())
            .await,
        Err(GraphError::Transport)
    );
    redirect.assert_calls_async(1).await;
    redirect_target.assert_calls_async(0).await;
    drop(transport);
}
