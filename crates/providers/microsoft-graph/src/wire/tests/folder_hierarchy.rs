use httpmock::Mock;
use serde_json::Value;

use einfach_mail_application::{
    FolderHierarchyEntry, FolderHierarchyEntryKind, FolderHierarchySnapshot,
};

fn hierarchy_account_id() -> AccountId {
    AccountId::try_from("synthetic-account".to_owned()).expect("synthetic account ID is valid")
}

fn hierarchy_entry(
    folder_id: &str,
    parent_id: Option<&str>,
    hidden: bool,
    kind: FolderHierarchyEntryKind,
) -> FolderHierarchyEntry {
    let account_id = hierarchy_account_id();
    let folder_id = FolderId::try_from(folder_id.to_owned()).expect("synthetic folder ID is valid");
    let reference = FolderReference::new(account_id.clone(), folder_id);
    let parent = parent_id.map(|parent_id| {
        let parent_id =
            FolderId::try_from(parent_id.to_owned()).expect("synthetic parent ID is valid");
        FolderReference::new(account_id, parent_id)
    });
    FolderHierarchyEntry::new(reference, parent, hidden, kind)
}

fn hierarchy_reference(folder_id: &str) -> FolderReference {
    FolderReference::new(
        hierarchy_account_id(),
        FolderId::try_from(folder_id.to_owned()).expect("synthetic folder ID is valid"),
    )
}

fn hierarchy_snapshot(root_id: &str, entries: Vec<FolderHierarchyEntry>) -> FolderHierarchySnapshot {
    FolderHierarchySnapshot::try_new(
        hierarchy_account_id(),
        hierarchy_reference(root_id),
        entries,
    )
        .expect("synthetic hierarchy snapshot is valid")
}

fn root_folder(folder_id: &str, parent_id: &str, hidden: bool) -> Value {
    json!({
        "id": folder_id,
        "parentFolderId": parent_id,
        "isHidden": hidden,
    })
}

async fn mock_hierarchy_root(server: &MockServer, response: Value) -> Mock<'_> {
    server
        .mock_async(|when, then| {
            when.method(GET)
                .path("/v1.0/me/mailFolders")
                .query_param("includeHiddenFolders", "true")
                .query_param_count(r".*", r".*", 1)
                .query_param_missing("$select")
                .query_param_missing("$skiptoken")
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(response);
        })
        .await
}

async fn mock_hierarchy_children<'a>(
    server: &'a MockServer,
    folder_id: &str,
    response: Value,
) -> Mock<'a> {
    server
        .mock_async(|when, then| {
            when.method(GET)
                .path(format!(
                    "/v1.0/me/mailFolders/{folder_id}/childFolders"
                ))
                .query_param("includeHiddenFolders", "true")
                .query_param_count(r".*", r".*", 1)
                .query_param_missing("$select")
                .query_param_missing("$skiptoken")
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(response);
        })
        .await
}

async fn read_hierarchy_fixture(
    root_records: Vec<Value>,
    child_collections: Vec<(String, Value)>,
) -> Result<FolderHierarchySnapshot, GraphError> {
    let server = MockServer::start_async().await;
    let root = mock_hierarchy_root(&server, json!({"value": root_records})).await;
    let mut children = Vec::new();
    for (folder_id, response) in child_collections {
        children.push(mock_hierarchy_children(&server, &folder_id, response).await);
    }
    let (api, _transport) = synthetic_graph_api(&server);
    let result = api
        .fresh_folder_hierarchy(&hierarchy_account_id(), synthetic_access_token())
        .await;
    root.assert_async().await;
    for child in children {
        child.assert_async().await;
    }
    result
}

async fn read_root_response(response: Value) -> Result<FolderHierarchySnapshot, GraphError> {
    let server = MockServer::start_async().await;
    let root = mock_hierarchy_root(&server, response).await;
    let (api, _transport) = synthetic_graph_api(&server);
    let result = api
        .fresh_folder_hierarchy(&hierarchy_account_id(), synthetic_access_token())
        .await;
    root.assert_async().await;
    result
}

async fn assert_invalid_root(folder: Value) {
    assert_eq!(
        read_root_response(json!({"value": [folder]})).await,
        Err(GraphError::InvalidResponse)
    );
}

#[tokio::test]
async fn fresh_folder_hierarchy_requests_hidden_root_and_children_without_immutable_ids() {
    let server = MockServer::start_async().await;
    let root = mock_hierarchy_root(
        &server,
        json!({
            "value": [
                root_folder("synthetic-inbox-id", "synthetic-root-id", false),
                {
                    "@odata.type": "#microsoft.graph.mailFolder",
                    "id": "synthetic-sent-id",
                    "parentFolderId": "synthetic-root-id",
                    "isHidden": false
                }
            ]
        }),
    )
    .await;
    let inbox = mock_hierarchy_children(&server, "synthetic-inbox-id", json!({"value": []})).await;
    let sent = mock_hierarchy_children(&server, "synthetic-sent-id", json!({"value": []})).await;
    let (api, _transport) = synthetic_graph_api(&server);

    let hierarchy = api
        .fresh_folder_hierarchy(&hierarchy_account_id(), synthetic_access_token())
        .await
        .expect("complete synthetic hierarchy is read");

    assert_eq!(
        hierarchy,
        hierarchy_snapshot("synthetic-root-id", vec![
            hierarchy_entry(
                "synthetic-inbox-id",
                None,
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
            hierarchy_entry(
                "synthetic-sent-id",
                None,
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
        ])
    );
    root.assert_async().await;
    inbox.assert_async().await;
    sent.assert_async().await;
}

#[tokio::test]
async fn graph_fresh_hierarchy_preserves_discovered_mailbox_root() {
    let hierarchy = read_hierarchy_fixture(
        vec![root_folder(
            "synthetic-inbox",
            "synthetic-discovered-root",
            false,
        )],
        vec![("synthetic-inbox".to_owned(), json!({"value": []}))],
    )
    .await
    .expect("complete synthetic hierarchy is read");

    assert_eq!(
        hierarchy.mailbox_root(),
        &hierarchy_reference("synthetic-discovered-root")
    );
    assert_eq!(hierarchy.entries()[0].parent(), None);
}

#[tokio::test]
async fn fresh_folder_hierarchy_follows_root_and_child_pages() {
    let server = MockServer::start_async().await;
    let root_next = format!(
        "{}/v1.0/me/mailFolders?$skiptoken=opaque-root%2Fpage%20two%2Btoken",
        http_base_url(&server)
    );
    let child_next = format!(
        "{}/v1.0/me/mailFolders/synthetic-inbox/childFolders?$skiptoken=opaque-child%2Fpage%20two%2Btoken",
        http_base_url(&server)
    );
    let root_first = server
        .mock_async(|when, then| {
            when.method(GET)
                .path("/v1.0/me/mailFolders")
                .query_param("includeHiddenFolders", "true")
                .query_param_count(r".*", r".*", 1)
                .query_param_missing("$skiptoken")
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(json!({
                    "value": [root_folder("synthetic-inbox", "synthetic-root", false)],
                    "@odata.nextLink": root_next,
                }));
        })
        .await;
    let root_second = server
        .mock_async(|when, then| {
            when.method(GET)
                .path("/v1.0/me/mailFolders")
                .query_param("$skiptoken", "opaque-root/page two+token")
                .query_param_count(r".*", r".*", 1)
                .query_param_missing("includeHiddenFolders")
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(json!({
                    "value": [root_folder("synthetic-sent", "synthetic-root", false)]
                }));
        })
        .await;
    let inbox_first = server
        .mock_async(|when, then| {
            when.method(GET)
                .path("/v1.0/me/mailFolders/synthetic-inbox/childFolders")
                .query_param("includeHiddenFolders", "true")
                .query_param_count(r".*", r".*", 1)
                .query_param_missing("$skiptoken")
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(json!({
                    "value": [root_folder("synthetic-child-one", "synthetic-inbox", false)],
                    "@odata.nextLink": child_next,
                }));
        })
        .await;
    let inbox_second = server
        .mock_async(|when, then| {
            when.method(GET)
                .path("/v1.0/me/mailFolders/synthetic-inbox/childFolders")
                .query_param("$skiptoken", "opaque-child/page two+token")
                .query_param_count(r".*", r".*", 1)
                .query_param_missing("includeHiddenFolders")
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(json!({
                    "value": [root_folder("synthetic-child-two", "synthetic-inbox", false)]
                }));
        })
        .await;
    let sent = mock_hierarchy_children(&server, "synthetic-sent", json!({"value": []})).await;
    let child_one =
        mock_hierarchy_children(&server, "synthetic-child-one", json!({"value": []})).await;
    let child_two =
        mock_hierarchy_children(&server, "synthetic-child-two", json!({"value": []})).await;
    let (api, _transport) = synthetic_graph_api(&server);

    let hierarchy = api
        .fresh_folder_hierarchy(&hierarchy_account_id(), synthetic_access_token())
        .await
        .expect("all root and child continuation pages are followed");

    assert_eq!(
        hierarchy,
        hierarchy_snapshot("synthetic-root", vec![
            hierarchy_entry(
                "synthetic-inbox",
                None,
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
            hierarchy_entry(
                "synthetic-sent",
                None,
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
            hierarchy_entry(
                "synthetic-child-one",
                Some("synthetic-inbox"),
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
            hierarchy_entry(
                "synthetic-child-two",
                Some("synthetic-inbox"),
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
        ])
    );
    root_first.assert_async().await;
    root_second.assert_async().await;
    inbox_first.assert_async().await;
    inbox_second.assert_async().await;
    sent.assert_async().await;
    child_one.assert_async().await;
    child_two.assert_async().await;
}

#[tokio::test]
async fn fresh_folder_hierarchy_reconciles_learn_nested_search_folder() {
    let search_folder = json!({
        "@odata.type": "#microsoft.graph.mailSearchFolder",
        "id": "synthetic-search-id",
        "parentFolderId": "synthetic-inbox-id",
        "isHidden": false,
    });
    let hierarchy = read_hierarchy_fixture(
        vec![
            root_folder("synthetic-inbox-id", "synthetic-root-id", false),
            root_folder("synthetic-sent-id", "synthetic-root-id", false),
            search_folder.clone(),
        ],
        vec![
            (
                "synthetic-inbox-id".to_owned(),
                json!({"value": [search_folder]}),
            ),
            ("synthetic-sent-id".to_owned(), json!({"value": []})),
            ("synthetic-search-id".to_owned(), json!({"value": []})),
        ],
    )
    .await
    .expect("the repeated Learn-shaped search folder is reconciled");

    assert_eq!(
        hierarchy,
        hierarchy_snapshot("synthetic-root-id", vec![
            hierarchy_entry(
                "synthetic-inbox-id",
                None,
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
            hierarchy_entry(
                "synthetic-sent-id",
                None,
                false,
                FolderHierarchyEntryKind::OrdinaryMailFolder,
            ),
            hierarchy_entry(
                "synthetic-search-id",
                Some("synthetic-inbox-id"),
                false,
                FolderHierarchyEntryKind::SearchFolder,
            ),
        ])
    );
}

#[tokio::test]
async fn fresh_folder_hierarchy_recurses_into_hidden_and_search_folders_and_classifies_types() {
    let hierarchy = read_hierarchy_fixture(
        vec![
            root_folder("synthetic-inbox", "synthetic-root", false),
            json!({
                "@odata.type": "#microsoft.graph.mailFolder",
                "id": "synthetic-explicit-folder",
                "parentFolderId": "synthetic-root",
                "isHidden": false,
            }),
            json!({
                "@odata.type": "#microsoft.graph.mailFolder",
                "id": "synthetic-hidden-folder",
                "parentFolderId": "synthetic-root",
                "isHidden": true,
            }),
            json!({
                "@odata.type": "#microsoft.graph.mailSearchFolder",
                "id": "synthetic-search-folder",
                "parentFolderId": "synthetic-root",
                "isHidden": false,
            }),
            json!({
                "@odata.type": "#microsoft.graph.customFolder",
                "id": "synthetic-unsupported-folder",
                "parentFolderId": "synthetic-root",
                "isHidden": false,
            }),
        ],
        vec![
            ("synthetic-inbox".to_owned(), json!({"value": []})),
            (
                "synthetic-explicit-folder".to_owned(),
                json!({"value": []}),
            ),
            (
                "synthetic-hidden-folder".to_owned(),
                json!({
                    "value": [root_folder(
                        "synthetic-hidden-child",
                        "synthetic-hidden-folder",
                        false,
                    )]
                }),
            ),
            (
                "synthetic-search-folder".to_owned(),
                json!({
                    "value": [
                        json!({
                            "@odata.type": "#microsoft.graph.mailFolder",
                            "id": "synthetic-search-child",
                            "parentFolderId": "synthetic-search-folder",
                            "isHidden": false,
                        })
                    ]
                }),
            ),
            (
                "synthetic-unsupported-folder".to_owned(),
                json!({"value": []}),
            ),
            ("synthetic-hidden-child".to_owned(), json!({"value": []})),
            ("synthetic-search-child".to_owned(), json!({"value": []})),
        ],
    )
    .await
    .expect("hidden, search, and unsupported folders are retained and traversed");

    let by_id = hierarchy
        .entries()
        .iter()
        .map(|entry| (entry.reference().folder_id().as_str(), entry))
        .collect::<std::collections::HashMap<_, _>>();
    assert_eq!(by_id.len(), 7);
    assert_eq!(
        by_id["synthetic-inbox"].kind(),
        FolderHierarchyEntryKind::OrdinaryMailFolder
    );
    assert_eq!(
        by_id["synthetic-explicit-folder"].kind(),
        FolderHierarchyEntryKind::OrdinaryMailFolder
    );
    assert_eq!(
        by_id["synthetic-search-folder"].kind(),
        FolderHierarchyEntryKind::SearchFolder
    );
    assert_eq!(
        by_id["synthetic-unsupported-folder"].kind(),
        FolderHierarchyEntryKind::Unsupported
    );
    assert!(by_id["synthetic-hidden-folder"].is_hidden());
    assert_eq!(
        by_id["synthetic-hidden-child"]
            .parent()
            .expect("hidden child retains its parent")
            .folder_id()
            .as_str(),
        "synthetic-hidden-folder"
    );
    assert_eq!(
        by_id["synthetic-search-child"]
            .parent()
            .expect("search child retains its parent")
            .folder_id()
            .as_str(),
        "synthetic-search-folder"
    );
}

#[tokio::test]
async fn fresh_folder_hierarchy_rejects_malformed_fields_and_parent_mismatch() {
    let malformed_folders = [
        json!({"parentFolderId": "synthetic-root", "isHidden": false}),
        json!({"id": "", "parentFolderId": "synthetic-root", "isHidden": false}),
        json!({"id": 7, "parentFolderId": "synthetic-root", "isHidden": false}),
        json!({"id": "synthetic-id", "isHidden": false}),
        json!({"id": "synthetic-id", "parentFolderId": null, "isHidden": false}),
        json!({"id": "synthetic-id", "parentFolderId": "", "isHidden": false}),
        json!({"id": "synthetic-id", "parentFolderId": "synthetic-root"}),
        json!({"id": "synthetic-id", "parentFolderId": "synthetic-root", "isHidden": null}),
        json!({"id": "synthetic-id", "parentFolderId": "synthetic-root", "isHidden": "false"}),
        json!({
            "id": "synthetic-id",
            "parentFolderId": "synthetic-root",
            "isHidden": false,
            "@odata.type": null
        }),
        json!({
            "id": "synthetic-id",
            "parentFolderId": "synthetic-root",
            "isHidden": false,
            "@odata.type": 7
        }),
    ];
    for folder in malformed_folders {
        assert_invalid_root(folder).await;
    }
    assert_eq!(read_root_response(json!({})).await, Err(GraphError::InvalidResponse));
    assert_eq!(
        read_root_response(json!({
            "value": [root_folder("synthetic-id", "synthetic-root", false)],
            "@odata.nextLink": 7
        }))
        .await,
        Err(GraphError::InvalidResponse)
    );

    let hierarchy = read_hierarchy_fixture(
        vec![root_folder("synthetic-inbox", "synthetic-root", false)],
        vec![(
            "synthetic-inbox".to_owned(),
            json!({"value": [root_folder("synthetic-child", "synthetic-other-parent", false)]}),
        )],
    )
    .await;
    assert_eq!(hierarchy, Err(GraphError::InvalidResponse));
}

#[tokio::test]
async fn fresh_folder_hierarchy_rejects_conflicting_duplicate_records() {
    let conflicts = [
        (
            root_folder("synthetic-duplicate", "synthetic-root", false),
            json!({
                "@odata.type": "#microsoft.graph.mailFolder",
                "id": "synthetic-duplicate",
                "parentFolderId": "synthetic-root",
                "isHidden": false,
            }),
        ),
        (
            root_folder("synthetic-duplicate", "synthetic-root-one", false),
            root_folder("synthetic-duplicate", "synthetic-root-two", false),
        ),
        (
            root_folder("synthetic-duplicate", "synthetic-root", false),
            root_folder("synthetic-duplicate", "synthetic-root", true),
        ),
    ];
    for (first, second) in conflicts {
        assert_eq!(
            read_root_response(json!({"value": [first, second]})).await,
            Err(GraphError::InvalidResponse)
        );
    }
}

#[tokio::test]
async fn fresh_folder_hierarchy_rejects_unresolved_parents_and_cycles() {
    assert_eq!(
        read_root_response(json!({"value": []})).await,
        Err(GraphError::InvalidResponse)
    );

    let multiple_root_sentinels = vec![
        root_folder("synthetic-inbox", "synthetic-root-one", false),
        root_folder("synthetic-sent", "synthetic-root-two", false),
    ];
    assert_eq!(
        read_hierarchy_fixture(
            multiple_root_sentinels,
            vec![
                ("synthetic-inbox".to_owned(), json!({"value": []})),
                ("synthetic-sent".to_owned(), json!({"value": []})),
            ],
        )
        .await,
        Err(GraphError::InvalidResponse)
    );

    let unresolved_parent = vec![
        root_folder("synthetic-inbox", "synthetic-root", false),
        root_folder("synthetic-dangling", "synthetic-missing-parent", false),
    ];
    assert_eq!(
        read_hierarchy_fixture(
            unresolved_parent,
            vec![
                ("synthetic-inbox".to_owned(), json!({"value": []})),
                ("synthetic-dangling".to_owned(), json!({"value": []})),
            ],
        )
        .await,
        Err(GraphError::InvalidResponse)
    );

    let self_parent = vec![
        root_folder("synthetic-inbox", "synthetic-root", false),
        root_folder("synthetic-self", "synthetic-self", false),
    ];
    assert_eq!(
        read_hierarchy_fixture(
            self_parent,
            vec![
                ("synthetic-inbox".to_owned(), json!({"value": []})),
                ("synthetic-self".to_owned(), json!({"value": []})),
            ],
        )
        .await,
        Err(GraphError::InvalidResponse)
    );

    let cycle = vec![
        root_folder("synthetic-inbox", "synthetic-root", false),
        root_folder("synthetic-cycle-a", "synthetic-cycle-b", false),
        root_folder("synthetic-cycle-b", "synthetic-cycle-a", false),
    ];
    assert_eq!(
        read_hierarchy_fixture(
            cycle,
            vec![
                ("synthetic-inbox".to_owned(), json!({"value": []})),
                ("synthetic-cycle-a".to_owned(), json!({"value": []})),
                ("synthetic-cycle-b".to_owned(), json!({"value": []})),
            ],
        )
        .await,
        Err(GraphError::InvalidResponse)
    );
}

#[tokio::test]
async fn fresh_folder_hierarchy_rejects_repeated_links_and_shared_traversal_limits() {
    let repeated_server = MockServer::start_async().await;
    let repeated_link = format!(
        "{}/v1.0/me/mailFolders?includeHiddenFolders=true",
        http_base_url(&repeated_server)
    );
    let repeated_root = repeated_server
        .mock_async(|when, then| {
            when.method(GET)
                .path("/v1.0/me/mailFolders")
                .query_param("includeHiddenFolders", "true")
                .query_param_count(r".*", r".*", 1)
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(json!({
                    "value": [root_folder("synthetic-inbox", "synthetic-root", false)],
                    "@odata.nextLink": repeated_link,
                }));
        })
        .await;
    let repeated_child =
        mock_hierarchy_children(&repeated_server, "synthetic-inbox", json!({"value": []})).await;
    let (repeated_api, _repeated_transport) = synthetic_graph_api(&repeated_server);
    assert_eq!(
        repeated_api
            .fresh_folder_hierarchy(&hierarchy_account_id(), synthetic_access_token())
            .await,
        Err(GraphError::UnsafeLink)
    );
    repeated_root.assert_calls_async(1).await;
    repeated_child.assert_calls_async(0).await;

    let page_server = MockServer::start_async().await;
    let many_folders = (0..MAX_PAGINATION_PAGES)
        .map(|index| {
            root_folder(
                &format!("synthetic-folder-{index}"),
                "synthetic-root",
                false,
            )
        })
        .collect::<Vec<_>>();
    let page_root = mock_hierarchy_root(&page_server, json!({"value": many_folders})).await;
    let page_children = page_server
        .mock_async(|when, then| {
            when.method(GET)
                .path_matches(r"^/v1.0/me/mailFolders/synthetic-folder-[0-9]+/childFolders$")
                .query_param("includeHiddenFolders", "true")
                .query_param_count(r".*", r".*", 1)
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .json_body(json!({"value": []}));
        })
        .await;
    let (page_api, _page_transport) = synthetic_graph_api(&page_server);
    assert_eq!(
        page_api
            .fresh_folder_hierarchy(&hierarchy_account_id(), synthetic_access_token())
            .await,
        Err(GraphError::PaginationLimitExceeded)
    );
    page_root.assert_async().await;
    page_children
        .assert_calls_async(MAX_PAGINATION_PAGES - 1)
        .await;

    let byte_server = MockServer::start_async().await;
    let large_response_collection_count = 9;
    let byte_folders = (0..large_response_collection_count)
        .map(|index| {
            root_folder(
                &format!("synthetic-byte-folder-{index}"),
                "synthetic-root",
                false,
            )
        })
        .collect::<Vec<_>>();
    let byte_root = mock_hierarchy_root(&byte_server, json!({"value": byte_folders})).await;
    let child_response = format!(
        "{{\"value\":[],\"padding\":\"{}\"}}",
        "x".repeat(MAX_PAGINATION_RESPONSE_BYTES / large_response_collection_count)
    );
    let byte_children = byte_server
        .mock_async(|when, then| {
            when.method(GET)
                .path_matches(r"^/v1.0/me/mailFolders/synthetic-byte-folder-[0-8]/childFolders$")
                .query_param("includeHiddenFolders", "true")
                .query_param_count(r".*", r".*", 1)
                .header_missing("prefer");
            then.status(200)
                .header("content-type", "application/json")
                .body(child_response);
        })
        .await;
    let (byte_api, _byte_transport) = synthetic_graph_api(&byte_server);
    assert_eq!(
        byte_api
            .fresh_folder_hierarchy(&hierarchy_account_id(), synthetic_access_token())
            .await,
        Err(GraphError::PaginationLimitExceeded)
    );
    byte_root.assert_async().await;
    byte_children
        .assert_calls_async(large_response_collection_count)
        .await;
}
