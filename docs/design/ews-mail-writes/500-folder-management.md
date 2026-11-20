# Folder management

- Status: proposed design for [issue #500](https://github.com/1fach/einfach-mail/issues/500). No capability is enabled by this document. ADR 0068 governs every EWS write.
- Verification: synthetic fixtures only are planned. No Microsoft 365 tenant or live Exchange host ran these operations.
- Scope: create, rename, move, delete, and empty folders on Graph v1.0 and EWS. Only create, rename, and move may proceed to implementation after this design merges. Delete and empty remain blocked until explicit owner acceptance.

## Part 1. Design

### Decisions

| Decision | Choice | Reason |
| --- | --- | --- |
| D1 | Add separate MailAction variants CreateFolder, RenameFolder, and MoveFolder for non-destructive folder operations. Add DeleteFolder and EmptyFolder only in D-F1 after explicit owner acceptance. | Folder actions must not inherit message Move or Delete capability. |
| D2 | Split non-destructive create/rename/move from destructive delete/empty. Implement only the first part after design review. | Delete and empty may remove mail and folder structure and need explicit owner acceptance. |
| D3 | Model create with an optional parent and display name; rename with a folder reference and name; move with folder and destination references; delete and empty with one target reference after owner acceptance. | These use the account-scoped FolderReference and MailFolder parent concepts in crates/domain/src/mail.rs:171-220. Provider IDs and change keys stay outside domain types. |
| D4 | Validate account, visibility, and a fresh complete folder tree before each write. For move, reject the target itself and any descendant as destination. | A stale or partial tree cannot prove a destination is safe, and a cycle would corrupt navigation. |
| D5 | If cached MailFolderKind is unresolved, resolve and compare all six provider identities before rename, move, or delete; if any identity is unresolved, fail closed. For Empty, resolve the Deleted Items identity and refuse if unresolved. Compare target and affected descendants against Inbox, Sent Items, Drafts, Deleted Items, Junk Email, and Archive by ID, never display name. | ADR 0067 owns these six kinds. An unresolved kind does not prove a folder is ordinary. |
| D6 | Advertise one capability only after that operation is implemented and tested. Graph uses existing delegated Mail.ReadWrite consent. EWS checks the authenticated product build and enables an action only in its final unit at or above 15.0.847.32. | ADRs 0058 and 0068 require per-operation gates; EWS uses the Exchange 2013 SP1 schema floor. |
| D7 | After a confirmed folder write, require a successful full account sync before any next mail or folder write. Do not optimistically edit the local tree. | A response does not establish the complete hierarchy, and a move may return a new ID. |
| D8 | Treat the provider-returned folder ID as authoritative. Never infer identity stability from rename or move and never rekey a cached row by display name. | Both providers return folder data, while Microsoft and the references do not settle folder-ID stability across moves. |
| D9 | Define Empty as removing direct mail messages and preserving all child folders. Graph v1.0 uses one message DELETE per item. EWS uses EmptyFolder with DeleteSubFolders=false and DeleteType=MoveToDeletedItems. Deleted Items remains outside #500. | Wino empties its mail list only. Thunderbird Graph also deletes child folders, and Thunderbird EWS sets HardDelete and DeleteSubFolders=true. Preserving children lowers the blast radius. |
| D10 | Delete uses Graph DELETE /me/mailFolders/{id} and EWS DeleteFolder with DeleteType=MoveToDeletedItems. Never use EWS HardDelete. | Microsoft Learn defines EWS DeleteType=MoveToDeletedItems as moving a folder to Deleted Items (https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/deletefolder, read 2026-11-19). Graph DELETE returns no body and its recovery/content behavior is not documented. Require confirmation; promise no in-app undo. |
| D11 | EWS Delete and Empty run a fresh receipt preflight over every item the operation can affect. Require every item to be RealItem::Message. Refuse non-Message items, incomplete enumeration, missing IsRead, or unread messages without an explicit false IsReadReceiptRequested. | The T0 meeting-item contract accepts only Message. The bulk operation must not bypass that allowlist, and the 90-day cache is not a full inventory. |
| D12 | For EWS folder-wide Delete and Empty, one exact Success/NoError confirms only the folder-level operation. Every dispatched error, warning, malformed or mismatched response, or transport failure is uncertain because there are no per-message outcomes. Do not retry; require account sync. | ADR 0068 point 12 requires a partial-outcome rule. The response does not identify which items changed. |
| D13 | Graph Empty batches at most 20 independent message deletions. Correlate every response by request ID. On any failed, missing, duplicate, malformed, or uncertain response, stop later batches, report confirmed and unresolved counts, and require sync. Never replay a batch. | Microsoft documents a 20-request limit, unordered subresponses, and a batch-level 200 that does not mean all requests succeeded. |
| D14 | Never automatically retry. Create, Delete, and Empty are non-idempotent. Rename and Move are desired-state operations, but an unknown result is not proof that replay is safe. | A retry can duplicate a folder, repeat a move/delete, or compound a partial destructive operation. A new user action requires successful sync first. |
| D15 | Destructive preflight retains and classifies raw folder types. Graph accepts only the declared base mailFolder type and rejects mailSearchFolder or any other derived/unknown type. EWS accepts only the known base Folder variant with FolderClass IPF.Note; it rejects SearchFolder and unsupported/unknown variants or classes. Delete refuses a target subtree containing any search or unsupported type; Empty refuses such a target. Search results are never treated as physical folder contents. | Graph search folders are virtual and can contain messages matching criteria in source folders. EWS SearchFolder is a distinct folder element with SearchParameters. Neither provider's folder-wide mutation semantics for search folders are established. |

### Data shapes and ownership

- The domain owns the three non-destructive MailAction variants. D-F1 adds DeleteFolder and EmptyFolder after owner acceptance.
- Non-destructive application requests use operation-specific values: FolderCreateRequest { parent: Option<FolderReference>, display_name: FolderDisplayName }, FolderRenameRequest { folder, display_name }, and FolderMoveRequest { folder, destination }. None parent means mailbox root.
- FolderDisplayName is a domain newtype. Reject an empty value and unrepresentable control characters before a provider call. Do not trim or rewrite text. Provider-specific maximum lengths and normalization remain unverified.
- The application owns account validation, capability checks, fresh-tree validation, well-known protection, confirmation, reservations, recovery, and sync readiness. Providers own Graph JSON or EWS SOAP, response validation, version checks, and ID conversion.
- The encrypted MailCache stays authoritative. Successful synchronize_account lists a full folder snapshot, calls replace_folders, then syncs every listed folder (crates/application/src/mail/workflow/sync.rs:50-67). The schema cascades removed folder rows to message/body and delta rows (crates/persistence/src/shared/schema/migrations.rs:8-42,58-71; crates/persistence/src/mail/store/folders.rs:29-45). If a move changes IDs, sync removes rows under missing IDs and reimports messages under provider-returned IDs; never map identities by name.
- If full sync fails after replacing the tree, AccountWorkflowRecovery remains not-ready. The next successful full sync rebuilds the current view; no write can proceed in between. The design does not promise stale messages remain visible during failed/incomplete sync.
- Use the account reservation and MailSyncReconciliationGuard pattern (crates/application/src/mail/workflow/actions.rs:849-871). Leave the guard unresolved after uncertain, partial, cancelled-after-dispatch, or confirmed-but-unsynced results. Create, Rename, and Move return ConfirmedNeedsSync, ConfirmedAndSynced, or OutcomeUnknownNeedsSync. D-F1 defines destructive result types, including PartialNeedsSync { confirmed, total }, after owner acceptance. EWS bulk calls never invent per-message counts from a folder response.

### Validation and failure mapping

Validate locally before contacting a provider. Check the exact operation capability before provider reads or marker creation. Refuse without cache mutation for:

- AccountMismatch: target, parent, or destination belongs to another account.
- FolderNotFound: target or destination is absent from the current complete visible tree.
- InvalidFolderName: empty or invalid boundary input.
- InvalidFolderDestination: self or descendant move, or destination outside the same tree.
- WellKnownFolder: rename, move, or delete targets a protected identity; Empty targets Deleted Items (which is outside #500).
- FolderKindsUnresolved: an identity could not be resolved or confirmed absent.
- UnsupportedFolderType: destructive preflight finds a search folder or a folder type/class that is not explicitly supported.
- UnsupportedOperation: exact capability is unavailable.
- OperationInProgress: account reservation is already held.
- FolderHierarchyChanged: fresh provider relationship differs from the caller's expected relationship; sync and require a new action.
- ReadReceiptRisk: an unread EWS message requests a receipt or its receipt state is unknown.
- UnsupportedItemKind: EWS preflight encounters any non-Message item.
- InvalidResponse: malformed external hierarchy or response.

Only a refusal proven to occur before dispatch is a definite failure. Never show raw Graph/EWS text, IDs, SOAP, or tokens.

### Fresh hierarchy and well-known-folder preflight

1. Validate the cached account-scoped reference and operation capability.
2. Obtain the complete raw provider hierarchy. Graph recursively pages root and childFolders collections with includeHiddenFolders=true and retains any @odata.type annotation before mapping an entry to MailFolder. The collection declares the base mailFolder type, so an omitted annotation is the base type; an explicit mailSearchFolder or any other derived/unknown type is not. EWS starts SyncFolderHierarchy at msgfolderroot with SyncState=None and continues until IncludesLastFolderInRange=true, retaining the raw Folder variant and FolderClass before normal mapping. Any missing page, repeated cursor, duplicate ID, invalid parent, unsupported type/class, or resource limit refuses the write.
3. For Delete, every folder in the fresh target subtree must have a supported ordinary mail-folder type. A search folder or unsupported/unknown type anywhere in that subtree refuses before item enumeration or folder-write dispatch. For Empty, the fresh target itself must have a supported ordinary mail-folder type; reject a search folder or unsupported/unknown type before listing messages. Empty preserves child folders, so their contents are outside its operation.
4. For Rename, Move, and Delete, resolve all six protected aliases. An explicitly absent optional Archive is distinct from unresolved. Any unresolved result disables the operation. Compare IDs, not display names. For Empty, resolve the Deleted Items alias and refuse if unresolved.
5. Rename, Move, and Delete must not target any protected well-known folder. Delete also refuses if its affected subtree contains a protected identity. Empty may target other well-known folders, but Deleted Items remains outside #501 and must be refused; Empty preserves child folders.
6. For Move, the target cannot equal the destination and cannot appear in the destination's ancestor chain. Require the destination in the same fresh tree and account.
7. Repeat preflight under the account reservation immediately before dispatch. External clients can still change the tree or items between preflight and write; no provider conditional write ties the folder mutation to this snapshot. This race is unverified and is a live check.

### Graph v1.0 requests and responses

Use the configured Graph authority and the existing Prefer: IdType="ImmutableId" transport header. Never use beta. IDs below are synthetic and path-encoded by the existing authority builder.

#### Create

Root request:

~~~
POST /v1.0/me/mailFolders
Content-Type: application/json

{"displayName":"Projects"}
~~~

Child request:

~~~
POST /v1.0/me/mailFolders/synthetic-parent-id/childFolders
Content-Type: application/json

{"displayName":"Projects"}
~~~

Microsoft documents 201 Created and a mailFolder body. Require non-empty id, exact displayName, and the expected parentFolderId for child creation. A missing or mismatched response after dispatch is uncertain. Root parent is established by the next full sync.

~~~
HTTP/1.1 201 Created
Content-Type: application/json

{"id":"synthetic-created-folder-id","displayName":"Projects","parentFolderId":"synthetic-parent-id"}
~~~

#### Rename

~~~
PATCH /v1.0/me/mailFolders/synthetic-folder-id
Content-Type: application/json

{"displayName":"Projects"}
~~~

Require 200 OK and a mailFolder body with a non-empty id, requested displayName, and the preflight parent. Microsoft documents displayName as writable but does not establish ID stability.

~~~
HTTP/1.1 200 OK
Content-Type: application/json

{"id":"synthetic-folder-id","displayName":"Projects","parentFolderId":"synthetic-parent-id"}
~~~

#### Move

~~~
POST /v1.0/me/mailFolders/synthetic-folder-id/move
Content-Type: application/json

{"destinationId":"synthetic-destination-id"}
~~~

Require 200 OK and a mailFolder with non-empty id and parentFolderId equal to destination. Treat the returned ID as authoritative even if it differs from the source. Full sync reconciles descendants and messages.

~~~
HTTP/1.1 200 OK
Content-Type: application/json

{"id":"synthetic-moved-folder-id","displayName":"Projects","parentFolderId":"synthetic-destination-id"}
~~~

#### Delete

~~~
DELETE /v1.0/me/mailFolders/synthetic-folder-id
~~~

Before dispatch, use the fresh raw hierarchy to confirm that the target and every descendant are base mailFolder entries. Refuse without a DELETE if any entry is a mailSearchFolder or has an unsupported/unknown derived type. Microsoft documents that this endpoint can delete a mailSearchFolder, but it does not establish that deleting one affects only the virtual folder or its search results; this design does not allow that operation.

Microsoft documents 204 No Content. It has no body or ID. Confirm only endpoint-level folder deletion; do not infer descendant, message, or recovery effects. Then require full account sync.

~~~
HTTP/1.1 204 No Content
~~~

#### Empty direct messages

Before requesting messages, require the fresh raw hierarchy to identify the target as the base mailFolder type. Refuse a mailSearchFolder or unsupported/unknown derived type before listing messages. A mailSearchFolder is virtual and returns matching messages, which may come from its configured source folders; deleting those results cannot be described as removing only messages physically contained by the selected folder. Child folders remain preserved and are not part of this target-type check.

First enumerate every page:

~~~
GET /v1.0/me/mailFolders/synthetic-folder-id/messages?$select=id,isRead,isReadReceiptRequested
~~~

Follow each @odata.nextLink until absent. Every item must have a non-empty ID and explicit state. Malformed/incomplete enumeration prevents all deletes. This is provider-side inventory outside the 90-day cache. Conservatively refuse an unread message whose receipt-request state is true or missing until a Graph tenant check confirms safe behavior.

Delete each message through JSON batching at POST /v1.0/$batch. A batch has at most 20 unique request IDs:

~~~
POST /v1.0/$batch
Accept: application/json
Content-Type: application/json

{"requests":[
  {"id":"delete-1","method":"DELETE","url":"/me/mailFolders/synthetic-folder-id/messages/synthetic-message-id"},
  {"id":"delete-2","method":"DELETE","url":"/me/mailFolders/synthetic-folder-id/messages/synthetic-message-id-2"}
]}
~~~

Responses may be reordered. In this example delete-1 is confirmed and delete-2 is uncertain; the client stops before the next batch:

~~~
HTTP/1.1 200 OK
Content-Type: application/json

{"responses":[
  {"id":"delete-2","status":429,"headers":{"Retry-After":"10"},"body":{"error":{"code":"TooManyRequests"}}},
  {"id":"delete-1","status":204}
]}
~~~

Require one matching response for each request ID and status 204 for each confirmed deletion. Responses may be reordered; batch-level 200 is not enough. A 429 response identifies a failed subrequest, but the documentation does not establish that no server-side effect occurred, so classify it as uncertain. A missing/duplicate response, malformed body, any other non-204 status, or lost transport is also uncertain for that item. Stop before another batch; retain confirmed and unresolved counts; never replay. DELETE has no response ID. Full account sync reconciles the current provider-visible folder and message state. The design makes no claim about whether a deleted message appears in Deleted Items; confirm that on a Graph tenant. Children stay in place.

Do not offer Empty for Deleted Items. Emptying Inbox, Sent Items, Drafts, Junk Email, or Archive remains allowed after confirmation because #500 prohibits rename/move/delete of well-known folders and #501 alone owns emptying Deleted Items.

#### Folder and message inventory pages

Microsoft Graph lists top-level folders separately from each folder's children. Include hidden folders on both collection routes and recursively follow every exact `@odata.nextLink` until it is absent. Do not treat counts as an inventory. The examples use synthetic `graph.example.test` next links and shortened page data; production follows the exact `@odata.nextLink` returned by Graph.

The destructive inventory preserves raw @odata.type values before ordinary MailFolder mapping. Microsoft Learn's response example omits the annotation for base mailFolder entries and includes #microsoft.graph.mailSearchFolder for a search folder. An omitted annotation is therefore treated as the collection's declared base type; an explicit mailSearchFolder or any other derived/unknown type is refused for destructive work. Do not let the JSON deserializer discard annotations. The current Graph WireFolder in crates/providers/microsoft-graph/src/wire/mail.rs:438-462 keeps only ordinary folder fields and drops @odata.type, so future destructive inventory must retain this provider-only type evidence before normal mapping.

Root folder page:

~~~
GET /v1.0/me/mailFolders/?includeHiddenFolders=true&$top=2

HTTP/1.1 200 OK
Content-Type: application/json

{"value":[
  {"id":"synthetic-folder-1","parentFolderId":"synthetic-root-id","displayName":"Synthetic folder 1","isHidden":false},
  {"id":"synthetic-folder-2","parentFolderId":"synthetic-root-id","displayName":"Synthetic folder 2","isHidden":false}
],"@odata.nextLink":"https://graph.example.test/v1.0/me/mailFolders/?includeHiddenFolders=true&$skiptoken=synthetic-root-page-2"}
~~~

For each returned folder, page its children using the same hidden-folder option:

~~~
GET /v1.0/me/mailFolders/synthetic-folder-1/childFolders?includeHiddenFolders=true&$top=2

HTTP/1.1 200 OK
Content-Type: application/json

{"value":[
  {"id":"synthetic-child-1","parentFolderId":"synthetic-folder-1","displayName":"Synthetic child","isHidden":false}
],"@odata.nextLink":"https://graph.example.test/v1.0/me/mailFolders/synthetic-folder-1/childFolders?includeHiddenFolders=true&$skiptoken=synthetic-child-page-2"}
~~~

The same collection can contain a search folder. Preserve its explicit type annotation for the destructive preflight:

~~~
GET /v1.0/me/mailFolders/synthetic-folder-1/childFolders?includeHiddenFolders=true

HTTP/1.1 200 OK
Content-Type: application/json

{"value":[{"@odata.type":"#microsoft.graph.mailSearchFolder","id":"synthetic-search-folder-id","parentFolderId":"synthetic-folder-1","displayName":"Synthetic search folder","childFolderCount":0,"unreadItemCount":0,"totalItemCount":0,"isHidden":false}]}
~~~

Enumerate every direct message page in each affected folder. Request only ID and the properties needed by the receipt guard; absent required values fail closed.

~~~
GET /v1.0/me/mailFolders/synthetic-folder-1/messages?$select=id,isRead,isReadReceiptRequested&$top=2

HTTP/1.1 200 OK
Content-Type: application/json

{"value":[
  {"id":"synthetic-message-1","isRead":false,"isReadReceiptRequested":false},
  {"id":"synthetic-message-2","isRead":true}
],"@odata.nextLink":"https://graph.example.test/v1.0/me/mailFolders/synthetic-folder-1/messages?$select=id,isRead,isReadReceiptRequested&$skiptoken=synthetic-message-page-2"}
~~~

The unread item is eligible only because its receipt state is explicitly false; the read item does not need that property. On later pages, retain the original operation's required selected fields as represented by the returned link. Never fetch or log message content.

### EWS requests and pinned types

Cargo.lock pins ews 0.1.2 under ~/.cargo/registry/src/index.crates.io-1949cf8c6b5b557f/ews-0.1.2/src/types/.

- create_folder.rs:12-18 defines CreateFolder with parent_folder_id and folders; FolderResponseMessage contains the returned folders.
- update_folder.rs:18-38 defines SetFolderField, FolderChange(s), and UpdateFolder; UpdateFolderResponseMessage contains Folders.
- move_folder.rs:12-19 defines MoveFolder over CopyMoveFolderData; the typed response contains folders.
- delete_folder.rs:12-30 and empty_folder.rs:12-35 define the requests and typed empty response messages.
- sync_folder_hierarchy.rs:18-33,40-47 supports full descendant enumeration with no SyncState and paginated state.
- find_item.rs:12-40,47-79 supports Shallow and Associated traversal, ItemShape, and the RootFolder paging response; common.rs:1268-1348 defines IndexedPageItemView and BasePoint.
- common.rs:35-55 provides AdditionalProperties and FieldURI; common.rs:305-363 provides distinguished and concrete folder IDs; common.rs:388-392 provides DeleteType; common.rs:430-580 provides folder variants; common.rs:593-605 provides RealItem; common.rs:812-830 contains IsReadReceiptRequested and IsRead.
- FindFolder is absent from ews 0.1.2 but unnecessary here. Existing provider already uses SyncFolderHierarchy (crates/providers/exchange-ews/src/provider/mail.rs:471-524). Destructive preflight must retain all folder IDs and classes; the ordinary mapper deliberately drops non-mail types (provider/mail.rs:540-585).
- Every request/response, hierarchy, paging, and receipt type needed by this design exists. No new crate type is required. No direct FindFolder request is proposed.

#### Fresh folder and item inventory

Preserve the raw EWS Folder variant and FolderClass during destructive preflight. The pinned ews 0.1.2 type has a distinct Folder::SearchFolder variant (common.rs:430-580). Do not pass destructive inventory through the ordinary EWS mapper first: crates/providers/exchange-ews/src/provider/mail.rs:540-585 groups SearchFolder with other variants and can project an IPF.Note search folder into MailFolder. For this design, only Folder::Folder with the exact IPF.Note class is a supported destructive target; reject SearchFolder, other folder variants, a missing class, IPF.Note subclasses, or any unknown class before FindItem or a folder-write request. Keep this type evidence in provider-private inventory, not in the domain MailFolder.

Begin with a full hierarchy request from `msgfolderroot`, omitting SyncState. The response returns folder IDs, parent IDs and classes in Changes, plus the new state token and terminal-page flag. Reuse the returned SyncState in the next identical request until IncludesLastFolderInRange is true. Accumulate all changes and keep raw folder types. This is the existing SyncFolderHierarchy operation used by the provider; the example requests AllProperties so the safety preflight has the metadata it needs.

First-page request:

~~~
<m:SyncFolderHierarchy xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                       xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:FolderShape><t:BaseShape>AllProperties</t:BaseShape></m:FolderShape>
  <m:SyncFolderId><t:DistinguishedFolderId Id="msgfolderroot"/></m:SyncFolderId>
</m:SyncFolderHierarchy>
~~~

Response:

~~~
<m:SyncFolderHierarchyResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                               xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:SyncFolderHierarchyResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:SyncState>synthetic-hierarchy-state-1</m:SyncState>
      <m:IncludesLastFolderInRange>false</m:IncludesLastFolderInRange>
      <m:Changes><t:Create><t:Folder>
        <t:FolderId Id="synthetic-folder-id"/>
        <t:ParentFolderId Id="synthetic-root-id"/>
        <t:FolderClass>IPF.Note</t:FolderClass>
        <t:DisplayName>Synthetic folder</t:DisplayName>
      </t:Folder></t:Create></m:Changes>
    </m:SyncFolderHierarchyResponseMessage>
  </m:ResponseMessages>
</m:SyncFolderHierarchyResponse>
~~~

The continuation repeats the request with `<m:SyncState>synthetic-hierarchy-state-1</m:SyncState>` and accumulates its changes. Accept only one exact Success/NoError response. Any non-Success response, repeated state, malformed change, missing folder/parent identity, or exhausted resource limit refuses before any write.

For each affected folder, run FindItem twice, once with `Traversal="Shallow"` for normal items and once with `Traversal="Associated"` for associated items. Page each traversal from Offset 0, then use the returned IndexedPagingOffset. Continue until IncludesLastItemInRange is true; a non-terminal response without a strictly advancing offset refuses. Include only ItemId, IsRead, and IsReadReceiptRequested. Every returned object must deserialize as `RealItem::Message`.

First-page request (repeat with `Traversal="Associated"`):

~~~
<m:FindItem xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
            xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"
            Traversal="Shallow">
  <m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:AdditionalProperties>
    <t:FieldURI FieldURI="message:IsRead"/>
    <t:FieldURI FieldURI="message:IsReadReceiptRequested"/>
  </t:AdditionalProperties></m:ItemShape>
  <m:IndexedPageItemView MaxEntriesReturned="1" BasePoint="Beginning" Offset="0"/>
  <m:ParentFolderIds><t:FolderId Id="synthetic-folder-id"/></m:ParentFolderIds>
</m:FindItem>
~~~

Response excerpt (one returned message):

~~~
<m:FindItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                    xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages><m:FindItemResponseMessage ResponseClass="Success">
    <m:ResponseCode>NoError</m:ResponseCode>
    <m:RootFolder TotalItemsInView="2" IndexedPagingOffset="1" IncludesLastItemInRange="false">
      <t:Items><t:Message>
        <t:ItemId Id="synthetic-message-id"/>
        <t:IsRead>false</t:IsRead>
        <t:IsReadReceiptRequested>false</t:IsReadReceiptRequested>
      </t:Message></t:Items>
    </m:RootFolder>
  </m:FindItemResponseMessage></m:ResponseMessages>
</m:FindItemResponse>
~~~

The next request uses `Offset="1"`; repeat independently for Associated traversal. Accept only one exact Success/NoError response per page. A read message may omit IsReadReceiptRequested. An unread message must include the property with false; true or missing returns ReadReceiptRisk. Missing ID or IsRead, a non-Message item, a page gap, or incomplete terminal state refuses the folder operation.

#### Create

~~~
<m:CreateFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ParentFolderId><t:FolderId Id="synthetic-parent-id"/></m:ParentFolderId>
  <m:Folders>
    <t:Folder><t:FolderClass>IPF.Note</t:FolderClass><t:DisplayName>Projects</t:DisplayName></t:Folder>
  </m:Folders>
</m:CreateFolder>
~~~

For root, use distinguished msgfolderroot. Confirm one Success/NoError response and exactly one Folder::Folder with a non-empty returned ID.

~~~
<m:CreateFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                         xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:CreateFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Folders><t:Folder><t:FolderId Id="synthetic-created-folder-id"/></t:Folder></m:Folders>
    </m:CreateFolderResponseMessage>
  </m:ResponseMessages>
</m:CreateFolderResponse>
~~~

#### Rename

~~~
<m:UpdateFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:FolderChanges><t:FolderChange><t:FolderId Id="synthetic-folder-id"/>
    <t:Updates><t:SetFolderField><t:FieldURI FieldURI="folder:DisplayName"/>
      <t:Folder><t:DisplayName>Projects</t:DisplayName></t:Folder>
    </t:SetFolderField></t:Updates>
  </t:FolderChange></m:FolderChanges>
</m:UpdateFolder>
~~~

Confirm one Success/NoError and exactly one returned folder with non-empty ID. Use the ID as authoritative. Any warning, response count mismatch, missing ID, or parse disagreement is not confirmation.

~~~
<m:UpdateFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                        xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:UpdateFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Folders><t:Folder><t:FolderId Id="synthetic-folder-id"/></t:Folder></m:Folders>
    </m:UpdateFolderResponseMessage>
  </m:ResponseMessages>
</m:UpdateFolderResponse>
~~~

#### Move

~~~
<m:MoveFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
              xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ToFolderId><t:FolderId Id="synthetic-destination-id"/></m:ToFolderId>
  <m:FolderIds><t:FolderId Id="synthetic-folder-id"/></m:FolderIds>
</m:MoveFolder>
~~~

Confirm one Success/NoError and exactly one returned folder with a non-empty ID. Full hierarchy sync establishes final parent and descendant IDs.

~~~
<m:MoveFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                      xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:MoveFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Folders><t:Folder><t:FolderId Id="synthetic-moved-folder-id"/></t:Folder></m:Folders>
    </m:MoveFolderResponseMessage>
  </m:ResponseMessages>
</m:MoveFolderResponse>
~~~

#### Delete

Before FindItem receipt preflight or DeleteFolder dispatch, inspect the complete fresh raw target subtree. Refuse if the target or any descendant is SearchFolder, an unsupported Folder variant, or has a missing/unsupported/unknown FolderClass. A DeleteFolder request is never sent for a subtree whose folder types are ambiguous.

~~~
<m:DeleteFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
                xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"
                DeleteType="MoveToDeletedItems">
  <m:FolderIds><t:FolderId Id="synthetic-folder-id"/></m:FolderIds>
</m:DeleteFolder>
~~~

Never serialize HardDelete. The typed DeleteFolderResponseMessage has no folder ID. Success/NoError confirms only the folder-level operation. A dispatched error, warning, response mismatch, or transport failure is uncertain for the subtree; do not retry.

~~~
<m:DeleteFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
  <m:ResponseMessages>
    <m:DeleteFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
    </m:DeleteFolderResponseMessage>
  </m:ResponseMessages>
</m:DeleteFolderResponse>
~~~

#### Empty direct messages

Before FindItem receipt preflight, require the fresh raw target to be Folder::Folder with the supported IPF.Note class. Refuse a SearchFolder or unsupported/unknown variant/class before enumerating items. Then, using that same fresh hierarchy, enumerate every affected item page. For the target folder use FindItem with Traversal=Shallow and Traversal=Associated, ItemShape IdOnly plus message:IsRead and message:IsReadReceiptRequested, IndexedPageItemView with a bounded page size, Beginning base point, and increasing Offset, and that folder's ParentFolderIds. Continue until IncludesLastItemInRange=Some(true). Missing paging state, repeated offset, missing ID/property, resource limit, unsupported folder class, or any item except RealItem::Message refuses before the write. An unread message is eligible only when IsReadReceiptRequested is explicitly false. True or missing returns ReadReceiptRisk.

~~~
<m:EmptyFolder xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
               xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types"
               DeleteType="MoveToDeletedItems"
               DeleteSubFolders="false">
  <m:FolderIds><t:FolderId Id="synthetic-folder-id"/></m:FolderIds>
</m:EmptyFolder>
~~~

The response has no item IDs. Only one exact Success/NoError confirms the folder-level call, not a per-item list. Any dispatched non-success or response anomaly is uncertain for the whole folder. Never retry; leave account sync required.

~~~
<m:EmptyFolderResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
  <m:ResponseMessages>
    <m:EmptyFolderResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
    </m:EmptyFolderResponseMessage>
  </m:ResponseMessages>
</m:EmptyFolderResponse>
~~~

### Outcomes and recovery

| Operation | Provider | Confirmed | Failed | Uncertain or partial | Marker/cache action |
| --- | --- | --- | --- | --- | --- |
| Create | Graph | 201 with exact folder ID/name/parent | Proven before dispatch only | Missing/mismatched body or any ambiguous post-dispatch result | No optimistic cache write; require full account sync; no replay |
| Create | EWS | One Success/NoError and one returned folder ID, with typed/raw counts agreeing | One matching Error response and raw code with no returned folder | Warning, count/parse disagreement, missing/extra response or ID, or transport loss | No optimistic cache write; require full account sync; no replay |
| Rename | Graph | 200 with exact folder body/name | Proven before dispatch only | Missing/mismatched response or ambiguous post-dispatch result | No optimistic cache write; require full account sync; no replay |
| Rename | EWS | One Success/NoError and one returned folder ID, with typed/raw counts agreeing | One matching Error response and raw code with no returned folder | Warning, count/parse disagreement, missing/extra response or ID, or transport loss | No optimistic cache write; require full account sync; no replay |
| Move | Graph | 200, non-empty returned ID, requested parent | Proven before dispatch only | Missing/mismatched response or ambiguous post-dispatch result | Returned ID is authoritative; require full account sync; no replay |
| Move | EWS | One Success/NoError and one returned folder ID, with typed/raw counts agreeing | One matching Error response and raw code with no returned folder | Warning, count/parse disagreement, missing/extra response or ID, or transport loss | Returned ID is authoritative; require full account sync; no replay |
| Delete | Graph | 204 confirms endpoint-level deletion only | Proven before dispatch only | Any other or lost response leaves folder/content status uncertain | No optimistic cache write; require full account sync; no replay |
| Delete | EWS | One exact Success/NoError confirms the folder-level operation only | Proven before dispatch only | Any dispatched error, warning, mismatch, or transport loss leaves the whole subtree uncertain | No per-message count; require full account sync; no replay |
| Empty | Graph | Each message has a matching 204 subresponse | Preflight rejection before dispatch only | 429, any other non-204 status, malformed/missing response, or lost request is uncertain for that item | Keep confirmed/uncertain counts; stop later batches; require full account sync; no replay |
| Empty | EWS | One exact Success/NoError confirms the folder-level operation only | Proven before dispatch only | Any dispatched non-success or response mismatch leaves the whole folder uncertain | No per-message count; require full account sync; no replay |

Graph confirms only the exact documented success status and required body. A Graph response that does not meet that contract is uncertain unless it is proven to precede dispatch. For EWS Create, Rename, and Move, ADR 0068 point 3 permits a definite rejection only when the typed and raw parsers agree on one matching Error response with a non-NoError code and no returned folder. The point 12 exception for folder-wide EWS Delete/Empty treats every dispatched non-success as uncertain. A successful response never proves receipt behavior. A full account sync is the only cache reconciliation path.

### EWS receipt preflight and item allowlist

The binding issue comment extends ADR 0068 point 10 to folder removal. Delete affects the target and descendants; Empty affects only direct contents and preserves children.

- Start SyncFolderHierarchy at msgfolderroot with SyncState=None. Keep all folder IDs, parents, and classes, including non-mail types; do not use the 90-day cache or ordinary MailFolder mapper as full inventory.
- Run FindItem over every affected folder with both Shallow and Associated traversals and every indexed page. Any incomplete page, unresolved folder class, malformed hierarchy, unsupported item, or resource limit refuses before dispatch.
- Each returned item must be RealItem::Message per the T0 allowlist. A meeting request, response, cancellation, meeting message, or any other type returns UnsupportedItemKind.
- Require IsRead. Read messages proceed regardless of receipt flag. An unread item proceeds only when IsReadReceiptRequested is false. True or missing returns ReadReceiptRisk before any folder write.
- Run this fresh check under the account reservation immediately before dispatch. The cache cannot establish the full affected set. Another client can change items between preflight and operation; EWS has no conditional folder-wide write tied to the inventory.
- It remains unverified that FindItem covers every object DeleteFolder or EmptyFolder can affect, especially associated items and changes during preflight. If the Exchange host reveals an omitted item class or unsafe race, these operations stay unimplementable until a safe path exists.

### User experience

- Put commands in the folder navigation context and gate each by its exact MailAction. No inert interactive-looking controls.
- Create uses a name field and parent picker. Rename begins with the current name. Move uses the fresh visible folder tree and excludes target and descendants.
- All dialogs are keyboard accessible, show focus, support Escape, restore focus to the invoking folder, disable submit while pending, and preserve user-entered names on error. No provider response text appears.
- Create/Rename/Move show progress and refresh the full account tree. If refresh fails: “The folder change was accepted, but the folder list could not be refreshed. Sync before changing folders again.”
- Delete confirmation names the folder and warns its contents/descendants may be removed from the current tree and recovery is not guaranteed. Example: “Delete ‘Projects’ and everything inside it? This may be permanent.” Buttons: Cancel and Delete folder.
- Empty confirmation names the folder and says direct messages are removed while child folders stay. Example: “Empty ‘Projects’? Its messages will be removed. Child folders will stay.” Buttons: Cancel and Empty folder.
- If fresh type preflight finds a search folder or unsupported/unknown type, do not show a destructive confirmation. Explain that the Empty target cannot be safely emptied, or that the Delete target or one of its descendants cannot be safely deleted.
- Partial or uncertain Empty says: “Some messages may have been removed. Sync before trying again.” Show confirmed progress only; no one-click retry.
- EWS receipt refusal explains that unread messages request a receipt or the server did not provide enough information. Marking a message read cannot make an unsupported item type safe.

### Reference behavior and differences

| Topic | References | Decision |
| --- | --- | --- |
| EWS create | Thunderbird uses IPF.Note and requires one returned ID (repos/thunderbird/rust/ews_xpcom/src/client/create_folder.rs:32-80). | Follow request shape; use checked ID and exact counts. |
| EWS rename | Thunderbird uses UpdateFolder and folder:DisplayName (repos/thunderbird/rust/ews_xpcom/src/client/update_folder.rs:35-68). | Follow field update; full sync follows. |
| EWS move | Thunderbird MoveFolder helper expects IDs stable (repos/thunderbird/rust/ews_xpcom/src/client/copy_move_operations/copy_move_folder.rs:119-140). | Do not assume stable IDs; returned ID is authoritative and full sync reconciles. |
| EWS erase | Thunderbird uses HardDelete and deletes children during Empty (repos/thunderbird/rust/ews_xpcom/src/client/erase_folder.rs:89-104). | Do not follow destructive settings: use MoveToDeletedItems and preserve child folders. |
| EWS hierarchy typing | ews 0.1.2 has a distinct Folder::SearchFolder variant (common.rs:430-580). Thunderbird's hierarchy sync only keeps Folder::Folder variants (repos/thunderbird/rust/ews_xpcom/src/client/sync_folder_hierarchy.rs:85-103). | Preserve the raw variant for destructive preflight. Thunderbird's lossy projection does not prove that search folders are absent or safe. |
| Graph create/rename/move/delete | Thunderbird has each v1 operation; its move helper filters missing IDs (repos/thunderbird/rust/graph_xpcom/src/client/create_folder.rs:33-53, update_folder.rs:34-50, move_folder.rs:37-82, delete_folder.rs:32-55). | Follow v1.0 request routes but demand exact confirmation and sync recovery. |
| Graph Empty | Thunderbird deletes child folders and messages (repos/thunderbird/rust/graph_xpcom/src/client/empty_folder.rs:38-79). Wino empties only MailsToDelete (repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3944-3945). | Follow the narrower direct-message scope and preserve children. |
| Search-folder behavior | Graph folder listings include mailSearchFolder; the type is virtual, and the generic Delete endpoint accepts it. EWS SearchFolder is a separate element with SearchParameters. | The clients do not establish safe physical-content semantics. Reject search-folder targets and Delete subtrees containing them before writes. |
| Folder moves in Graph | Thunderbird implements Graph MoveFolder (repos/thunderbird/rust/graph_xpcom/src/client/move_folder.rs:37-82); no Wino folder move was found. | Follow Microsoft Graph v1.0 and Thunderbird behavior. |

No code or comments are copied from reference trees. Microsoft Learn is authoritative for requests; reference clients show observed behavior only.

### Unverified statements

No live provider run confirms these. Microsoft Learn pages were read 2026-11-19.

1. Graph folder DELETE's effect on descendants/messages and whether folder or content is recoverable. The API documents 204 with no body.
2. Graph message DELETE's Deleted Items behavior and read-receipt behavior for unread messages.
3. Whether Graph list-messages plus all pages includes every item type that server deletion affects; mailFolder may contain other Outlook items.
4. Graph folder ID stability across move; always use returned IDs and full sync.
5. Whether Graph returns isRead and isReadReceiptRequested for every listed message.
6. Whether EWS SyncFolderHierarchy plus FindItem Shallow and Associated traversals enumerate every item DeleteFolder/EmptyFolder can remove.
7. Whether EWS MoveToDeletedItems behavior for DeleteFolder/EmptyFolder is consistent across supported Exchange builds and nested content.
8. Whether EWS EmptyFolder Success/NoError proves every direct message moved; response has no item IDs.
9. Whether a dispatched EWS folder-wide error can follow partial mutation; treat it as uncertain.
10. Whether another client can change tree/items during EWS preflight.
11. Provider folder-name normalization and maximum lengths.
12. Whether all six well-known aliases resolve, except an explicit absent Archive.
13. Whether Graph emits @odata.type for every derived folder in every root/child page and tenant response. Preserve any annotation received; fail closed on explicit unknown or derived types.
14. Graph permits Delete on mailSearchFolder, but the API and resource documentation do not establish whether listing/deleting its matching messages or deleting the virtual folder can affect only the virtual folder. This design rejects the operation.
15. Whether EWS SyncFolderHierarchy returns every SearchFolder node with its parent relation on all supported Exchange builds. The Learn operation example shows a full initial hierarchy but does not settle search-folder coverage.

### Live checks

Record only date, provider/build, operation result, and receipt result. Never record IDs, addresses, mail content, or tokens.

Graph tenant:
1. Create at root/child; check ID/name/parent and full sync.
2. Rename/move; record ID changes, descendant identities, and cache convergence.
3. Verify client rejects self/descendant moves before dispatch.
4. Verify all six aliases and ensure well-known folders cannot be renamed/moved/deleted; Empty is allowed with confirmation for a non-Deleted well-known folder and refused for Deleted Items (#501). Unresolved kinds disable the relevant actions.
5. Verify full raw root/child inventory returns a synthetic mailSearchFolder annotation and preserves it through preflight. An Empty target or a Delete subtree containing that type must refuse before message enumeration or any Graph message DELETE request.
6. Delete a synthetic ordinary folder with messages and child folders; record exact remaining objects and recovery behavior.
7. Empty ordinary folders with 0, 1, >20 messages and child folders; check direct-only scope, subresponse counts, batch stopping, Deleted Items, and sync.
8. Check receipt behavior for an unread message requesting one; until confirmed, the conservative Graph Empty preflight refuses it.
9. Interrupt after dispatch; confirm no replay and full account sync convergence.
10. Record accepted display-name characters, normalization, and length.

Exchange host:
1. Record numeric build; verify unknown/older versions keep each action unavailable and enabled actions use expected schema.
2. Create at root/child; verify returned ID and hierarchy sync.
3. Rename/move; record returned IDs and final parent/descendant relationships.
4. Resolve Inbox, Sent, Drafts, Deleted, Junk, Archive; test absent Archive and unresolved results.
5. Confirm well-known folders cannot be renamed, moved, or deleted and self/descendant moves are refused before SOAP dispatch. Empty is allowed with confirmation for Inbox or another non-Deleted well-known folder and refused for Deleted Items (#501).
6. Verify SyncFolderHierarchy exposes SearchFolder variants and their parent relations. Confirm Empty refuses a SearchFolder target and Delete refuses a subtree containing one before FindItem, EmptyFolder, or DeleteFolder.
7. Verify IsRead and IsReadReceiptRequested on unread/read messages; requested/unknown unread messages send no destructive request.
8. Verify meeting request/response/cancellation, other item types, and associated items refuse before Delete/Empty.
9. Empty ordinary mail-folder direct messages; verify DeleteSubFolders=false, child folders stay, intended messages move, and no receipt is sent.
10. Delete a nested ordinary mail folder; record affected content, Deleted Items behavior, and recovery.
11. Exercise success, error, warning, malformed/multiple response, transport-loss, and partial outcomes; confirm uncertain outcomes are not replayed and require full sync.
12. Change an unread message/tree from another client during preflight; record whether unchecked content can be affected.
13. Verify full sync removes old IDs, refreshes tree, reimports within the 90-day scope, and leaves no orphan rows.

### Sources

Microsoft Learn links read 2026-11-19:

- Graph root Create: https://learn.microsoft.com/en-us/graph/api/user-post-mailfolders?view=graph-rest-1.0
- Graph child Create: https://learn.microsoft.com/en-us/graph/api/mailfolder-post-childfolders?view=graph-rest-1.0
- Graph Rename: https://learn.microsoft.com/en-us/graph/api/mailfolder-update?view=graph-rest-1.0
- Graph Move folder: https://learn.microsoft.com/en-us/graph/api/mailfolder-move?view=graph-rest-1.0
- Graph Delete folder: https://learn.microsoft.com/en-us/graph/api/mailfolder-delete?view=graph-rest-1.0
- Graph root folder listing and hidden folders: https://learn.microsoft.com/en-us/graph/api/user-list-mailfolders?view=graph-rest-1.0
- Graph child folder list / hidden folders: https://learn.microsoft.com/en-us/graph/api/mailfolder-list-childfolders?view=graph-rest-1.0
- Graph mailSearchFolder type and virtual/search semantics: https://learn.microsoft.com/en-us/graph/api/resources/mailsearchfolder?view=graph-rest-1.0
- Graph Delete mailFolder (including mailSearchFolder): https://learn.microsoft.com/en-us/graph/api/mailfolder-delete?view=graph-rest-1.0
- Graph list messages: https://learn.microsoft.com/en-us/graph/api/mailfolder-list-messages?view=graph-rest-1.0
- Graph Delete message: https://learn.microsoft.com/en-us/graph/api/message-delete?view=graph-rest-1.0
- Graph JSON batch (20 request max and per-request response correlation): https://learn.microsoft.com/en-us/graph/json-batching
- Graph throttling in JSON batches (Microsoft says 429 subrequests fail and includes Retry-After; it does not establish that no server-side effect occurred, so this design classifies 429 as uncertain): https://learn.microsoft.com/en-us/graph/throttling
- Graph paging: https://learn.microsoft.com/en-us/graph/paging
- Graph mailFolder and message types: https://learn.microsoft.com/en-us/graph/api/resources/mailfolder?view=graph-rest-1.0 and https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0
- EWS CreateFolder: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/createfolder-operation
- EWS UpdateFolder: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/updatefolder-operation
- EWS MoveFolder: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/movefolder-operation
- EWS DeleteFolder/DeleteType: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/deletefolder
- EWS EmptyFolder: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/emptyfolder-operation
- EWS SearchFolder and SearchParameters: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/searchfolder
- EWS FolderClass parent variants: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/folderclass
- EWS SyncFolderHierarchy: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/syncfolderhierarchy
- EWS SyncFolderHierarchy operation and paged response fields: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/syncfolderhierarchy-operation
- EWS FindItem/indexed paging: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/finditem-operation and https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/indexedpageitemview
- EWS item shape and FieldURI: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/itemshape and https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/fielduri
- EWS IsRead and receipt behavior: https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isread and https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/isreadreceiptrequested

## Part 2. Pull request plan

The non-destructive implementation plan uses three MailAction capabilities: CreateFolder, RenameFolder, and MoveFolder. Each provider keeps each capability off until that operation's final unit. DeleteFolder and EmptyFolder variants and request and result types enter in D-F1 after owner acceptance. All tests use synthetic fixtures and assert exact requests, provider-call counts, results, and cache state per ADR 0061.

| Unit | Scope | Capability |
| --- | --- | --- |
| F1 | Non-destructive domain requests/results, application ports/workflows, account recovery and cache-convergence tests; no provider write. | All three off. |
| G-C1 | Graph Create v1.0 implementation and synthetic response tests. | Create off. |
| G-C2 | Native Create command, headless tests, final Graph Create unit. | Enable CreateFolder only. |
| E-C1 | EWS CreateFolder, build gate, response checks, synthetic fixtures. | Create off. |
| E-C2 | Native command and capability/build tests, final EWS Create unit. | Enable CreateFolder only at/above 15.0.847.32. |
| G-R1 / G-R2 | Graph PATCH implementation, then native rename and final capability enablement. | Rename off until G-R2. |
| E-R1 / E-R2 | EWS UpdateFolder implementation, then native rename and final enablement. | Rename off until E-R2. |
| G-M1 / G-M2 | Graph MoveFolder with fresh tree/cycle tests, then picker and final enablement. | Move off until G-M2. |
| E-M1 / E-M2 | EWS MoveFolder with fresh identities/returned ID tests, then picker and final enablement. | Move off until E-M2; EWS version gate applies. |

### Future destructive units

These units are a plan only. None may start until the owner explicitly accepts destructive implementation after this design merges. Each provider action stays absent from capabilities and UI until its own final enablement unit.

| Unit | Scope | Status | Capability |
| --- | --- | --- | --- |
| D-F1 | After owner acceptance, add DeleteFolder and EmptyFolder MailAction variants, FolderDeleteRequest and FolderEmptyRequest, and destructive result types including PartialNeedsSync { confirmed, total }. Add provider type-classification results (provider-specific raw variants stay in adapters), sync recovery, and workflow tests. Do not call a destructive provider method in this unit. | Not started; owner acceptance required. | Both provider capabilities remain absent. |
| G-D1 | Graph Delete v1.0 adapter and workflow: fresh raw type inventory, target/subtree guards, request/outcome validation, sync recovery, and synthetic tests. | Not started; owner acceptance required. | Graph MailAction::DeleteFolder remains absent. |
| G-E1 | Graph Empty v1.0 adapter and workflow: direct message inventory, search-folder target guard, batch correlation/partial outcomes, sync recovery, and synthetic tests. | Not started; owner acceptance required. | Graph MailAction::EmptyFolder remains absent. |
| E-D1 | EWS DeleteFolder adapter and workflow: raw hierarchy variants/classes, search-folder subtree guard, full affected-item receipt preflight, response checks, sync recovery, and synthetic tests. | Not started; owner acceptance required. | EWS MailAction::DeleteFolder remains absent. |
| E-E1 | EWS EmptyFolder adapter and workflow: raw target type guard, direct-item receipt preflight, child preservation, response checks, sync recovery, and synthetic tests. | Not started; owner acceptance required. | EWS MailAction::EmptyFolder remains absent. |
| D-UI1 | Native GPUI confirmation and outcome states for Delete and Empty, with keyboard access, focus restoration, loading, unavailable-type reasons, and no action exposed while capabilities are absent. | Not started; owner acceptance required. | All DeleteFolder and EmptyFolder actions remain absent. |
| G-D2 | Final Graph Delete enablement and capability tests. This is the last Graph Delete unit and adds MailAction::DeleteFolder for Graph only after G-D1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable Graph DeleteFolder only; EWS DeleteFolder and both EmptyFolder actions remain absent. |
| G-E2 | Final Graph Empty enablement and capability tests. This is the last Graph Empty unit and adds MailAction::EmptyFolder for Graph only after G-E1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable Graph EmptyFolder only; EWS EmptyFolder and both DeleteFolder actions remain absent. |
| E-D2 | Final EWS Delete enablement and capability/build tests. This is the last EWS Delete unit and adds MailAction::DeleteFolder for EWS only after E-D1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable EWS DeleteFolder only at or above 15.0.847.32; Graph DeleteFolder and both EmptyFolder actions remain absent. |
| E-E2 | Final EWS Empty enablement and capability/build tests. This is the last EWS Empty unit and adds MailAction::EmptyFolder for EWS only after E-E1, D-UI1, and required tests pass. | Not started; owner acceptance required. | Enable EWS EmptyFolder only at or above 15.0.847.32; Graph EmptyFolder and both DeleteFolder actions remain absent. |

### Required tests and mutations

Tests live beside workflow/provider behavior and observe outputs, exact synthetic bytes, provider call counts, capability sets, and cache state after sync.

- Create: root/child request shapes; exactly one valid ID; malformed/empty/wrong-parent response uncertain; unsupported capability and old/unknown EWS build cause zero writes; full sync shows created folder.
- Rename: only displayName changes; protected folder refuses; wrong response is uncertain; sync converges.
- Move: cross-account/invisible/self/descendant destinations refuse; all six identities remain protected with unresolved cached kinds; server-returned ID is used; cache cascades old IDs and sync reimports new content; uncertain result blocks writes.
- Delete: confirmation required; subtree + all pages inventoried; unsafe or incomplete preflight sends zero writes; EWS non-Message and unread receipt risk refuse; folder-level response requires sync.
- Empty well-known scope: synthetic workflow test allows Empty on a non-Deleted well-known folder only after confirmation, and rejects Deleted Items with zero provider writes as #501 scope.
- Empty: direct messages only, children stay; Graph response ID correlation, counts and stop-on-partial behavior; EWS preflight covers direct items and never sends HardDelete or DeleteSubFolders=true.
- Search-folder refusal: synthetic Graph root/child responses preserve mailSearchFolder @odata.type, and EWS fixtures preserve Folder::SearchFolder. Empty rejects a search-folder target; Delete rejects a target or any descendant search folder; both providers reject unknown/unsupported derived types or classes. Assert exactly zero calls to the destructive provider operation and zero Graph folder/message DELETE, EWS DeleteFolder, or EWS EmptyFolder requests. Read-only hierarchy inventory calls needed to classify the folder are allowed. Empty target refusals also happen before message/FindItem enumeration.
- Each mutation must fail its test: remove either provider's search-folder/type guard; drop Graph @odata.type during parsing or treat unknown derived types as base mailFolder; map EWS hierarchy variants to MailFolder before preflight; accept EWS SearchFolder or an unknown FolderClass; remove per-action capability check; treat unresolved kind as ordinary; remove cycle validation; trust cached hierarchy; treat missing EWS receipt flag as false; allow MeetingRequest; skip continuation page; change DeleteType to HardDelete; set DeleteSubFolders=true; treat Graph batch 200 as all-success; continue batches after a failed subresponse; drop the account-sync guard before convergence.

### Progress

- [x] Research issue, current code, pinned EWS types, references, and Microsoft Learn.
- [x] Create/rename/move design complete; destructive design complete but implementation blocked on explicit owner acceptance.
- [x] No implementation or capability enablement in this design PR.

## ADR 0068 amendment

The dated 2026-11-19 amendment in ADR 0068 extends point 10 to folder Delete/Empty and defines the point 12 rule for folder-wide responses.
