use std::sync::atomic::AtomicUsize;

use httpmock::{HttpMockRequest, HttpMockResponse};
use serde_json::{Value, json};

use einfach_mail_application::MarkFolderReadReport;

const FOLDER_READ_PATH: &str = "/v1.0/me/mailFolders/synthetic-folder-id/messages";
const FOLDER_READ_ACCESS_TOKEN: &str = "synthetic-folder-read-access";

async fn folder_read_provider(
    server: &MockServer,
) -> (MicrosoftGraphProvider, FolderReference) {
    let (browser_sender, _browser_receiver) = mpsc::unbounded_channel();
    let provider = synthetic_provider(
        server,
        browser_sender,
        Arc::new(MemoryRefreshTokenStore::new(None)),
    );
    let account_id = AccountId::try_from("synthetic-folder-read-account".to_owned())
        .expect("synthetic account ID is valid");
    *provider.config.session.lock().await = Some(ProviderSession {
        account_id: account_id.clone(),
        access_token: Some(access_token(FOLDER_READ_ACCESS_TOKEN)),
    });
    let folder = FolderReference::new(
        account_id,
        FolderId::try_from("synthetic-folder-id".to_owned())
            .expect("synthetic folder ID is valid"),
    );
    (provider, folder)
}

fn unread_page(messages: Vec<Value>, continuation: Option<String>) -> Value {
    let mut page = json!({"value": messages});
    if let Some(continuation) = continuation {
        page["@odata.nextLink"] = json!(continuation);
    }
    page
}

fn unread_message(id: &str) -> Value {
    json!({"id": id, "isReadReceiptRequested": false})
}

fn initial_folder_read_url(server: &MockServer) -> String {
    let mut url = Url::parse(&format!("{}{}", http_base_url(server), FOLDER_READ_PATH))
        .expect("synthetic folder URL is valid");
    url.query_pairs_mut()
        .append_pair("$filter", "isRead eq false")
        .append_pair("$select", "id,isReadReceiptRequested")
        .append_pair("$top", "1000");
    url.to_string()
}

fn response_path_and_query(link: &str) -> String {
    let url = Url::parse(link).expect("synthetic continuation link is valid");
    match url.query() {
        Some(query) => format!("{}?{query}", url.path()),
        None => url.path().to_owned(),
    }
}

fn request_body(request: &HttpMockRequest) -> Value {
    serde_json::from_str(&request.body_string()).expect("synthetic batch request is JSON")
}

fn confirmed_batch_response(request: &Value) -> Value {
    let requests = request["requests"]
        .as_array()
        .expect("synthetic batch has a request array");
    json!({
        "responses": requests.iter().map(|subrequest| json!({
            "id": subrequest["id"],
            "status": 200,
            "body": {"isRead": true}
        })).collect::<Vec<_>>()
    })
}

fn assert_mark_folder_read_counts(
    report: MarkFolderReadReport,
    expected: (usize, usize, usize, usize, usize),
) {
    let MarkFolderReadReport::Items(counts) = report else {
        panic!("folder read returned per-message counts");
    };
    assert_eq!(counts.total(), expected.0, "total unread messages");
    assert_eq!(counts.confirmed(), expected.1, "confirmed messages");
    assert_eq!(counts.failed(), expected.2, "failed messages");
    assert_eq!(counts.uncertain(), expected.3, "uncertain messages");
    assert_eq!(counts.not_attempted(), expected.4, "unattempted messages");
}

#[tokio::test]
async fn graph_folder_read_lists_v1_messages_and_receipt_state() {
    let server = MockServer::start_async().await;
    let continuation = format!(
        "{}/v1.0/me/mailFolders/synthetic-folder-id/messages?cursor=opaque%2Fnext&checkpoint=synthetic",
        http_base_url(&server)
    );
    let listing_uris = Arc::new(Mutex::new(Vec::new()));
    let first_uris = Arc::clone(&listing_uris);
    let first_page = unread_page(
        vec![unread_message("synthetic-message-a")],
        Some(continuation.clone()),
    );
    let first = server
        .mock_async(move |when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("$filter", "isRead eq false")
                .query_param("$select", "id,isReadReceiptRequested")
                .query_param("$top", "1000")
                .header(
                    "authorization",
                    format!("Bearer {FOLDER_READ_ACCESS_TOKEN}"),
                );
            then.respond_with(move |request: &HttpMockRequest| {
                first_uris
                    .lock()
                    .expect("synthetic URI log mutex is not poisoned")
                    .push(request.uri_str().to_owned());
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(first_page.to_string())
                    .build()
            });
        })
        .await;
    let next_uris = Arc::clone(&listing_uris);
    let second_page = unread_page(vec![unread_message("synthetic-message-b")], None);
    let next = server
        .mock_async(move |when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("cursor", "opaque/next")
                .query_param("checkpoint", "synthetic")
                .header(
                    "authorization",
                    format!("Bearer {FOLDER_READ_ACCESS_TOKEN}"),
                );
            then.respond_with(move |request: &HttpMockRequest| {
                next_uris
                    .lock()
                    .expect("synthetic URI log mutex is not poisoned")
                    .push(request.uri_str().to_owned());
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(second_page.to_string())
                    .build()
            });
        })
        .await;
    let batch_bytes = Arc::new(Mutex::new(Vec::new()));
    let captured_batch_bytes = Arc::clone(&batch_bytes);
    let batch = server
        .mock_async(move |when, then| {
            when.method(POST)
                .path("/v1.0/$batch")
                .header("content-type", "application/json")
                .header(
                    "authorization",
                    format!("Bearer {FOLDER_READ_ACCESS_TOKEN}"),
                );
            then.respond_with(move |request: &HttpMockRequest| {
                let body = request.body_string();
                let parsed_body = serde_json::from_str(&body)
                    .expect("synthetic folder-read batch body is JSON");
                captured_batch_bytes
                    .lock()
                    .expect("synthetic batch log mutex is not poisoned")
                    .push(body);
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(confirmed_batch_response(&parsed_body).to_string())
                    .build()
            });
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    let report = provider
        .mark_folder_read(&folder)
        .await
        .expect("synthetic server unread set is marked read");

    assert_mark_folder_read_counts(report, (2, 2, 0, 0, 0));
    first.assert_calls_async(1).await;
    next.assert_calls_async(1).await;
    batch.assert_calls_async(1).await;
    let uris = listing_uris
        .lock()
        .expect("synthetic URI log mutex is not poisoned");
    let initial = Url::parse(&uris[0]).expect("initial unread request URL is valid");
    assert_eq!(
        initial.query_pairs().collect::<Vec<_>>(),
        [
            ("$filter".into(), "isRead eq false".into()),
            ("$select".into(), "id,isReadReceiptRequested".into()),
            ("$top".into(), "1000".into()),
        ]
    );
    assert_eq!(response_path_and_query(&uris[1]), response_path_and_query(&continuation));
    assert_eq!(
        batch_bytes
            .lock()
            .expect("synthetic batch log mutex is not poisoned")
            .as_slice(),
        [r#"{"requests":[{"id":"1","method":"PATCH","url":"/me/messages/synthetic-message-a","headers":{"Content-Type":"application/json"},"body":{"isRead":true}},{"id":"2","method":"PATCH","url":"/me/messages/synthetic-message-b","headers":{"Content-Type":"application/json"},"body":{"isRead":true}}]}"#]
    );
}

#[tokio::test]
async fn graph_folder_read_collects_every_page_before_the_first_patch() {
    let server = MockServer::start_async().await;
    let continuation = format!(
        "{}/v1.0/me/mailFolders/synthetic-folder-id/messages?cursor=synthetic-second-page",
        http_base_url(&server)
    );
    let events = Arc::new(Mutex::new(Vec::new()));
    let first_events = Arc::clone(&events);
    let first_page = unread_page(
        vec![unread_message("synthetic-message-a")],
        Some(continuation.clone()),
    );
    let first = server
        .mock_async(move |when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("$filter", "isRead eq false");
            then.respond_with(move |_request: &HttpMockRequest| {
                first_events
                    .lock()
                    .expect("synthetic event mutex is not poisoned")
                    .push("page-one");
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(first_page.to_string())
                    .build()
            });
        })
        .await;
    let second_events = Arc::clone(&events);
    let second_page = unread_page(vec![unread_message("synthetic-message-b")], None);
    let second = server
        .mock_async(move |when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("cursor", "synthetic-second-page");
            then.respond_with(move |_request: &HttpMockRequest| {
                second_events
                    .lock()
                    .expect("synthetic event mutex is not poisoned")
                    .push("page-two");
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(second_page.to_string())
                    .build()
            });
        })
        .await;
    let batch_events = Arc::clone(&events);
    let batch = server
        .mock_async(move |when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.respond_with(move |request: &HttpMockRequest| {
                batch_events
                    .lock()
                    .expect("synthetic event mutex is not poisoned")
                    .push("batch");
                let request = request_body(request);
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(confirmed_batch_response(&request).to_string())
                    .build()
            });
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    let report = provider
        .mark_folder_read(&folder)
        .await
        .expect("synthetic pages are read before the batch");

    assert_mark_folder_read_counts(report, (2, 2, 0, 0, 0));
    assert_eq!(
        events
            .lock()
            .expect("synthetic event mutex is not poisoned")
            .as_slice(),
        ["page-one", "page-two", "batch"]
    );
    first.assert_calls_async(1).await;
    second.assert_calls_async(1).await;
    batch.assert_calls_async(1).await;
}

#[tokio::test]
async fn graph_folder_read_pagination_limit_sends_no_patch() {
    let repeated_server = MockServer::start_async().await;
    let repeated_link = initial_folder_read_url(&repeated_server);
    let repeated_page = unread_page(
        vec![unread_message("synthetic-message-repeated")],
        Some(repeated_link),
    );
    let repeated_listing = repeated_server
        .mock_async(move |when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("$filter", "isRead eq false")
                .query_param("$select", "id,isReadReceiptRequested")
                .query_param("$top", "1000");
            then.status(200)
                .header("content-type", "application/json")
                .body(repeated_page.to_string());
        })
        .await;
    let repeated_patch = repeated_server
        .mock_async(|when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.status(200).json_body(json!({"responses": []}));
        })
        .await;
    let (repeated_provider, repeated_folder) = folder_read_provider(&repeated_server).await;
    assert_eq!(
        repeated_provider.mark_folder_read(&repeated_folder).await,
        Err(MailOperationError::InvalidResponse)
    );
    repeated_listing.assert_calls_async(1).await;
    repeated_patch.assert_calls_async(0).await;

    let failed_page_server = MockServer::start_async().await;
    let failed_page_link = format!(
        "{}/v1.0/me/mailFolders/synthetic-folder-id/messages?cursor=synthetic-failed-page",
        http_base_url(&failed_page_server)
    );
    let first_page = unread_page(
        vec![unread_message("synthetic-message-first-page")],
        Some(failed_page_link),
    );
    let first = failed_page_server
        .mock_async(move |when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("$filter", "isRead eq false");
            then.status(200)
                .header("content-type", "application/json")
                .body(first_page.to_string());
        })
        .await;
    let second = failed_page_server
        .mock_async(|when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("cursor", "synthetic-failed-page");
            then.status(503).body("synthetic page failure");
        })
        .await;
    let failed_patch = failed_page_server
        .mock_async(|when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.status(200).json_body(json!({"responses": []}));
        })
        .await;
    let (failed_provider, failed_folder) = folder_read_provider(&failed_page_server).await;
    assert_eq!(
        failed_provider.mark_folder_read(&failed_folder).await,
        Err(MailOperationError::ServiceUnavailable)
    );
    first.assert_calls_async(1).await;
    second.assert_calls_async(1).await;
    failed_patch.assert_calls_async(0).await;
}

#[tokio::test]
async fn graph_folder_read_batches_at_most_twenty_and_correlates_by_id() {
    let server = MockServer::start_async().await;
    let messages = (1..=41)
        .map(|index| unread_message(&format!("synthetic-message-{index}")))
        .collect();
    let page = unread_page(messages, None);
    let listing = server
        .mock_async(move |when, then| {
            when.method(GET)
                .path(FOLDER_READ_PATH)
                .query_param("$filter", "isRead eq false");
            then.status(200)
                .header("content-type", "application/json")
                .body(page.to_string());
        })
        .await;
    let calls = Arc::new(AtomicUsize::new(0));
    let responder_calls = Arc::clone(&calls);
    let captured_requests = Arc::new(Mutex::new(Vec::new()));
    let requests = Arc::clone(&captured_requests);
    let batch = server
        .mock_async(move |when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.respond_with(move |request: &HttpMockRequest| {
                let call_index = responder_calls.fetch_add(1, Ordering::SeqCst);
                let request_body = request_body(request);
                requests
                    .lock()
                    .expect("synthetic request log mutex is not poisoned")
                    .push(request_body.clone());
                let subrequests = request_body["requests"]
                    .as_array()
                    .expect("synthetic batch has subrequests");
                let responses = subrequests
                    .iter()
                    .rev()
                    .map(|subrequest| {
                        let failed = call_index == 1
                            && subrequest["url"] == "/me/messages/synthetic-message-40";
                        json!({
                            "id": subrequest["id"],
                            "status": if failed { 400 } else { 200 },
                            "body": if failed { json!({"error":"synthetic rejection"}) } else { json!({"isRead":true}) }
                        })
                    })
                    .collect::<Vec<_>>();
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(json!({"responses": responses}).to_string())
                    .build()
            });
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    let report = provider
        .mark_folder_read(&folder)
        .await
        .expect("synthetic batches produce per-message counts");

    assert_mark_folder_read_counts(report, (41, 39, 1, 0, 1));
    listing.assert_calls_async(1).await;
    batch.assert_calls_async(2).await;
    assert_eq!(calls.load(Ordering::SeqCst), 2);
    let requests = captured_requests
        .lock()
        .expect("synthetic request log mutex is not poisoned");
    assert_eq!(
        requests
            .iter()
            .map(|request| request["requests"].as_array().map(Vec::len))
            .collect::<Vec<_>>(),
        [Some(20), Some(20)]
    );
    for request in requests.iter().flat_map(|batch| {
        batch["requests"]
            .as_array()
            .expect("synthetic batch has subrequests")
    }) {
        assert_eq!(request["method"], "PATCH");
        assert!(request["url"].as_str().is_some_and(|url| url.starts_with("/me/messages/")));
        assert_eq!(request["headers"]["Content-Type"], "application/json");
        assert_eq!(request["body"], json!({"isRead":true}));
    }
}

#[tokio::test]
async fn graph_folder_read_requires_exact_read_state_confirmation() {
    let server = MockServer::start_async().await;
    let messages = [
        "synthetic-message-confirmed",
        "synthetic-message-missing",
        "synthetic-message-false",
        "synthetic-message-malformed",
        "synthetic-message-empty",
    ];
    let page = unread_page(messages.iter().map(|id| unread_message(id)).collect(), None);
    let listing = server
        .mock_async(move |when, then| {
            when.method(GET).path(FOLDER_READ_PATH);
            then.status(200)
                .header("content-type", "application/json")
                .body(page.to_string());
        })
        .await;
    let batch = server
        .mock_async(|when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.respond_with(|request: &HttpMockRequest| {
                let body = request_body(request);
                let requests = body["requests"]
                    .as_array()
                    .expect("synthetic batch has subrequests");
                let responses = requests
                    .iter()
                    .rev()
                    .map(|subrequest| {
                        let url = subrequest["url"].as_str().unwrap_or_default();
                        match url {
                            "/me/messages/synthetic-message-missing" => json!({
                                "id": subrequest["id"], "status": 200, "body": {"id":"synthetic-message-missing"}
                            }),
                            "/me/messages/synthetic-message-false" => json!({
                                "id": subrequest["id"], "status": 200, "body": {"isRead":false}
                            }),
                            "/me/messages/synthetic-message-malformed" => json!({
                                "id": subrequest["id"], "status": 200, "body": {"isRead":"true"}
                            }),
                            "/me/messages/synthetic-message-empty" => json!({
                                "id": subrequest["id"], "status": 200
                            }),
                            _ => json!({
                                "id": subrequest["id"], "status": 200, "body": {"isRead":true}
                            }),
                        }
                    })
                    .collect::<Vec<_>>();
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(json!({"responses": responses}).to_string())
                    .build()
            });
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    let report = provider
        .mark_folder_read(&folder)
        .await
        .expect("synthetic batch reports only exact read confirmations");

    assert_mark_folder_read_counts(report, (5, 1, 0, 4, 0));
    listing.assert_calls_async(1).await;
    batch.assert_calls_async(1).await;
}

#[tokio::test]
async fn graph_folder_read_classifies_known_errors_and_does_not_retry_429() {
    let server = MockServer::start_async().await;
    let page = unread_page(
        vec![
            unread_message("synthetic-message-400"),
            unread_message("synthetic-message-401"),
            unread_message("synthetic-message-429"),
        ],
        None,
    );
    let listing = server
        .mock_async(move |when, then| {
            when.method(GET).path(FOLDER_READ_PATH);
            then.status(200)
                .header("content-type", "application/json")
                .body(page.to_string());
        })
        .await;
    let calls = Arc::new(AtomicUsize::new(0));
    let responder_calls = Arc::clone(&calls);
    let batch = server
        .mock_async(move |when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.respond_with(move |request: &HttpMockRequest| {
                responder_calls.fetch_add(1, Ordering::SeqCst);
                let request = request_body(request);
                let requests = request["requests"]
                    .as_array()
                    .expect("synthetic batch has subrequests");
                let responses = requests
                    .iter()
                    .map(|subrequest| {
                        let status = match subrequest["url"].as_str() {
                            Some(url) if url.ends_with("-400") => 400,
                            Some(url) if url.ends_with("-401") => 401,
                            _ => 429,
                        };
                        json!({
                            "id": subrequest["id"],
                            "status": status,
                            "body": {"error":"synthetic known rejection"}
                        })
                    })
                    .collect::<Vec<_>>();
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(json!({"responses": responses}).to_string())
                    .build()
            });
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    let report = provider
        .mark_folder_read(&folder)
        .await
        .expect("synthetic 4xx responses are explicit failures");

    assert_mark_folder_read_counts(report, (3, 0, 3, 0, 0));
    listing.assert_calls_async(1).await;
    batch.assert_calls_async(1).await;
    assert_eq!(calls.load(Ordering::SeqCst), 1);
}

#[tokio::test]
async fn graph_folder_read_stops_after_failed_or_uncertain_batch() {
    let server = MockServer::start_async().await;
    let page = unread_page(
        (1..=41)
            .map(|index| unread_message(&format!("synthetic-message-{index}")))
            .collect(),
        None,
    );
    let listing = server
        .mock_async(move |when, then| {
            when.method(GET).path(FOLDER_READ_PATH);
            then.status(200)
                .header("content-type", "application/json")
                .body(page.to_string());
        })
        .await;
    let calls = Arc::new(AtomicUsize::new(0));
    let responder_calls = Arc::clone(&calls);
    let batch = server
        .mock_async(move |when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.respond_with(move |request: &HttpMockRequest| {
                responder_calls.fetch_add(1, Ordering::SeqCst);
                let request = request_body(request);
                let requests = request["requests"]
                    .as_array()
                    .expect("synthetic batch has subrequests");
                let responses = requests
                    .iter()
                    .rev()
                    .map(|subrequest| {
                        let url = subrequest["url"].as_str().unwrap_or_default();
                        let status = if url.ends_with("-20") {
                            400
                        } else if url.ends_with("-19") {
                            503
                        } else {
                            200
                        };
                        let body = if status == 200 {
                            json!({"isRead":true})
                        } else {
                            json!({"error":"synthetic result"})
                        };
                        json!({"id":subrequest["id"], "status":status, "body":body})
                    })
                    .collect::<Vec<_>>();
                HttpMockResponse::builder()
                    .status(200)
                    .header("content-type", "application/json")
                    .body(json!({"responses": responses}).to_string())
                    .build()
            });
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    let report = provider
        .mark_folder_read(&folder)
        .await
        .expect("synthetic first batch reports partial outcomes");

    assert_mark_folder_read_counts(report, (41, 18, 1, 1, 21));
    listing.assert_calls_async(1).await;
    batch.assert_calls_async(1).await;
    assert_eq!(calls.load(Ordering::SeqCst), 1);
}

#[tokio::test]
async fn graph_folder_read_invalid_response_set_is_uncertain() {
    let invalid_sets = [
        (
            200,
            r#"{"responses":[{"id":"1","status":200,"body":{"isRead":true}},{"id":"2","status":200,"body":{"isRead":true}}]}"#,
        ),
        (
            200,
            r#"{"responses":[{"id":"1","status":200,"body":{"isRead":true}},{"id":"1","status":200,"body":{"isRead":true}},{"id":"3","status":200,"body":{"isRead":true}}]}"#,
        ),
        (
            200,
            r#"{"responses":[{"id":"1","status":200,"body":{"isRead":true}},{"id":"2","status":200,"body":{"isRead":true}},{"id":"unexpected","status":200,"body":{"isRead":true}}]}"#,
        ),
        (200, "not-json"),
        (503, "synthetic outer failure"),
    ];

    for (outer_status, response_body) in invalid_sets {
        let server = MockServer::start_async().await;
        let page = unread_page(
            vec![
                unread_message("synthetic-message-a"),
                unread_message("synthetic-message-b"),
                unread_message("synthetic-message-c"),
            ],
            None,
        );
        let listing = server
            .mock_async(move |when, then| {
                when.method(GET).path(FOLDER_READ_PATH);
                then.status(200)
                    .header("content-type", "application/json")
                    .body(page.to_string());
            })
            .await;
        let batch = server
            .mock_async(move |when, then| {
                when.method(POST).path("/v1.0/$batch");
                then.status(outer_status).body(response_body);
            })
            .await;
        let (provider, folder) = folder_read_provider(&server).await;

        let report = provider
            .mark_folder_read(&folder)
            .await
            .expect("invalid synthetic response set remains uncertain");

        assert_mark_folder_read_counts(report, (3, 0, 0, 3, 0));
        listing.assert_calls_async(1).await;
        batch.assert_calls_async(1).await;
    }
}

#[tokio::test]
async fn graph_folder_read_receipt_risk_sends_no_patch() {
    let unsafe_receipt_states = [
        json!({"id":"synthetic-message-missing"}),
        json!({"id":"synthetic-message-null","isReadReceiptRequested":null}),
        json!({"id":"synthetic-message-true","isReadReceiptRequested":true}),
        json!({"id":"synthetic-message-invalid","isReadReceiptRequested":"invalid"}),
    ];

    for message in unsafe_receipt_states {
        let server = MockServer::start_async().await;
        let page = unread_page(vec![message], None);
        let listing = server
            .mock_async(move |when, then| {
                when.method(GET).path(FOLDER_READ_PATH);
                then.status(200)
                    .header("content-type", "application/json")
                    .body(page.to_string());
            })
            .await;
        let patch = server
            .mock_async(|when, then| {
                when.method(POST).path("/v1.0/$batch");
                then.status(200).json_body(json!({"responses": []}));
            })
            .await;
        let (provider, folder) = folder_read_provider(&server).await;

        assert_eq!(
            provider.mark_folder_read(&folder).await,
            Err(MailOperationError::ReadReceiptRisk)
        );
        listing.assert_calls_async(1).await;
        patch.assert_calls_async(0).await;
    }
}

#[tokio::test]
async fn graph_folder_read_no_unread_sends_no_batch() {
    let server = MockServer::start_async().await;
    let listing = server
        .mock_async(|when, then| {
            when.method(GET).path(FOLDER_READ_PATH);
            then.status(200)
                .header("content-type", "application/json")
                .json_body(json!({"value": []}));
        })
        .await;
    let patch = server
        .mock_async(|when, then| {
            when.method(POST).path("/v1.0/$batch");
            then.status(200).json_body(json!({"responses": []}));
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    assert_eq!(
        provider
            .mark_folder_read(&folder)
            .await
            .expect("synthetic empty unread set is a successful result"),
        MarkFolderReadReport::NoUnread
    );
    listing.assert_calls_async(1).await;
    patch.assert_calls_async(0).await;
}

async fn assert_folder_read_batch_auth_failure_is_uncertain(status: u16) {
    let server = MockServer::start_async().await;
    let unread = unread_page(vec![unread_message("synthetic-auth-failure-message")], None);
    let listing = server
        .mock_async(move |when, then| {
            when.method(GET).path(FOLDER_READ_PATH);
            then.status(200)
                .header("content-type", "application/json")
                .body(unread.to_string());
        })
        .await;
    let batch = server
        .mock_async(move |when, then| {
            when.method(POST)
                .path("/v1.0/$batch")
                .header(
                    "authorization",
                    format!("Bearer {FOLDER_READ_ACCESS_TOKEN}"),
                );
            then.status(status);
        })
        .await;
    let (provider, folder) = folder_read_provider(&server).await;

    let report = provider
        .mark_folder_read(&folder)
        .await
        .expect("outer auth response keeps the caller-visible outcome uncertain");
    assert_mark_folder_read_counts(report, (1, 0, 0, 1, 0));
    listing.assert_calls_async(1).await;
    batch.assert_calls_async(1).await;
    let session = provider.config.session.lock().await;
    assert!(session
        .as_ref()
        .is_some_and(|session| session.access_token.is_none()));
}

#[tokio::test]
async fn graph_folder_read_outer_401_keeps_unknown_outcome_and_invalidates_token_once() {
    assert_folder_read_batch_auth_failure_is_uncertain(401).await;
}

#[tokio::test]
async fn graph_folder_read_outer_403_keeps_unknown_outcome_and_invalidates_token_once() {
    assert_folder_read_batch_auth_failure_is_uncertain(403).await;
}
