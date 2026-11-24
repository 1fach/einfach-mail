# Reply all and forward

- Issue: [#494](https://github.com/1fach/einfach-mail/issues/494)
- Status: G3 implementation complete; local gate passed; review pending
- Date: 2026-11-24

## Progress

- [x] G1 domain, application workflow, and encrypted recovery marker merged in PR #620.
- [x] G2 Graph v1.0 create, verified Text-source read, and one-shot draft-send paths implemented with synthetic request, workflow, and mutation coverage. ReplyAll and Forward capabilities remain off; no live Microsoft 365 tenant or Exchange host ran these flows.
- [x] G3 native compose and recovery UI, with capabilities still off. Ten named headless UI tests cover capability-gated commands, Forward address validation, keyboard/focus paths, safe recovery states, input retention, and restart marker presentation. Each design mutation failed its named test or lint and was restored. The Linux local gate and standalone depgraph check passed; `cargo audit --deny yanked` reported 19 allowed warnings. No live Microsoft 365 tenant or Exchange host ran these flows.
- [ ] G4 separately enable ReplyAll and Forward after final synthetic coverage and the required live Graph checks.

## Part 1. Design

### Decisions

1. Add separate `ReplyAll` and `Forward` operations and `MailAction` capabilities. Keep the existing `Reply` action and its single Graph `POST /me/messages/{id}/reply` unchanged. The new Graph operations create a draft and then send that draft because Microsoft documents both `createReplyAll` and `createForward` as draft-creation operations.
2. Use Microsoft Graph v1.0 only. For each new operation, create one draft, require one valid `201 Created` response containing a usable draft ID, and persist that ID in the `DraftReady` phase. Then use one `POST /me/messages/{draft-id}/send` with no body bytes and the required `Content-Length: 0` header. Microsoft Learn marks that header as required for draft send ([Send message](https://learn.microsoft.com/en-us/graph/api/message-send?view=graph-rest-1.0), read 2026-11-23). Accept only `202 Accepted` with an empty response body as send acceptance. A 202 means Graph accepted the request for processing; it does not confirm delivery.
3. Persist a body-free operation marker before either POST. The marker records the operation target, immutable source context, phase, and draft ID when known. Never replay a dispatched create or send request. A lost create response has no recoverable draft ID; a lost send response keeps the known draft ID. Both cases require manual mailbox reconciliation.
4. Keep reply-all recipients server-selected from the source message. Let Graph create the draft with its source-aware recipient set. Forward recipients are user-entered bare addresses, parsed into `MailRecipient` values at the compose boundary. Do not copy cached display names into address fields.
5. ADR 0017's plain-text rule applies to every outgoing ReplyAll and Forward body. ReplyAll sends the user's text as `message.body` with `contentType: "text"`. Before Forward creation, read the source with `Prefer: outlook.body-content-type="text"`; require `Preference-Applied` to confirm the preference, the exact source ID, and `body.contentType == "text"`. If any check fails, do not create or send. Compose the complete forward as plain text from the user's note, source header fields, and returned source body text, then supply it as `message.body` with `contentType: "text"` and validated `message.toRecipients` to `createForward`. Do not send `comment` or pass through HTML. The API documents that JSON `createForward` accepts `message.body` and that the draft can be updated later; this design sends the complete body in the create request to avoid another write. Attachment retention when JSON `message.body` is supplied remains unverified; make no attachment-preservation claim until the post-merge tenant check. After G4 enables Forward and the implementation merges, verify the sent body is Text and source attachments are preserved; if either check fails, disable Forward in a fix PR and revise the design. After sync, ordinary message reading continues through its existing sanitizer and native renderer.
6. Request delegated `Mail.ReadWrite` for draft creation and delegated `Mail.Send` for sending. Use the existing same-account permission renewal flow. Consent never submits or retries a draft. Keep each new capability off until its final Graph implementation unit.
7. Keep all EWS mail-write capabilities off. The future EWS shape follows the #494 issue's MIME `Message` in `CreateItem`, as in Thunderbird's MIME transport. Before composing, the provider performs a fresh `GetItem` with `IncludeMimeContent=true` in the same authenticated and version-gated request sequence as the later `CreateItem`. It validates the exact source identity and response, parses MIME transiently inside the provider, and uses T8's ReplyAll recipient expansion or inline Forward policy. It builds a plain-text forwarded body and includes all source attachment/resource parts within the explicit T8 limits; any missing, invalid, or over-limit source component blocks before `CreateItem`. No raw MIME, EWS XML, or ChangeKey crosses the provider boundary or enters the cache. The #493 design owns disposition and shared marker/recovery. This design selects no disposition, adds no EWS code unit, and enables no EWS `Send`, `Reply`, `ReplyAll`, or `Forward` capability.

This PR adds a dated ADR 0018 amendment for ReplyAll and Forward. The amendment supersedes only the old exclusion of those two actions. The existing `Reply` action still uses one `/reply` request and its accepted marker behavior.

### Project skill requirements

| Work | Skill(s) to apply | Notes |
| --- | --- | --- |
| Rust code, error types, async, Cargo.toml, rustdoc | `.agents/skills/rust-best-practices/SKILL.md` plus relevant references | This PR adds no Rust source; use it for proposed types and future implementation boundaries where relevant. |
| Tests | `rust-best-practices` testing rules and ADR 0061 | Specify observable behavior tests and their correct placement for planned units; no tests are added in this docs-only PR. |
| Comments/Rustdoc | `.agents/skills/rust-comments-rules/SKILL.md` | No Rust comment or Rustdoc change is in scope. |
| Before non-trivial production code commits | `.agents/skills/clean-code-guard/SKILL.md` plus `references/review-checklist.md`, `naming-and-functions.md`, `dry-kiss-yagni.md`, `solid.md`, `ai-failure-modes.md` | No production code is in scope. The future unit plan should preserve this gate. |
| Reviewing a PR | `.agents/skills/rust-review/SKILL.md`, plus clean-code-guard and rust-comments-rules | Reviewer reads the full skills. The design author should record any design-level findings. |
| Any GPUI view/component/focus/keyboard/lifecycle change | `.agents/skills/gpui-kit/SKILL.md` and `references/coding-guides.md`, `conventions.md` | The design proposes future native controls, so read and follow the relevant UI guidance. |
| Any visible UI change | `.agents/skills/gpui-kit-design-guides/SKILL.md` in full | The design must specify only truthful, keyboard-accessible states and no inert controls. |

The design follows these additional project skills: `architect` for ownership and request flow; `how` for tracing the existing reply and pending-marker path; `why` for preserving ADR 0018's one-request reply decision; `blast-radius` for the application, provider, persistence, capability, and UI impact; `technical-writing` for the design format; and `unslop` for the final prose pass. The design proposes no new crate or general-purpose abstraction. The future units retain the production code review gate.

### Data shapes and ownership

The application accepts a command with the cached source identity and, for forwarding, validated recipients. The EWS provider must not depend on cached source headers or attachments: the current cache stores neither. It receives source IDs and validated compose input, reads the source MIME itself for the future EWS path, and keeps MIME processing private to that provider. The proposed additions follow the existing `MailReplySource`, `MailReplyDraft`, `PendingMailSend`, and `MailSendTarget` types. They stay independent of Graph JSON, EWS XML, SQL rows, and GPUI:

```rust
MailReplyAllDraft {
    source: MailReplySource,
    body: PlainTextBody,
}

MailForwardDraft {
    source: MailReplySource,
    recipients: Vec<MailRecipient>,
    note: PlainTextBody,
}

enum MailSendTarget {
    NewMessage { recipient: MailRecipient, subject: MailSubject },
    Reply { source: MailReplySource, subject: Option<Box<str>> },
    ReplyAll { source: MailReplySource, subject: Option<Box<str>> },
    Forward {
        source: MailReplySource,
        recipients: Vec<MailRecipient>,
        subject: Option<Box<str>>,
    },
}

enum MailSendPhase {
    SingleRequestMayHaveDispatched,
    CreateMayHaveDispatched,
    DraftReady { draft_id: MessageId },
    SendMayHaveDispatched { draft_id: MessageId },
}
```

These names describe the contract, not finalized Rust signatures. Add a phase to `PendingMailSend` and extend `MailSendTarget`; preserve the existing private fields and constructors where they still fit. Keep the persisted marker body-free. Existing Send and Reply rows migrate to `SingleRequestMayHaveDispatched` without changing their meaning or provider route. New marker variants store the source folder and source message IDs at staging time. A Forward marker also stores its validated recipients and optional source subject in the encrypted cache. The source text snapshot and composed forward body are transient values: the Graph provider validates the source response into a typed plain-text value, then the application adds the note and available source fields. Neither body is logged, debugged, cached, or persisted in the marker. A move does not rewrite the staged source IDs. Graph requests use the provider's immutable message identity. The EWS provider treats the staged message ID as opaque and requires GetItem to return that exact ID; it does not pass the ChangeKey across the provider boundary.

| Layer | Owns |
| --- | --- |
| `crates/domain` | Separate `ReplyAll` and `Forward` actions, account-scoped source references, validated `MailRecipient` values, plain-text compose values, operation target, phase, and user-visible outcome categories. It knows no provider wire format or storage row. |
| `crates/application` | Source-cache and account checks, capability refusal before provider calls, the account-wide operation reservation, durable marker transitions, sequencing, no-replay policy, and restart resolution. |
| `crates/providers/microsoft-graph` | Graph v1.0 request paths and JSON, immutable source IDs, the Forward source GET and `Preference-Applied`/Text validation, exact status and body validation, draft ID validation, and separation of definitive rejection from uncertain transport outcomes. It makes no write retry. |
| `crates/persistence` | Encrypted, account-scoped, body-free marker migration and atomic phase/ID updates. It does not persist compose text or tokens. |
| `apps/desktop` | Native Reply all and Forward entry points, plain-text compose state, address parsing feedback, same-account permission disclosure, keyboard and focus behavior, and honest pending/recovery messages. Views call application workflows only. |
| EWS provider | Future EWS ReplyAll/Forward provider work reads source MIME with EWS `GetItem` and composes MIME internally before one `CreateItem`. The raw source MIME, parsed headers/parts, ChangeKey, outgoing MIME, and SOAP remain inside the provider. This provider flow stays disabled pending #493 and host verification. |

The Graph UI does not display cached headers as Graph's final reply-all recipient list. It labels the action `Reply all` and lets Graph choose the recipients. The user enters text and chooses Send. The workflow passes that text in the create request, then sends the returned draft ID. This design does not add a draft editor or a separate open-draft workflow. For Forward, the Graph provider checks that the source response is Text, and the application composes a complete plain-text forward body from that text and the available source fields. The create request supplies that body explicitly; HTML responses are rejected before marker staging or writes. The composer treats the verified text as plain text and does not render it as HTML. After sync, the existing message reader continues through its current sanitization and rendering path (`crates/application/src/mail/email_html.rs:98-109,200-223`; `apps/desktop/src/features/mail/body.rs:21-33,95-138`). Future EWS ReplyAll follows the same user-facing pattern and does not promise an expanded To/Cc preview. The provider reads headers immediately before composing, applies T8's validated recipient rules internally, omits source Bcc, and blocks if a required address is invalid or no recipient remains after removing the connected account's identities.

### Microsoft Graph v1.0 request and response

Use the signed-in user's endpoints and the existing immutable-ID request transport. Do not use `/beta`.

#### Reply all

1. `POST /v1.0/me/messages/{source-id}/createReplyAll` with JSON containing the user's text in `message.body` and `contentType: "text"`.
2. Require one `201 Created` response with one parsed `message` resource and a non-empty draft `id`. Persist `DraftReady { draft_id }` before the send call. Treat an absent ID, wrong status, or malformed response as an uncertain create result.
3. `POST /v1.0/me/messages/{draft-id}/send` with zero request-body bytes and the required `Content-Length: 0` header.
4. Accept only `202 Accepted` with an empty body. Do not infer delivery.

The request shape is:

```http
POST /v1.0/me/messages/synthetic-message-id/createReplyAll
Content-Type: application/json

{"message":{"body":{"contentType":"text","content":"<plain text from compose>"}}}
```

Graph selects reply-all recipients from the source message. Do not synthesize `toRecipients` or `ccRecipients` from the cache. The request does not accept a caller-selected reply-all recipient list. The message resource's `replyTo` and recipient semantics remain server-owned.

#### Forward

1. Before staging a write marker, read `GET /v1.0/me/messages/{source-id}?$select=id,from,toRecipients,ccRecipients,subject,sentDateTime,body` using the existing immutable-ID preference plus `Prefer: outlook.body-content-type="text"`. Require `200 OK`, an exact case-sensitive source `id`, a `Preference-Applied` response header confirming `outlook.body-content-type="text"`, and a `body` with `contentType == "text"` and string `content`. The source-read response fields and body remain transient. A missing/mismatched preference, HTML or missing body, wrong ID, malformed response, or failed GET ends the operation with zero create/send requests. The GET is a read and may use the existing read transport behavior.
2. The application composes one complete plain-text body from the user's note, a plain-text forwarded-header block using available `from`, `sentDateTime`, `toRecipients`, `ccRecipients`, and `subject` fields, and the returned source body text. It omits Bcc. Only the source body and note are required content; absent optional header fields are omitted. Build the header lines from the structured Graph fields, never raw header strings. Replace CR, LF, and control characters in every name, address, date, or subject value with spaces, collapse whitespace, trim, and emit one physical line per field. Keep the note and source body after a fixed blank-line separator. The body is untrusted plain text and is never parsed or rendered as HTML.
3. Persist `CreateMayHaveDispatched`, then issue one `POST /v1.0/me/messages/{source-id}/createForward` with `message.body.contentType: "text"`, the complete composed content, and validated recipients in `message.toRecipients`. Do not include `comment`. Microsoft Learn documents `message.body` as an alternative to `comment` and says the created draft can be updated; this design does not add a PATCH.
4. Require one `201 Created` response with one parsed `message` resource and a non-empty draft `id`. If the response is missing or malformed such that the ID cannot be read, keep `CreateMayHaveDispatched` and treat creation as uncertain. After the ID is read, persist `DraftReady { draft_id }` before the send request.
5. `POST /v1.0/me/messages/{draft-id}/send` with zero request-body bytes and the required `Content-Length: 0` header. Accept only `202 Accepted` with an empty body. Do not infer delivery.

The request shape is:

```http
GET /v1.0/me/messages/synthetic-message-id?$select=id,from,toRecipients,ccRecipients,subject,sentDateTime,body
Prefer: IdType="ImmutableId", outlook.body-content-type="text"

HTTP/1.1 200 OK
Preference-Applied: outlook.body-content-type="text"
Content-Type: application/json

{"id":"synthetic-message-id","from":{"emailAddress":{"name":"Example Sender","address":"sender@example.test"}},"toRecipients":[{"emailAddress":{"name":"Example Recipient","address":"recipient@example.test"}}],"ccRecipients":[],"subject":"Example subject","sentDateTime":"2026-11-23T10:00:00Z","body":{"contentType":"text","content":"<source body as text>"}}
```

After the source response passes validation and the body is composed, the create request is:

```http
POST /v1.0/me/messages/synthetic-message-id/createForward
Content-Type: application/json

{"message":{"body":{"contentType":"text","content":"<complete plain-text forward>"},"toRecipients":[{"emailAddress":{"address":"recipient@example.test"}}]}}
```

The app validates each forward recipient at the UI boundary with the existing `MailRecipient` parser. Domain workflows receive only validated recipients. Cache display text is never treated as an address. The Graph API requires either top-level `toRecipients` or `message.toRecipients`, and this design uses the latter once. Do not put subject text, body text, recipient addresses, IDs, or response bodies in logs or test fixtures. The body-free marker stores neither the note nor the fetched source text.

Microsoft Learn specifies that the GET preference is acknowledged with `Preference-Applied`; the response's `body.contentType` is also checked so an ignored preference or HTML response cannot reach either write. The API page documents `message.body` and recipient fields for creating the draft, but does not guarantee that JSON-body creation preserves attachments. Do not claim attachment retention. After sync, the ordinary message reader continues to apply its current sanitization and rendering behavior.

#### Request ownership and permissions

`createReplyAll` and `createForward` require delegated `Mail.ReadWrite` to create a message draft. Sending the draft requires delegated `Mail.Send`. Request only delegated user permissions through the existing same-account incremental consent flow. Never request tenant-wide application permissions. Consent or token renewal must not automatically continue into either write; the user returns to the compose action and explicitly submits again.

### EWS request and response

EWS remains design-only. The later MIME request uses one `CreateItem` with one `Message` and a base64 `MimeContent` value. The #493 design (T9) selects one disposition; T8 leaves that choice unresolved.

The operation-specific recipient and content rules belong to T8. The current cache contains no source recipient headers or attachment model, so the application stages the #493 body-free operation marker and passes only immutable source IDs and validated compose input. For both EWS operations, use only `AccountProfile.mailbox().address()` as the connected SMTP `From` value, parsed as a strict bare `MailRecipient`; do not infer it from `display_name`, `user_principal_name`, source headers, or cached display text. `user_principal_name` is a separate sign-in value, not an SMTP alias. If the mailbox is absent or invalid, stop before `CreateItem`. ReplyAll also uses that validated mailbox as its only connected-account address to remove from recipients. Neither operation requests a read or delivery receipt: add no receipt-request MIME header or property, omit EWS `IsDeliveryReceiptRequested`, and never set it to `true`, following [ADR 0068 point 10](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md#2-the-write-safety-contract). Inside one authenticated `EwsRequestSequence`, the future EWS provider first performs a fresh `GetItem` for the exact source ID with `IncludeMimeContent=true`; it then validates the response, parses the MIME transiently, applies T8's per-operation rules, and creates one outgoing MIME message. The authenticated session's `ExchangeProductVersion` gate must pass before GetItem and CreateItem; response `ServerVersionInfo` and `RequestServerVersion` are not version evidence. Raw MIME, parsed message data, EWS XML, and ChangeKey remain inside the provider and are never cached or exposed through domain/application APIs. `CreateItem` does not identify the source item, so its MIME must contain the intended recipients, source content, and thread headers. `MessageDisposition`, the send result interpretation, and shared marker/recovery behavior follow #493; a definite source-read or preflight failure clears the staged marker and causes zero `CreateItem` calls. The exact client-side MIME policy is:

| Action | MIME fields and content required by the intended user action | Deferred to #493 and host verification |
| --- | --- | --- |
| ReplyAll | The provider parses fresh source MIME. It takes the connected SMTP identity only from `AccountProfile.mailbox().address()`, parses it as a strict bare `MailRecipient`, and uses that validated value as MIME `From` and the sole own-address value to remove. It does not substitute the profile display name, `user_principal_name`, or source/cache headers; UPN is a separate sign-in value, not an SMTP alias. A missing mailbox or invalid address blocks before `CreateItem`. If `Mail-Followup-To` is present, parse it strictly and use it as the complete `To` set; do not append source `To` or `Cc`, and leave `Cc` empty because the app has no automatic-Cc policy. Otherwise use parsed `Reply-To`, or parsed `From` when `Reply-To` is absent, followed by parsed source `To`; use source `Cc` for `Cc`. This follows Thunderbird’s MFT branch (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2330-2382). Remove the validated connected mailbox address and case-insensitive duplicates, preserving first occurrence in To-before-Cc order. Do not copy source `Bcc`. Set a `Re:` subject, `In-Reply-To` to the source Message-ID, `References` to its existing chain plus source Message-ID, and a `text/plain; charset=utf-8` body containing only the user's reply text. A malformed present header, invalid/missing considered address, missing Message-ID, or empty final To/Cc blocks before `CreateItem`. | Whether Exchange uses these MIME headers to associate the item with the source or update replied state. The #493 design settles disposition and shared marker/recovery behavior; a host check validates EWS behavior. |
| Forward | Use validated user-entered addresses in `To`, `Fwd:` subject, and `References` containing only the source Message-ID, following Thunderbird's inline-forward reference rule. Compose a `text/plain` MIME body from the user's note, a forwarded-header block whose `From` is the validated `AccountProfile.mailbox().address()` (`Date`, `To`, `Cc`, `Subject`; never Bcc), and the converted source body. Prefer a `text/plain` body alternative; when absent, sanitize an HTML body with Ammonia and convert it with `html2text`. Preserve every non-body leaf identified as an attachment, filename-bearing part, or Content-ID resource as a separate MIME attachment, including inline resources; unselected alternatives are not attachments. Use a sanitized filename or a generated `attachment-N` name and a validated MIME type or `application/octet-stream` fallback. Do not fetch remote resources or include a `.eml` wrapper. If parsing cannot classify all leaves, any selected body or attachment cannot be fully decoded, or any part is invalid or exceeds the T8 caps below, stop before `CreateItem` and explain that the forward is incomplete. Never silently omit a part. | The EWS host's acceptance of the complete MIME, its source threading behavior, and source forwarded-state behavior. The #493 design settles disposition and shared marker/recovery behavior; host checks validate the server-specific result. |

ReplyAll recipient expansion is a provider-side T8 rule, not a claim about Exchange's own recipient selection. Following Thunderbird’s `Mail-Followup-To` branch (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2330-2382), a present `Mail-Followup-To` is the complete `To` set: do not append source `To` or `Cc`, and leave `Cc` empty because this app has no automatic-Cc policy. Otherwise `Reply-To` wins over `From`, source `To` is appended to `To`, and source `Cc` remains `Cc`. Remove the validated `AccountProfile.mailbox().address()` and case-insensitive duplicates across the resulting lists, keeping the first occurrence in To-before-Cc order. Do not copy source `Bcc`. The source headers are untrusted boundary data: parse them into validated address values, and never use display text as an address. Validate the profile mailbox address separately as a strict bare `MailRecipient`; do not derive it from the profile display name, UPN, or source headers. A present but empty or malformed `Mail-Followup-To`/`Reply-To`, an invalid or missing address in a considered entry, a missing or invalid profile mailbox SMTP identity, a missing source Message-ID, or an empty final recipient set blocks before `CreateItem`; do not fall back around a malformed present header. The UI does not promise an expanded To/Cc preview, matching Graph ReplyAll's source-selected recipient UX.

Forward is inline: user note first, then a text-only forwarded-header block and the converted original body. It does not attach the whole source as `.eml`. The body converter chooses a valid `text/plain` alternative; an HTML-only body passes through Ammonia and a bounded `html2text` conversion that reports overflow. Do not use the reader's display fallback, which truncates oversized output. Preserve every attachment and inline resource separately as untrusted bytes; do not load remote images or body resources. These proposed T8 safety limits apply to both EWS ReplyAll and Forward: source MIME at most 5 MiB decoded; at most 64 MIME leaves and nesting depth 16; user-authored reply/note at most 32 KiB UTF-8; final serialized MIME at most 700 KiB. Forward additionally limits converted source body to 32 KiB, the forwarded header block to 8 KiB, and attachments/resources to 32 parts and 256 KiB aggregate decoded bytes. A larger source, text body, attachment, malformed/ambiguous part, unsupported charset, or conversion that would truncate fails before `CreateItem`; no partial forward is sent. These are proposed T8 limits, not current cache or transport policy. EWS transport separately caps the serialized SOAP response at 8 MiB and serialized SOAP request at 1 MiB (`crates/providers/exchange-ews/src/transport.rs:26-27,362,378`). The 5 MiB decoded MIME cap limits the base64 field to 6,990,508 bytes before decode; the full SOAP response must still fit under 8 MiB. A 700 KiB outgoing MIME becomes at most 955,736 base64 bytes, leaving 92,840 bytes under the 1 MiB request cap for SOAP; serialize and preflight the complete request before dispatch. Bound user text, MIME structure, and decoded parts before allocation. The parser must support pre-allocation depth/part limits; `mailparse` 0.18.0 does not expose those limits, so it is an unselected candidate until a suitable maintained parser is established (`docs/project/dependency-review.md:200,243-249,453-458`). `mail-parser` 1.0.1 remains above the workspace MSRV. No custom MIME or RFC 5322 parser is approved.

Thunderbird's pinned profile defaults `mail.forward_message_mode` to inline with attachments (`repos/thunderbird/mail/app/profile/all-thunderbird.js:440-441`), and its service maps mode 2 to `ForwardInline` (`repos/thunderbird/mailnews/compose/src/nsMsgComposeService.cpp:920-925`). Its inline-forward path installs the source content and marks embedded objects not to send (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:585-639`), then sets only the original Message-ID in `References` and prefixes the subject (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:1595-1641`). Its ReplyAll branch uses `Mail-Followup-To` as the complete To set without appending original To/Cc; otherwise it composes To/Cc from `Reply-To`/From and original recipients, appends the source Message-ID to `References`, and removes duplicates and own addresses (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2330-2382,2421-2423,2431-2479). Thunderbird also selects among multiple account identities and has special self-reply logic (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2209-2299`), and it can retain configured automatic Cc (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2381-2382,2458-2478`). T8 deliberately uses only the one configured `AccountProfile.mailbox()` identity, removes it from the recipients, has no automatic-Cc behavior, and fails closed before `CreateItem` if no valid recipient remains. This avoids guessing among identities or adding recipients outside the app’s explicit policy. T8 also drops Bcc and converts the source body to text. These references describe Thunderbird behavior; they do not establish Exchange host behavior.

The EWS provider receives prepared MIME bytes and wraps them in a generic `Message` (`repos/thunderbird/rust/ews_xpcom/src/client/send_message.rs:58-87`). Microsoft's EWS how-to instead shows `ReplyAllToItem` and `ForwardItem` as child item variants of the same `CreateItem` operation, with `ReferenceItemId` and `NewBodyContent`; they are not separate operations. The issue binds T8 to MIME `CreateItem`, so this design follows the Thunderbird-style generic MIME route and records the Learn typed-item route as a disagreement, not as an alternate selected design. The MIME route requires the client to supply recipients, content, and thread headers explicitly.

The provider's source read precedes MIME parsing and composition. Microsoft Learn's `ItemShape` and `IncludeMimeContent` references and its MIME export example document this request/response shape (read 2026-11-23). Perform this read only after the user explicitly chooses the future EWS action; do not fetch MIME during sync or listing because Exchange generates it on demand and Microsoft cautions against requesting it at scale. Use `GetItem` with `BaseShape=IdOnly`, `IncludeMimeContent=true`, and one exact source `ItemId`:

```xml
<m:GetItem xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ItemShape><t:BaseShape>IdOnly</t:BaseShape><t:IncludeMimeContent>true</t:IncludeMimeContent></m:ItemShape>
  <m:ItemIds><t:ItemId Id="synthetic-source-id"/></m:ItemIds>
</m:GetItem>
```

The authenticated session's `ExchangeProductVersion` must pass the existing supported-version gate before this sequence; `ServerVersionInfo` from the SOAP response and `RequestServerVersion` cannot establish the product version. The source response must contain exactly one raw and one typed `GetItemResponseMessage`, both `ResponseClass=Success` and `ResponseCode=NoError`, with exactly one `Message`. Its `ItemId.Id` must match the requested ID byte-for-byte and its `ChangeKey` must be present and non-empty. `MimeContent` must be present, valid base64, and within the 5 MiB decoded-source limit before MIME parsing. Mismatched raw/typed counts, extra messages/items, wrong identity, missing ChangeKey/MIME data, or malformed/oversize MIME is a definite pre-write failure: clear the staged marker and issue zero `CreateItem` requests. The GetItem and following CreateItem use one authenticated `EwsRequestSequence`. This fresh read also preserves ADR 0068's read-before-write ordering; the returned ChangeKey verifies the read but is not copied into CreateItem because CreateItem creates a new item rather than updating the source.

The expected response has one message with MIME content and the identity/ChangeKey used for source validation:

```xml
<m:GetItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages><m:GetItemResponseMessage ResponseClass="Success">
    <m:ResponseCode>NoError</m:ResponseCode><m:Items><t:Message>
      <t:MimeContent CharacterSet="UTF-8">BASE64_SOURCE_MIME</t:MimeContent>
      <t:ItemId Id="synthetic-source-id" ChangeKey="synthetic-change-key"/>
    </t:Message></m:Items>
  </m:GetItemResponseMessage></m:ResponseMessages>
</m:GetItemResponse>
```

The following are decoded RFC MIME payload examples for the selected route. The actual EWS request base64-encodes the complete MIME bytes into outgoing `MimeContent`; the SOAP wrapper and its conditional disposition are shown below. Address values and message text are synthetic. The recipient/header block is produced only after the source-read and composition checks above.

ReplyAll, when the source has an existing References value:

```text
From: account@example.test
To: reply-to@example.test, original-to@example.test
Cc: original-cc@example.test
Subject: Re: synthetic subject
In-Reply-To: <synthetic-source-id@example.test>
References: <synthetic-parent-id@example.test> <synthetic-source-id@example.test>
MIME-Version: 1.0
Content-Type: text/plain; charset=utf-8
Content-Transfer-Encoding: 8bit

<plain-text reply>
```

Forward with one attachment within the T8 limits:

```text
From: account@example.test
To: recipient@example.test
Subject: Fwd: synthetic subject
References: <synthetic-source-id@example.test>
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="forward-494"

--forward-494
Content-Type: text/plain; charset=utf-8
Content-Transfer-Encoding: 8bit

<plain-text note>

---------- Forwarded message ----------
From: source@example.test
Date: Mon, 23 Nov 2026 10:00:00 +0000
To: original-to@example.test
Cc: original-cc@example.test
Subject: synthetic subject

<converted plain-text source body>
--forward-494
Content-Type: application/octet-stream; name="attachment.bin"
Content-Disposition: attachment; filename="attachment.bin"
Content-Transfer-Encoding: base64

BASE64_ATTACHMENT_BYTES
--forward-494--
```

If the source has no attachment or Content-ID resource, use a single `text/plain` part rather than an empty `multipart/mixed` body. If any attachment or source body part cannot be fully represented, do not produce or dispatch a partial MIME message.

The conditional `CreateItem` SOAP body for either prepared MIME value is:

```xml
<m:CreateItem xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types" MessageDisposition="SendOnly">
  <m:Items><t:Message><t:MimeContent CharacterSet="utf-8">BASE64_MIME_MESSAGE</t:MimeContent></t:Message></m:Items>
</m:CreateItem>
```

or, if the #493 design selects the save-copy path:

```xml
<m:CreateItem xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types" MessageDisposition="SendAndSaveCopy">
  <m:Items><t:Message><t:MimeContent CharacterSet="utf-8">BASE64_MIME_MESSAGE</t:MimeContent></t:Message></m:Items>
</m:CreateItem>
```

Microsoft documents `MessageDisposition` as required for an email `CreateItem`. `SendOnly` sends without saving a Sent Items copy and returns no item ID. `SendAndSaveCopy` sends and saves a copy, also without returning an item ID. The #493 design settles the disposition and the corresponding Sent Items and sync behavior. The exact `SavedItemFolderId` rule follows that choice. The separate owner decision about enabling non-repeatable EWS Send and Reply before host verification remains in #493. This design does not choose either disposition or define marker resolution for EWS.

The response shape for one request is:

```xml
<m:CreateItemResponse xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages" xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
  <m:ResponseMessages>
    <m:CreateItemResponseMessage ResponseClass="Success">
      <m:ResponseCode>NoError</m:ResponseCode>
      <m:Items />
    </m:CreateItemResponseMessage>
  </m:ResponseMessages>
</m:CreateItemResponse>
```

For future `CreateItem`, Confirmed requires exactly one raw and one typed response message, matching counts and cardinality, both `ResponseClass=Success` and `ResponseCode=NoError`. Do not claim an item ID; neither `SendOnly` nor `SendAndSaveCopy` returns one for this send. Failed requires exactly one matching raw and typed response with `ResponseClass=Error`, a code other than `NoError`, and no returned items. Under [ADR 0068, §2 point 4](../../decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md#2-the-write-safety-contract), the three throttled shapes are Uncertain for this non-idempotent request: HTTP 500 with `ErrorServerBusy`, HTTP 503, and HTTP 200 with outer `ErrorInternalServerError`, with or without inner `ErrorServerBusy`. Microsoft documents these shapes in [EWS throttling in Exchange](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/ews-throttling-in-exchange) (read 2026-11-23). The shared matcher uses the HTTP 200 outer code and does not classify a standalone `ErrorServerBusy` response code or a `Warning` as throttling (`crates/providers/exchange-ews/src/transport/throttle.rs:68-83`; `crates/providers/exchange-ews/src/transport/throttle/tests.rs:41-88`). An otherwise exact HTTP 200 response with one matching raw/typed `Error`/`ErrorServerBusy`, no outer `ErrorInternalServerError`, and no items is Failed under ADR 0068 point 3; a standalone `Warning` remains Uncertain by class. Other class/code conflicts, missing or extra responses/items, raw/typed count mismatch, malformed XML, and post-dispatch transport loss are Uncertain. Only a complete definite failure clears the marker; uncertain results retain it and are never replayed. The #493 design settles which disposition and corresponding Sent Items, sync, marker, and recovery behavior to use. Every EWS capability stays off in #494.

The pinned workspace lockfile uses `ews` 0.1.2. Its typed MIME `CreateItem` path has all request types needed for this wire shape; no type is missing for that path:

| Type | Source path and lines | Use |
| --- | --- | --- |
| `CreateItem` | `~/.cargo/registry/src/*/ews-0.1.2/src/types/create_item.rs:8-38` | One `items` list and optional typed `message_disposition`, `saved_item_folder_id`. |
| `GetItem` and `ItemShape` | `~/.cargo/registry/src/*/ews-0.1.2/src/types/get_item.rs:11-35`; `~/.cargo/registry/src/*/ews-0.1.2/src/types/common.rs:31-55` | Request one source `ItemId` and set `include_mime_content=true` on an IdOnly shape. |
| `MessageDisposition` | `~/.cargo/registry/src/*/ews-0.1.2/src/types/common.rs:193-203` | `SaveOnly`, `SendOnly`, and `SendAndSaveCopy`. |
| `RealItem::Message` | `~/.cargo/registry/src/*/ews-0.1.2/src/types/common.rs:586-605` | Places the `Message` in `CreateItem.items`. |
| `Message` and its `mime_content` field | `~/.cargo/registry/src/*/ews-0.1.2/src/types/common.rs:691-727` | Carries typed `MimeContent` for the outgoing item. |
| `MimeContent` | `~/.cargo/registry/src/*/ews-0.1.2/src/types/common.rs:1224-1242` | Carries the character set and base64 content string. Thunderbird's request path base64-encodes the MIME bytes (`repos/thunderbird/rust/ews_xpcom/src/client/send_message.rs:58-80`). |
| `ItemResponseMessage` and generated `CreateItemResponse` | `~/.cargo/registry/src/*/ews-0.1.2/src/types/common.rs:295-300`; `~/.cargo/registry/src/*/ews-0.1.2/src/types/create_item.rs:15-16,47-72` | The request's `operation_response` macro supplies the response-message type; its fixture parses one `Success`/`NoError` message with no item. |
| `GetItemResponseMessage` and generated `GetItemResponse` | `~/.cargo/registry/src/*/ews-0.1.2/src/types/get_item.rs:17,31-35` | Supplies typed `Items`; still compare the raw response-message count and fields before trusting the typed result. |

The pinned crate's `RealItem` enum includes `Message` but has no typed `ReplyToItem`, `ReplyAllToItem`, or `ForwardItem` variants (`common.rs:586-605`); the crate also does not model their `ReferenceItemId`/`NewBodyContent` fields. Microsoft Learn documents those as alternative child items inside the `CreateItem.Items` array, not as separate EWS operations. This design follows the issue's MIME direction and Thunderbird's generic MIME transport; the crate has the `CreateItem` + `RealItem::Message` + `MimeContent` types needed for that path. The Learn item variants are unavailable through the pinned typed API. No new dependency or raw-XML workaround is part of T8. The EWS adapter must still validate the full SOAP response and raw response code under ADR 0068.

### Outcome table

| Operation | Request and response | Marker transition | Recovery and user-visible result |
| --- | --- | --- | --- |
| Graph ReplyAll create | One `POST .../createReplyAll`; accept one `201 Created` JSON message with a non-empty `id`. A complete explicit 4xx response is a rejection. A timeout, transport loss, `408`, `5xx`, unexpected success status, malformed or missing body, or missing ID is uncertain. | Stage `CreateMayHaveDispatched` before the POST. Save `DraftReady { draft_id }` before the send POST. On a definite rejection, clear the marker after persisting the rejection. | On uncertainty, keep the create phase and make no further write. Tell the user a draft may exist and ask them to inspect Drafts and Sent Items. |
| Graph Forward source text read | One `GET /v1.0/me/messages/{source-id}` with `$select=id,from,toRecipients,ccRecipients,subject,sentDateTime,body`, immutable-ID preference, and `Prefer: outlook.body-content-type="text"`. Continue only after `200 OK`, exact source ID, `Preference-Applied: outlook.body-content-type="text"`, and `body.contentType == "text"` with string content. | No write marker is staged for this read. A failed or unverified read ends before `CreateMayHaveDispatched`; zero create/send requests occur. | Report that Forward could not prepare the source and preserve the user's compose inputs. The read is safe to repeat; the existing Graph read transport policy applies. |
| Graph Forward create | One `POST .../createForward` with the complete composed body in `message.body` (`contentType: "text"`) and validated `message.toRecipients`; omit `comment`. Accept one `201 Created` JSON message with a non-empty `id`. A complete explicit 4xx response is a rejection. A timeout, transport loss, `408`, `5xx`, unexpected success status, malformed response, or missing ID is uncertain. | Stage `CreateMayHaveDispatched` before the POST. When the response has a usable ID, persist `DraftReady { draft_id }` before the send POST. A definite rejection clears the marker after persisting the rejection. | On uncertain create, make no further write and ask the user to inspect Drafts and Sent Items. The JSON-body path's source attachment retention remains unverified; no attachment-preservation claim is made. |
| Graph ReplyAll send | One `POST /v1.0/me/messages/{draft-id}/send` with zero request-body bytes and the required `Content-Length: 0` header. Accept only `202 Accepted` and a response body with zero bytes. A complete explicit 4xx response is a rejection; `408`, 5xx, transport loss, unexpected status, or a non-empty success body is uncertain. | Persist `SendMayHaveDispatched { draft_id }` before the POST. On 202, clear the marker after recording acceptance. If cleanup fails, retain the marker. A rejection leaves the known draft in `DraftReady`; do not resend. | On acceptance, say Graph accepted the message for processing. On rejection, tell the user the draft remains for review. On uncertainty, say sending may have succeeded and direct the user to inspect Drafts and Sent Items. |
| Graph Forward send | One `POST /v1.0/me/messages/{draft-id}/send` with zero request-body bytes and the required `Content-Length: 0` header. Accept only `202 Accepted` and a response body with zero bytes. A complete explicit 4xx response is a rejection; `408`, 5xx, transport loss, unexpected status, or a non-empty success body is uncertain. | Persist `SendMayHaveDispatched { draft_id }` before the POST. On 202, clear the marker after recording acceptance. If cleanup fails, retain the marker. A rejection leaves the known draft in `DraftReady`; do not resend. | On acceptance, say Graph accepted the message for processing. On rejection, tell the user the draft remains for review. On uncertainty, say sending may have succeeded and direct the user to inspect Drafts and Sent Items. |
| EWS ReplyAll source read, future work | One `GetItem` with `BaseShape=IdOnly`, `IncludeMimeContent=true`, and the exact source ID in the same authenticated `EwsRequestSequence` as the later `CreateItem`. Require matching single raw/typed response, one `Success`/`NoError` message, one Message with exact case-sensitive ID, nonempty ChangeKey, the authenticated session version gate, and present bounded MIME. | Stage #493's body-free may-have-dispatched marker before the provider sequence. A definite read or preflight failure clears only that matching marker. A read failure never calls `CreateItem`. | Report that the source could not be prepared and nothing was sent. The read result is transient and does not itself modify mailbox state. EWS remains off. |
| EWS Forward source read and MIME preflight, future work | The same `GetItem` shape and identity/version checks as EWS ReplyAll. Decode and parse the source MIME within the T8 limits, classify every body and attachment part, convert the body, and serialize the complete outgoing MIME before `CreateItem`. | Stage #493's body-free may-have-dispatched marker before the provider sequence; clear it on any definite read, parse, conversion, or size failure. No `CreateItem` occurs unless all source content passes preflight. | Tell the user the source is incomplete or too large and nothing was sent. No partial forward is sent. EWS remains off. |
| EWS ReplyAll create, future work | After successful same-sequence source read and recipient validation, one non-idempotent `CreateItem` with one typed MIME `Message`; this request sends the message directly. Conditional XML variants are shown above; #493 selects exactly one disposition and outcome contract. Confirm only one matching raw/typed `Success`/`NoError` response with matching cardinality; claim no item ID. Failed requires one matching raw/typed `Error`/non-`NoError` response and no returned items. All ADR 0068 anomalies are Uncertain. | Stage `SingleRequestMayHaveDispatched` with the immutable source folder/message identity and no draft ID before calling the provider. Clear on Confirmed or a complete definite Failed result. Retain Uncertain, including throttling. Never replay. | On uncertainty, keep the marker; require mailbox sync and manual inspection in the Sent Items location selected by #493, then explicit resolution. The #493 design supplies the shared disposition and recovery plumbing; Exchange threading and replied-state behavior remain unverified until host checks. EWS remains off. |
| EWS Forward create, future work | After successful same-sequence source read and full MIME preflight, one non-idempotent `CreateItem` with one typed MIME `Message`; this request sends the message directly and contains no whole-message `.eml` part. Conditional XML variants are shown above; #493 selects exactly one disposition and outcome contract. Confirm only one matching raw/typed `Success`/`NoError` response with matching cardinality; claim no item ID. Failed requires one matching raw/typed `Error`/non-`NoError` response and no returned items. All ADR 0068 anomalies are Uncertain. | Stage `SingleRequestMayHaveDispatched` with the immutable source folder/message identity and no draft ID before calling the provider. Clear on Confirmed or a complete definite Failed result. Retain Uncertain, including throttling. Never replay. | On uncertainty, keep the marker; require mailbox sync and manual inspection in the Sent Items location selected by #493, then explicit resolution. The #493 design supplies the shared disposition and recovery plumbing; MIME acceptance, threading, and forwarded-state behavior remain unverified until host checks. EWS remains off. |
| Restart with `CreateMayHaveDispatched` | No draft ID was durably saved. | Keep marker; make no provider write on startup. | Require manual Drafts and Sent Items review. Draft creation cannot be safely repeated. |
| Restart with `DraftReady { draft_id }` | The known draft has not been marked as dispatched. | Keep marker; do not send on startup. | Show that the draft is known and needs user review. The app does not send it automatically. |
| Restart with `SendMayHaveDispatched { draft_id }` | The send response may have been lost. | Keep marker; make no provider write on startup. | Ask the user to inspect the draft and Sent Items. Require explicit resolution before another operation or sign-out. |

The existing Graph `SendMail` path is the model for one-attempt handling. The provider calls `ensure_access_token` before dispatch; that step may refresh an expired token before any write request. Once dispatched, the `reqwest` client disables its own retries, and the Graph worker retries HTTP 429 only for read operations; write operations return after one POST. A 401 maps to `AccessTokenRejected`, and provider handling only invalidates the rejected in-memory token; it does not refresh and replay that POST. A 403 maps to `AccessDenied`. A 429 maps to `RateLimited` after one request. A 408 and other unexpected statuses map to an unknown outcome. New create and send adapters must preserve this no-replay rule; after a 401, the user must complete any needed sign-in step and explicitly start a new operation only after resolving the marker.

The existing send response classifier converts any HTTP 202 to an empty `GraphResponse::Body` without reading the response stream (`crates/providers/microsoft-graph/src/transport/response.rs:24-26`). G2 must check that the actual HTTP body has zero bytes before confirming a new draft-send request. Keep direct Reply on its existing one-`/reply` POST and response path; #494 does not change its response validation.

### Marker lifecycle, source identity, and recovery

The application owns one unresolved send-like operation per account, using the current account-level reservation and sign-out guard. Forward performs its side-effect-free source GET and Text preflight before staging the marker. It stages the marker before the first write and commits every phase transition before the next remote write:

```text
no marker
  -> CreateMayHaveDispatched
  -> DraftReady { draft_id }
  -> SendMayHaveDispatched { draft_id }
  -> clear after exact 202 with empty body
```

Here `DraftReady` means the draft ID is known and durable; it does not mean the draft has been sent. Graph Forward's source text has passed the text-preference and response checks before the marker is staged; the complete Text body is included in the create request. The provider rejects HTML before any write, and this draft workflow never renders source content as HTML. After sync, ordinary message reading continues through the existing sanitizer and native renderer.

Persist `CreateMayHaveDispatched` before calling Graph because a crash or connection loss after the call begins cannot prove that the request did not reach Graph. Save `DraftReady` only after the response supplies a valid draft ID and the local marker update commits. Persist `SendMayHaveDispatched` before the send call. If the process crashes after any dispatched request, startup reads the marker and never resends it.

Keep the original `source_folder_id` and `source_message_id` immutable throughout this sequence. A folder move does not alter a pending operation's source. The source may be gone after a move or cache eviction; that does not make a dispatched request safe to replay. Graph uses its immutable message identity for source requests. The unresolved EWS source identity behavior stays under #493.

For an uncertain create with no saved draft ID, the app cannot address the possibly created draft. The user must inspect Drafts and Sent Items outside the app, then explicitly resolve the marker. For a known draft ID, the app can offer a future explicit recovery action after product review, but it must not automatically call `/send` on startup. This design does not add a draft-status query or claim that such a query can prove send outcome.

If the provider confirms send acceptance but local marker cleanup fails, report the accepted result and preserve the marker. Block another send and account removal until the user completes reconciliation. A full account sync remains the cache reconciliation path for source and Sent Items state. Do not create a speculative Sent Items row or optimistically remove the source message.

### Idempotency and no replay

Neither draft creation nor send is idempotent. Repeating `createReplyAll` or `createForward` can create a second draft. Repeating send can deliver a second message. Graph offers no caller idempotency key for either request. The draft ID helps locate one created draft after a valid create response, but it cannot recover an ID from a lost create response.

No layer replays a dispatched request. This includes the UI, application workflow, provider, transport, permission-renewal path, and restart recovery. A retry button is not available for an uncertain result. The user first checks the mailbox and explicitly resolves the marker; a later action creates a new operation with a new marker and a new user decision.

### Native compose and feedback

Use native GPUI controls and the existing mail reader command surface. Show `Reply all` only when the provider advertises `MailAction::ReplyAll` and the source is a cached message eligible for the operation. Show `Forward` only when `MailAction::Forward` is advertised and the source is eligible. Do not replace or alter the existing Reply command.

The composer uses a plain-text body field. Forward includes a labeled To field that accepts validated bare addresses. Reply all does not imply that cached headers are the final recipient list. Use native `Button` or `Action` controls for submission and cancellation. Create buttons and every other app-created focusable control only through `apps/desktop/src/components/keyboard_focus.rs`; add any needed constructor there instead of constructing a GPUI Kit control in this feature. The direct-constructor boundary is enforced by `apps/desktop/clippy.toml:5-10`. Every command is keyboard reachable; focus moves into the composer on open and returns to the source message action on close. Labels remain visible, focus is visible, and validation or provider errors stay beside the related field or action.

Disable duplicate submission while a request is in flight. Keep the entered body and recipients in memory on a definite pre-dispatch or provider rejection. After an uncertain outcome, keep the composer content only while the view remains open, explain that the operation may have created or sent a message, and direct the user to the correct mailbox folder. Do not show a success state for `202` as delivered. Do not expose a control that appears to retry an uncertain POST.

On restart, show the operation type and available safe context from the body-free marker. Never show an address or body that the marker does not contain. Explain whether Drafts or Sent Items need review. Keep the existing one-unresolved-operation account guard and do not permit sign-out to discard the recovery record.

### Capability gates

Add separate `MailAction::ReplyAll` and `MailAction::Forward` variants. Graph advertises each only in that operation's final implementation unit. Provider groundwork, persistence migration, application workflow, and native UI groundwork do not enable the capability. The application checks the capability before a provider write; the provider also refuses an unsupported operation before issuing a request. Synthetic capability-refusal tests assert zero create and send calls.

Do not add or advertise EWS `Send`, `Reply`, `ReplyAll`, or `Forward` in this design or its implementation units. EWS requires the #493 design, exact response fixtures, and its own final capability unit. The owner decision about enabling non-repeatable EWS Send and Reply before host verification remains in #493. Graph capability enablement does not affect EWS.

### Reference-client comparison

The reference clients provide behavior evidence only. They do not override Microsoft documentation, ADR 0017, ADR 0018, or ADR 0068. No source is copied.

| Topic | Reference behavior | Einfach Mail choice | Reason |
| --- | --- | --- | --- |
| Graph create and send | Microsoft Graph methods create draft messages; sending is separate. Wino builds a locally prepared Outlook `Message` for `CreateReplyAll` and `CreateForward`, then its draft flow patches/sends (`repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3560-3614`). Microsoft Learn's `createForward` accepts `message.body` instead of `comment`; its Get message page documents text body conversion and the `Preference-Applied` confirmation. | ReplyAll sends the app-authored Text body. Forward GETs source fields/body with the Text preference, requires confirmation, and sends a complete Text `message.body` plus validated recipients. | Wino shows a locally prepared complete draft is an established client pattern, but its behavior is not copied. Learn documents the chosen Graph fields; this app rejects an ignored Text preference instead of forwarding HTML. Attachment retention with JSON `message.body` remains unverified and is checked post-merge. |
| Existing Graph Reply | ADR 0018 uses one `POST /reply`. | Keep it unchanged; create distinct ReplyAll and Forward actions. | Reusing the create/send sequence for Reply would weaken the accepted one-request contract. |
| EWS ReplyAll identity and recipient selection | Thunderbird supports multiple account identities and special self-reply handling (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2209-2299`), retains configured automatic Cc (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2381-2382,2458-2478`), and uses Mail-Followup-To as the complete To set (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:2330-2382`). | T8 uses only the validated `AccountProfile.mailbox().address()` as the SMTP identity and always removes that one address from ReplyAll recipients. It has no automatic-Cc behavior, omits Bcc, and refuses to create a reply when no valid recipients remain. | This deliberate simplification avoids guessing among identities, copying implicit recipients, or sending to the connected mailbox; a missing profile mailbox also blocks CreateItem. |
| EWS reply/forward request shape | Microsoft's EWS how-to uses the same `CreateItem` SOAP operation with `ReplyAllToItem` or `ForwardItem` child items carrying `ReferenceItemId` and `NewBodyContent`. Thunderbird's default is inline forward with attachments (`repos/thunderbird/mail/app/profile/all-thunderbird.js:440-441`; `repos/thunderbird/mailnews/compose/src/nsMsgComposeService.cpp:920-925`); its compose code builds source content and a text/HTML forward body (`repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:585-639,1595-1641`). Thunderbird's EWS client instead accepts prepared MIME and wraps it in a generic `Message` inside `CreateItem` (`repos/thunderbird/rust/ews_xpcom/src/client/send_message.rs:58-87`). | Follow #494's binding direction: use MIME `Message` in `CreateItem`, with the T8 ReplyAll recipient expansion and inline Forward body/attachment policy above, and keep EWS actions off. | Learn's item variants are not separate operations, but the pinned `ews` crate does not expose those child item variants; it does expose the selected typed MIME CreateItem path. MIME CreateItem requires this client to supply recipients, source body, attachments, and thread headers. T8 owns those rules; #493 owns disposition and shared marker/recovery. Host checks must validate server behavior before any EWS capability is considered. |
| EWS disposition | Thunderbird's send path uses `SendOnly` (`repos/thunderbird/rust/ews_xpcom/src/client/send_message.rs:58-87`). Learn documents both `SendOnly` and `SendAndSaveCopy`, with different Sent Items behavior and no returned item ID for either. | Leave the final disposition and exact saved-item folder to #493/T9. | The #493 design settles disposition, Sent Items, sync, marker, and recovery behavior. The separate owner decision about enabling non-repeatable EWS Send and Reply before host verification remains there. ADR 0068 forbids replay of an uncertain send. |

No live Exchange host or Microsoft 365 tenant ran this flow. The current Graph request contract is based on Microsoft Learn; the client snapshots do not establish live behavior for this app.

### Unverified statements

1. Whether every Graph tenant returns a usable `id` in the `createReplyAll` and `createForward` `201 Created` response. The adapter treats a missing or invalid ID as uncertain and never sends another create request.
2. Whether a created reply-all or forward draft preserves the source's expected conversation headers and server-selected recipients across every supported mailbox configuration.
3. Whether every supported tenant returns the source body with `Preference-Applied: outlook.body-content-type="text"` and `body.contentType == "text"` for the Forward source GET. If either confirmation is absent or the body is HTML/missing, the implementation must make zero create/send requests. The service's text conversion may lose rich formatting; no HTML is passed to create/send.
4. Whether JSON `createForward` with a complete Text `message.body` retains source attachments and whether the sent draft body remains Text. Microsoft Learn documents the request field but does not promise attachment retention or a specific returned draft body. After G4 enables Forward and the implementation merges, verify the sent body is Text and attachments are preserved; if either fails, disable Forward in a fix PR and revise the design.
5. Whether `202 Accepted` with no body is returned for every successful draft-send path in supported tenants. The adapter accepts only that exact response and marks other outcomes uncertain unless Graph returns a valid definitive rejection.
6. Whether a lost create response leaves a discoverable draft in Drafts, Sent Items, or another folder. The user must check Drafts and Sent Items because the app has no draft ID.
7. Whether delegated consent for `Mail.ReadWrite` and `Mail.Send` succeeds in the intended tenant configuration. No test tenant was used.
8. Whether Exchange accepts the proposed EWS MIME and associates ReplyAll/Forward with the source, including source replied/forwarded state. T8 fixes the client-side recipient and content policy, but the MIME route is not live-verified. #493 must settle `MessageDisposition`, Sent Items, sync, and shared recovery before EWS implementation. A test host must confirm the selected wire shape.
9. Which maintained MIME/RFC 5322 parser and builder can satisfy the raw-message requirement on Rust 1.95 while enforcing the required depth, part-count, and decoded-size limits before allocation. `mailparse` 0.18.0 and `mail-builder` 2.0.1 are candidates, but `mailparse` does not expose configurable depth/part limits; no parser is selected and neither EWS ReplyAll nor Forward can be enabled until this gap is resolved.

### Live checks

After each Graph capability's G4 implementation unit has merged and the capability is enabled, verify it in a Microsoft 365 test tenant. Record sanitized request paths, status, body cardinality, and whether sync reconciles the mailbox. Do not record tenant names, addresses, IDs, tokens, subjects, or message text. Do not run live EWS actions as part of #494.

Graph tenant checks:

1. Confirm `ReplyAll` and `Forward` are absent before their final implementation units and appear only when the active Graph profile advertises the matching `MailAction`.
2. For Reply all, create a synthetic source with distinct To and Cc recipients. Confirm one `createReplyAll` request, one draft ID, one send request, and the expected recipients and thread in Drafts or Sent Items.
3. For Forward, confirm one source GET contains the text `Prefer` preference and returns exact ID, matching `Preference-Applied`, and `body.contentType == Text`. If the preference is ignored or the body is HTML/missing, confirm there are zero create/send requests.
4. With a valid Text source, submit a validated synthetic recipient and confirm exactly one `createForward` request with a complete `message.body.contentType=Text`, `message.toRecipients`, and no `comment`; confirm one draft ID and one send request.
5. Inspect the created/sent item and verify the outgoing body is plain text. Check source attachment retention separately; if the body is not Text or attachments are lost, disable Forward in a fix PR and revise the design.
6. Confirm the send response is `202 Accepted` with no body and that the operation is described as accepted, not delivered.
7. In a controlled test, interrupt after create dispatch and after send dispatch. Verify no replay, marker persistence, manual recovery instructions, and one account-wide unresolved-operation guard.
8. Confirm a complete account sync reconciles any created or sent item without a speculative cache insert or duplicate row.
9. If Graph returns a throttling response naturally, do not retry. Record the marker phase and reconcile the mailbox manually before starting a new operation.

Exchange host checks remain blocked until #493 specifies disposition and shared marker/recovery, a maintained parser can enforce the T8 limits, and the owner enablement decision for non-repeatable EWS sends is resolved. Then verify, one synthetic source at a time: exact GetItem identity/version checks; fresh MIME read and no cache persistence; ReplyAll recipient expansion with malformed/missing-address cases, own-identity and duplicate removal, and thread headers; Forward body conversion and every attachment/resource part; source/part/request/response limits; and zero CreateItem for every failed read or preflight case. For an allowed dispatch, record the selected `CreateItem` disposition, raw/typed response cardinality, response class/code, Sent Items result, and sync outcome. No EWS request is enabled by this design.

## Part 2. Pull request plan

Each Graph unit is independently mergeable. Each capability stays off until its final unit. The units below describe the implementation sequence for #494; no code unit is part of this design PR.

The following EWS cases are requirements for a future provider implementation after #493 settles reusable send plumbing, disposition, and marker/recovery, and after the owner decides whether to enable non-repeatable EWS sends. #493 does not own ReplyAll or Forward; a future issue must assign those operation implementations. These are not #494 implementation units; this design adds no EWS code or capability.

| Future EWS test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `ews_reply_all_getitem_requests_mime_for_exact_source` | Captured SOAP uses one IdOnly `GetItem`, `IncludeMimeContent=true`, and the staged source ID; GetItem and the conditional CreateItem use one authenticated request sequence. | Omit MIME, request a different ID, or use a separate session/sequence. |
| `ews_source_read_requires_one_success_message_exact_id_and_version` | Raw and typed response counts agree at one; class/code are Success/NoError; one Message has exact case-sensitive ID, non-empty ChangeKey, and an accepted server version. | Accept extra/mismatched response messages, wrong ID casing, empty ChangeKey, or unsupported version. |
| `ews_source_read_or_mime_failure_causes_zero_createitem_calls` | Missing/invalid/oversize MIME, invalid base64, a missing Message, or any GetItem response failure returns a definite no-write outcome and records zero CreateItem calls for ReplyAll and Forward. | Dispatch CreateItem after any read or decode failure. |
| `ews_reply_all_source_mime_preflight_enforces_parse_limits` | ReplyAll source MIME stays within the 5 MiB, 64-leaf/depth-16, and 32 KiB compose limits before address headers are used. | Allocate an unbounded MIME tree or accept an oversized reply body. |
| `ews_reply_all_mail_followup_to_replaces_original_to_and_cc` | A valid `Mail-Followup-To` supplies the complete To set; original source To/Cc are absent and Cc is empty. | Append original To/Cc when MFT is present. |
| `ews_reply_all_default_expansion_uses_reply_to_or_from_and_source_to_cc` | With no MFT, Reply-To is To when present, otherwise From is To; source To is appended and source Cc remains Cc. | Ignore Reply-To, source To, or source Cc in the default path. |
| `ews_reply_all_removes_profile_mailbox_and_deduplicates_to_cc` | Remove the one configured mailbox identity and case-insensitive duplicates across To/Cc, preserving first occurrence in To-before-Cc order. | Keep the connected mailbox as a recipient or duplicate an address in both lists. |
| `ews_reply_all_omits_source_bcc` | Source Bcc never appears in the outgoing MIME. | Copy Bcc into outgoing headers or recipients. |
| `ews_reply_all_malformed_present_recipient_header_causes_zero_createitem` | Empty/malformed MFT or Reply-To, or an invalid considered address, fails preflight and produces zero CreateItem calls without fallback. | Fall back to source recipients or dispatch after parse/validation failure. |
| `ews_reply_all_empty_recipient_set_causes_zero_createitem` | Removing the configured mailbox and duplicates leaves no recipients, so the operation fails before CreateItem. | Send with no recipients or retain the connected mailbox to avoid the failure. |
| `ews_createitem_requires_profile_mailbox_as_valid_smtp_identity` | ReplyAll and Forward MIME From use only a strict `MailRecipient` parsed from `AccountProfile.mailbox().address()`; ReplyAll removes only that mailbox address as the connected identity. A missing or invalid mailbox blocks either operation before CreateItem and records zero CreateItem calls even when display name or UPN is present. | Infer an SMTP address from display name, UPN, or source/cache headers, or send without a valid profile mailbox. |
| `ews_reply_all_forward_createitem_requests_no_receipts` | Both outgoing MIME messages contain no read/delivery receipt request header or property; the EWS `Message` omits `IsDeliveryReceiptRequested` and never sets it true. | Add a receipt-request header/property or set `IsDeliveryReceiptRequested=true` for either operation. |
| `ews_reply_all_mime_preserves_exact_threading_and_reply_text` | The built MIME has the validated From, exact T8 To/Cc, `Re:` subject, source `In-Reply-To`, existing `References` chain plus source Message-ID, and a `text/plain` body containing only the user reply text. | Change a recipient, threading header, subject rule, or include source/body text in the reply body. |
| `ews_forward_mime_preflight_enforces_source_text_part_and_attachment_caps` | The 5 MiB source, 64-leaf/depth-16, 32 KiB text, 8 KiB header, 32-part/256 KiB attachment, and 700 KiB serialized MIME limits are checked before CreateItem; any overflow or unclassifiable part blocks the whole forward. | Truncate or omit an attachment and still create, or allocate an unbounded parse tree. |
| `ews_forward_mime_preserves_selected_text_and_each_attachment_resource` | The built MIME retains the selected source text in the converted body and each valid attachment/Content-ID resource as a separate part with identical decoded bytes; there is no whole-message `.eml` wrapper. | Omit, truncate, duplicate, or wrap any source part in `.eml`. |
| `ews_createitem_soap_cap_includes_base64_expansion` | The complete serialized CreateItem SOAP document is at most 1 MiB before transport; oversized requests are not dispatched. The complete GetItem SOAP response stays under the transport's 8 MiB cap. | Check raw MIME only, then serialize an oversized SOAP document or accept a GetItem SOAP response over 8 MiB. |
| `ews_createitem_does_not_reuse_source_changekey` | The fresh ChangeKey validates the source read but is absent from CreateItem, which creates a new item. | Attach the source ChangeKey to the outgoing create. |
| `ews_createitem_response_classification_matches_adr_0068` | Confirm only exact single raw/typed Success+NoError with matching counts; classify one matching Error/non-NoError with no items as Failed; classify Warning, class/code conflict, extra/missing response/item, count mismatch, malformed XML, post-dispatch loss, and recognized throttling as Uncertain. | Clear any anomaly, accept an extra response/item, or classify a recognized throttled CreateItem as Failed. |
| `ews_createitem_throttle_and_standalone_serverbusy_follow_adr_0068` | HTTP 500 ErrorServerBusy, HTTP 503, and HTTP 200 outer ErrorInternalServerError with or without inner ErrorServerBusy are Uncertain and never replayed. A matching standalone HTTP 200 Error/ErrorServerBusy with no outer ErrorInternalServerError and no items is Failed; a standalone Warning remains Uncertain. The test pins the result to the shared throttle matcher. | Replay a throttle-shaped CreateItem, classify one as Failed, classify standalone Error/ErrorServerBusy as Uncertain, or classify Warning as Failed. |
| `ews_forward_source_mime_is_transient_and_not_cached` | Synthetic source MIME, decoded parts, and outgoing MIME are absent from application/domain values, logs, and persistence rows. | Store MIME bytes or parsed headers/attachments in the cache or marker. |
| `ews_send_marker_uses_single_request_phase_without_draft_id` | Before the provider sequence, the body-free marker records `SingleRequestMayHaveDispatched`, the immutable source identity, and no draft ID; definite pre-write read failure clears it, while uncertain CreateItem retains it for manual resolution. | Use the Graph create/draft/send phases or replay the EWS CreateItem after restart. |

### G1. Add the domain, workflow, and marker contract

Add separate ReplyAll and Forward domain operations and action gates. Extend the current encrypted pending-send marker with the operation target and phase. Store only body-free reconciliation metadata: operation ID/target, immutable source folder/message identity, recipient and subject metadata, phase, and draft ID when known. Never persist the compose body, forwarded source body, or MIME bytes. Migrate existing Send and Reply rows to the single-request phase without changing their meaning. Add application sequencing and no-replay behavior. Keep both Graph capabilities off. Redact addresses, source/draft IDs, subject, and text from Debug output for every new target and draft type, following ADR 0017/0068 and the existing domain privacy rules.

Planned tests and mutation checks:

| Test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `reply_all_requires_capability_before_provider_calls` | Without `MailAction::ReplyAll`, the workflow returns unsupported and records zero create and send calls. | Move the capability check after a provider call. |
| `forward_requires_capability_before_provider_calls` | Without `MailAction::Forward`, the workflow returns unsupported and records zero create and send calls. | Move the capability check after a provider call. |
| `reply_all_and_forward_share_one_account_reservation` | A pending send, reply, reply-all, or forward blocks a second account operation. | Give either operation a separate reservation. |
| `pending_send_migration_preserves_existing_send_and_reply` | Existing rows migrate with the same operation target and direct-request meaning. | Map existing Reply rows to a draft-creation phase. |
| `reply_all_forward_marker_is_body_free` | Persisted encrypted marker fields contain only the operation/source/recipient/subject/phase/draft metadata needed for reconciliation; no compose text, forwarded body, or MIME is stored. | Add any compose body or MIME bytes to the marker or persistence row. |
| `reply_all_forward_target_and_draft_debug_redacts_private_values` | Debug output for every new target/draft type omits synthetic addresses, source/draft IDs, subject, and text. | Derive or implement Debug so any of those values are exposed. |
| `forward_source_header_fields_cannot_inject_extra_lines` | CR, LF, or control characters in source names, addresses, date, or subject become spaces within one header line; the note/body begins after the fixed separator and cannot inject structured fields. | Interpolate source metadata into the header block without sanitizing line breaks or controls. |
| `pending_reply_source_is_unchanged_after_message_move` | A pending source folder and message ID remain those staged before a move. | Rewrite the marker's source IDs during move. |
| `reply_all_create_phase_is_durable_before_provider_dispatch` | Marker phase is `CreateMayHaveDispatched` before the provider's first POST. | Dispatch before staging the phase. |
| `forward_source_text_preflight_failure_stages_no_marker_or_write` | Missing/mismatched `Preference-Applied`, wrong source ID, missing body, or `body.contentType=html` ends before marker staging and records zero create/send requests. | Stage the marker or dispatch create/send before the source Text response is verified. |
| `forward_create_phase_is_durable_before_provider_dispatch` | After a successful source Text preflight, marker phase is `CreateMayHaveDispatched` before the createForward POST. | Dispatch before staging the phase. |
| `reply_all_and_forward_do_not_replay_after_restart` | Restart recovery makes zero create or send calls for every persisted phase. | Add a startup replay. |

### G2. Add Graph create and send provider paths with capabilities off

Add exact Graph v1.0 request serialization and response parsing for each create action and draft send. Forward also reads source fields/body with the Text preference before staging a marker; reject an unconfirmed or non-Text response. Use existing read transport behavior for GET, the non-retrying transport for writes, and the immutable-ID preference. Keep `ReplyAll` and `Forward` out of the Graph profile's advertised actions. Preserve the direct existing `Reply` provider method.

Planned synthetic tests and mutation checks:

| Test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `graph_reply_all_uses_create_reply_all_v1_and_text_body` | Exact captured JSON bytes for one `POST /v1.0/me/messages/{source-id}/createReplyAll` contain `message.body.contentType=Text`; no recipients are synthesized. | Use beta, `/reply`, `comment`, or cached recipient fields. |
| `graph_forward_source_get_requests_text_and_requires_confirmation` | One source GET includes `$select` for the required source fields and `Prefer: outlook.body-content-type="text"`; proceed only for the exact source ID, matching `Preference-Applied`, and `body.contentType=text`. | Drop the preference, ignore a missing/mismatched `Preference-Applied`, accept an HTML body, or accept another message ID. |
| `graph_forward_unverified_source_text_never_reaches_create_or_send` | Parameterized missing/wrong `Preference-Applied`, HTML/missing body, malformed response, wrong ID, and failed GET fixtures produce zero create/send requests and no marker. | Dispatch create/send or stage a write marker for any unverified source response. |
| `graph_forward_uses_create_forward_v1_with_complete_text_body` | Exact JSON bytes contain a complete composed `message.body.contentType=Text`, source text/header block plus user note, and validated `message.toRecipients`; no `comment`. | Serialize non-Text content, omit source text or note, use `comment`, include invalid recipients, or use beta. |
| `graph_draft_create_requires_one_created_message_and_usable_id` | Only one `201` with a parsed message and non-empty draft ID becomes `DraftReady`. | Accept an empty, malformed, multi-object, or ID-less body. |
| `graph_forward_text_source_creates_text_draft_then_sends_once` | A verified Text source reaches one create request whose complete `message.body` is Text, then the known draft ID is saved and one send POST follows. No HTML source or unconfirmed preference reaches create or send. | Allow HTML through, omit the Text body, or send after a failed source preflight. |
| `graph_reply_all_and_forward_send_use_zero_length_body` | Both draft-send requests contain zero request-body bytes and the required `Content-Length: 0` header. | Omit the header, send body bytes, or use a non-zero content length. |
| `graph_draft_send_accepts_only_202_empty_body` | Only `202` with zero actual response bytes confirms acceptance. | Accept another success status or synthesize an empty body without reading the response. |
| `graph_reply_all_and_forward_create_uncertain_outcomes_do_not_retry` | For each create endpoint, missing body or ID, unexpected status, transport loss, `408`, or `5xx` yields an uncertain outcome after one POST. A `429` returns `RateLimited` after one POST. No result repeats draft creation. | Retry either dispatched create. |
| `graph_create_definitive_rejection_clears_marker_for_both_operations` | A complete explicit 4xx rejection records the result and clears the matching create marker for ReplyAll and Forward. | Leave a rejected create marker unresolved or issue another create POST. |
| `graph_draft_send_uncertain_outcomes_do_not_retry_for_both_operations` | An uncertain send preserves the draft ID and records one send call for ReplyAll and Forward. | Retry after timeout or `5xx`. |
| `graph_create_and_send_auth_responses_do_not_refresh_or_replay` | A 401 or 403 after dispatch returns the existing auth/permission error after one POST; it does not refresh and resend. | Replay the operation after a 401 or 403. |
| `graph_draft_send_429_is_rate_limited_after_one_post` | A 429 produces one RateLimited result and no second send call. | Retry after the `Retry-After` delay. |
| `graph_send_definitive_rejection_keeps_draft_ready` | A valid 4xx rejection keeps the known draft ID and does not resubmit. | Drop the ID or send automatically after rejection. |
| `draft_send_phase_is_durable_before_send_post_for_each_operation` | `SendMayHaveDispatched { draft_id }` commits before the provider sees the send POST for both operations. | Send first, then persist the phase. |
| `created_draft_id_is_durable_before_send_phase` | `DraftReady { draft_id }` commits before the workflow advances to `SendMayHaveDispatched`. | Send before committing the returned ID. |
| `create_response_id_persistence_failure_sends_nothing` | If saving `DraftReady` fails after a valid create response, no send request follows and the marker stays unresolved. | Continue to send when the ID is not durable. |
| `pending_send_resolution_clears_only_matching_marker_without_provider_calls` | Explicit resolution clears the matching operation ID and makes zero provider calls. | Resolve a different marker or contact the provider during resolution. |
| `graph_reply_all_forward_capabilities_remain_off` | Profiles omit both actions while provider groundwork is present. | Advertise either action during provider work. |
| `graph_existing_reply_still_uses_one_reply_post` | Existing Reply emits exactly one `POST /reply` with its current request and response path. | Change its request path, body, response validation, or route it through create/send. |

### G3. Add native compose and recovery UI with capabilities off

Add native Reply all and Forward composer entry points, validated address entry for Forward, keyboard and focus behavior, pending and uncertain feedback, and restart marker presentation. Keep both Graph capabilities off so controls remain unavailable. Do not expose a control that can replay a dispatched operation.

Planned headless UI tests and mutation checks:

| Test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `reader_reply_all_and_forward_commands_require_capability` | Both commands stay hidden or explain unavailability when their action is absent; Reply remains unchanged. | Show either action without its action. |
| `forward_compose_rejects_invalid_address_before_workflow` | Invalid address shows field feedback and produces zero workflow calls. | Submit before parsing the recipient. |
| `reply_all_compose_uses_keyboard_and_focus_path` | Keyboard opens the composer, focus moves to body, Escape closes it, and focus returns to the source action. | Remove a keyboard or focus transition. |
| `forward_compose_uses_keyboard_and_focus_path` | Keyboard reaches recipient, body, submit, and cancel controls in task order. | Make a control pointer-only or remove visible focus. |
| `compose_focusable_controls_use_keyboard_focus_constructors` | Every app-created button and focusable composer control comes from `keyboard_focus.rs`; add any needed constructor there and disallow its direct GPUI Kit constructor in `apps/desktop/clippy.toml`. | Construct a composer control directly in feature code; the disallowed-method lint must fail. |
| `uncertain_create_state_has_no_retry_control` | The message says a draft may exist and directs the user to Drafts and Sent Items. No resend action appears. | Add a retry button. |
| `uncertain_send_state_names_draft_and_sent_items_recovery` | The message says sending may have succeeded and uses the saved draft ID only as internal state. | Claim delivery or expose automatic send. |
| `composer_keeps_input_after_definitive_rejection` | Body and validated recipients remain available after a definite rejection. | Clear the user's input on rejection. |
| `forward_source_preflight_error_keeps_compose_input_and_says_nothing_was_sent` | If the provider cannot confirm a Text source body, the composer keeps the note/recipients, explains that Forward could not be prepared, and states that nothing was sent. | Clear user input, claim a draft exists, or offer a retry of a dispatched write. |
| `pending_marker_after_restart_explains_manual_recovery` | UI shows operation type and correct folder guidance without body or unavailable recipient details. | Show invented content or omit the recovery step. |

### G4. Enable Graph ReplyAll and Forward

Turn on each action only in its final implementation unit after G1 through G3 and synthetic coverage pass. Keep the two actions separately gated. Update current-state documents and the issue with the live tenant checklist after implementation. Leave #494 open until the requested live evidence is recorded.

Planned tests and mutation checks:

| Test | Observable assertion | Mutation that must fail the test |
| --- | --- | --- |
| `graph_profile_advertises_reply_all_only_after_final_unit` | The Graph profile adds only `MailAction::ReplyAll` in G4. | Add it during G2 or conflate it with Reply. |
| `graph_profile_advertises_forward_only_after_final_unit` | The Graph profile adds only `MailAction::Forward` in G4. | Add it during G2 or conflate it with ReplyAll. |
| `headless_graph_reply_all_and_forward_match_profile_actions` | UI controls appear only for the action advertised by the active profile. | Bypass capability-driven visibility. |

## Sources

- `docs/decisions/0017-safe-plain-text-mail-sending.md:19-25`: plain-text compose, recipient parsing, delegated permission, untrusted content, and safe send semantics.
- `docs/decisions/0018-native-plain-text-message-reply.md:21,35-42`: existing Graph Reply remains one `POST /reply`; the dated amendment adds distinct ReplyAll and Forward actions.
- `docs/decisions/0068-allow-ews-mail-writes-under-one-safety-contract.md:107-133`: per-action capabilities, authenticated-connection version gate, exact outcomes, no replay, body-free recovery, and fresh-read rules; #493 settles reusable EWS send policy.
- `docs/design/ews-mail-writes/492-flag-move-delete-archive.md:365-380,420-446` for move recovery, marker source identity, and comparison format.
- `docs/design/ews-mail-writes/499-copy-message.md:1-31,130-194,216-310` for design structure, outcome reporting, live checks, units, and skill findings.
- `docs/design/ews-mail-writes/498-junk-not-junk.md:162-208,217-237,238-285` for operation outcomes, capability conventions, and live checks.
- `crates/domain/src/mail/send.rs:296-394`; `crates/application/src/mail/workflow/send.rs:21-220`; `crates/persistence/src/mail/store/pending_send.rs:3-134`; `crates/persistence/src/shared/schema/migrations.rs:204-250`.
- `crates/domain/src/account.rs:79-107`; `crates/providers/exchange-ews/src/provider/session.rs:21-34`.
- `crates/domain/src/account.rs:260-343`, `crates/domain/src/mail/mailbox.rs:11-58`, and `crates/domain/src/mail/send.rs:12-40` for separate optional mailbox/UPN profile values and strict bare-address validation.
- `crates/domain/src/mail.rs:365-435,588-614` confirms that cached mail has no recipient-header or attachment model.
- `crates/domain/src/mail/send.rs:42-46,87-91,138-142,255-264,353-358` for Debug redaction of `MailRecipient`, `MailSubject`, `MailReplySource`, `MailDraft`, and `MailSendTarget`.
- Microsoft Learn, read 2026-11-23: [Get message](https://learn.microsoft.com/en-us/graph/api/message-get?view=graph-rest-1.0) for the Text `Prefer` and `Preference-Applied` response, [Create replyAll](https://learn.microsoft.com/en-us/graph/api/message-createreplyall?view=graph-rest-1.0), [Create forward](https://learn.microsoft.com/en-us/graph/api/message-createforward?view=graph-rest-1.0) for JSON `message.body`/recipient shape and separate draft send, [Send message](https://learn.microsoft.com/en-us/graph/api/message-send?view=graph-rest-1.0), [Message resource](https://learn.microsoft.com/en-us/graph/api/resources/message?view=graph-rest-1.0), [Permissions reference](https://learn.microsoft.com/en-us/graph/permissions-reference?view=graph-rest-1.0), [EWS CreateItem](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/createitem), [EWS CreateItemResponse](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/createitemresponse), and [Respond to email messages by using EWS](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-respond-to-email-messages-by-using-ews-in-exchange).
- Microsoft Learn, read 2026-11-23: [EWS GetItem](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/getitem), [ItemShape](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/itemshape), [IncludeMimeContent](https://learn.microsoft.com/en-us/exchange/client-developer/web-service-reference/includemimecontent), and [Export items by using EWS](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/how-to-export-items-by-using-ews-in-exchange) for exact GetItem MIME request and response semantics.
- Microsoft Learn, read 2026-11-23: [EWS throttling in Exchange](https://learn.microsoft.com/en-us/exchange/client-developer/exchange-web-services/ews-throttling-in-exchange), documenting HTTP 500 `ErrorServerBusy`, HTTP 503, and HTTP 200 outer `ErrorInternalServerError` with optional inner `ErrorServerBusy`.

- Pinned `ews` 0.1.2 types: `Cargo.lock:2433-2445`; `create_item.rs:8-38,47-72`, `get_item.rs:11-35`, and `common.rs:31-55,193-203,295-300,586-605,691-727,1224-1242` in `~/.cargo/registry/src/*/ews-0.1.2/src/types/`.
- `repos/thunderbird/rust/ews_xpcom/src/client/create_message.rs:8-46,82-93` and `repos/thunderbird/rust/ews_xpcom/src/client/send_message.rs:58-87` for prepared MIME wrapped in generic EWS `Message` items for create/save and send.
- `repos/thunderbird/mail/app/profile/all-thunderbird.js:440-441`, `repos/thunderbird/mailnews/compose/src/nsMsgComposeService.cpp:920-925`, and `repos/thunderbird/mailnews/compose/src/nsMsgCompose.cpp:585-639,1595-1641,2206-2423,2431-2479` for the inline-with-attachments default, inline-forward body and headers, ReplyAll recipient construction, and duplicate/own-address removal.
- `crates/providers/exchange-ews/src/transport.rs:26-27,362,378` for the 8 MiB SOAP response and 1 MiB SOAP request limits and pre-dispatch request rejection.
- `apps/desktop/src/components/keyboard_focus.rs:1-10,28-62` and `apps/desktop/clippy.toml:5-10` for app-created focusable control constructors and direct-constructor lint enforcement.
- `crates/providers/exchange-ews/src/transport/throttle.rs:68-83` and `crates/providers/exchange-ews/src/transport/throttle/tests.rs:41-88` for the shared EWS throttle matcher and its exact HTTP 200 outer-code versus standalone `ErrorServerBusy`/Warning distinction.
- `crates/providers/exchange-ews/src/provider/mail.rs:238-247,271-275`; `crates/providers/exchange-ews/src/provider/mail/read_state.rs:23-46,107-172`; `crates/providers/exchange-ews/src/provider/account.rs:42-48,93-98`; `crates/providers/exchange-ews/src/wire/version.rs:12-25`; `crates/providers/exchange-ews/src/transport/soap.rs:9-18,74-87` for the current non-MIME GetItem shape, exact ID/ChangeKey checks, product version recorded from the authenticated connection, and response byte cap.
- `docs/project/dependency-review.md:200,243-249,453-458` for current MIME candidates and the parser structural-limit gap.
- Wino Mail: `repos/wino-mail/src/Wino.Core/Synchronizers/OutlookSynchronizer.cs:3560-3614` for locally prepared reply/forward messages and the draft patch/send sequence; no code is copied.
- Current Graph one-attempt transport: `crates/providers/microsoft-graph/src/transport/client.rs:17-23`, `transport/worker.rs:199-280`, `transport/response.rs:24-37`, `provider/mail.rs:331-360,480-488`, and `provider/session.rs:106-116`.

### Skill findings

| Skill | Finding |
| --- | --- |
| `rust-best-practices` | The proposed data uses concrete domain types, private persistence mapping, `Result`-based boundary failures, and observable tests. No Rust code was added. |
| `rust-comments-rules` | No Rust comments or Rustdoc changed. Future docs must describe implemented behavior and exact failure semantics. |
| `clean-code-guard` and its five references | No production code was changed or reviewed. Future units keep the required clean-code review gate; the plan avoids speculative crates and duplicate operation abstractions. |
| `rust-review` | No Rust diff exists to review. Design review found one important migration constraint: preserve existing direct Reply rows and route. |
| `gpui-kit` | The UI remains in desktop, calls application workflows, uses native command components, and keeps retained compose state in a view/entity. |
| `gpui-kit-design-guides` | The UI names the action, keeps focus and keyboard paths explicit, shows loading/error/uncertain states, and never offers an inert or misleading retry control. |
| `architect` | The application owns sequencing and marker phases; Graph owns wire translation; persistence owns the encrypted marker; views own presentation only. |
| `how` | Existing Reply stages one marker and issues one provider call through the application workflow. New operations need two durable dispatch phases. |
| `why` | ADR 0018 rejects create-and-send for existing Reply because it adds writes and permissions. That constraint remains local to Reply. |
| `blast-radius` | The marker migration crosses domain, application, persistence, Graph, capability profiles, and desktop UI. The unit plan isolates each owner and preserves the account guard. |
| `technical-writing` | The document separates design from implementation, uses stable terms and exact status/phase names, and follows the #499 structure. |
| `unslop` | The final review removes generic promises, unsupported delivery claims, and soft language around uncertain outcomes. |
