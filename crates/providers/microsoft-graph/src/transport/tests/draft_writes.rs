#[tokio::test]
async fn graph_draft_write_transport_loss_does_not_retry_for_both_operations() {
    for (operation, path) in [
        (
            Some(GraphPostJsonOperation::ReplyAllDraftCreate),
            "/v1.0/me/messages/synthetic-source/createReplyAll",
        ),
        (
            Some(GraphPostJsonOperation::ForwardDraftCreate),
            "/v1.0/me/messages/synthetic-source/createForward",
        ),
        (None, "/v1.0/me/messages/synthetic-reply-all-draft/send"),
        (None, "/v1.0/me/messages/synthetic-forward-draft/send"),
    ] {
        let listener = TcpListener::bind(("127.0.0.1", 0))
            .await
            .expect("synthetic loopback listener binds");
        let address = listener
            .local_addr()
            .expect("synthetic loopback listener has an address");
        let accepted_requests = tokio::spawn(async move {
            let (mut stream, _) = listener
                .accept()
                .await
                .expect("synthetic draft write request connects");
            let mut request = Vec::new();
            let mut chunk = [0_u8; 2048];
            let received = stream
                .read(&mut chunk)
                .await
                .expect("synthetic draft write request bytes are readable");
            assert!(received > 0, "the Graph POST reaches the fixture server");
            request.extend_from_slice(&chunk[..received]);
            assert!(
                request.starts_with(format!("POST {path} HTTP/1.1\r\n").as_bytes()),
                "the expected draft operation reaches the fixture server"
            );
            drop(stream);

            usize::from(
                tokio::time::timeout(Duration::from_millis(250), listener.accept())
                    .await
                    .is_ok(),
            ) + 1
        });
        let transport = GraphTransport::start_for_fixtures().expect("fixture worker starts");
        let url = graph_url(&format!("http://{address}{path}"));
        let result = match operation {
            Some(operation) => transport
                .handle()
                .post_json(
                    operation,
                    url,
                    synthetic_access_token(),
                    br#"{"body":{"contentType":"Text","content":"Synthetic"}}"#.to_vec(),
                )
                .await
                .map(|_| ()),
            None => transport
                .handle()
                .send_draft(url, synthetic_access_token())
                .await,
        };

        assert_eq!(result, Err(GraphError::SendOutcomeUnknown));
        assert_eq!(
            accepted_requests
                .await
                .expect("synthetic server observes draft write attempts"),
            1,
            "an uncertain draft write is not replayed"
        );
    }
}
