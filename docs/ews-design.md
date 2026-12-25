# Exchange Web Services (EWS) Design Specification (Pure Go)

This document defines the `internal/providers/ews` design for **Einfach Mail** on Exchange Server (2007 SP1 – 2019 / SE) and Exchange Online EWS.

It is informed by comparative protocol inspection against:
- GNOME `evolution-ews` (`/home/frenico/Documents/development/einfach-mail-refs/evolution-ews`)
- DavMail (`/home/frenico/Documents/development/einfach-mail-refs/davmail`)
- Authoritative Microsoft Exchange / EWS / MS-OXDSCLI documentation

---

## 1. HTTP Transport & Connection Management (`transport`)

- **HTTP/1.1 for connection-oriented auth**:
  - Use a dedicated `*http.Transport` per account with `ForceAttemptHTTP2: false` and `TLSNextProto: make(map[string]func(string, *tls.Conn) http.RoundTripper)` whenever NTLM or Negotiate/SPNEGO is active (HTTP/2 multiplexing is incompatible with connection-bound NTLM/Negotiate).
  - Allow HTTP/2 only for stateless authentication (`Bearer` OAuth2 or `Basic` over HTTPS).
- **Bounded concurrency & timeouts**:
  - Pool bounded concurrency (`MaxConnsPerHost: 4`, configurable `1..=6`), `MaxIdleConnsPerHost: 4`, `IdleConnTimeout: 60s`, `TLSHandshakeTimeout: 10s`, `ResponseHeaderTimeout: 35s` (longer for streaming notifications / large MIME fetches).
- **Session affinity, cookies, and compression**:
  - Attach a per-account `cookiejar.Jar` so `exchangecookie`, `X-BackEndCookie`, and load-balancer affinity cookies persist automatically.
  - Send `User-Agent: EinfachMail/<version>`, `Accept-Encoding: gzip` (with bounded decompressed byte caps), and `X-AnchorMailbox: <primary-smtp-address>`.
  - For streaming notification connections (`Subscribe` / `GetStreamingEvents`), also send `X-PreferServerAffinity: true` and preserve `X-BackEndCookie`.
  - Inspect `Persistent-Auth: false`: mark the connection non-reusable and reset connection-scoped auth state.
- **Connection-pinned NTLM handshake & safe re-auth**:
  - Implement a dedicated connection-scoped NTLM `RoundTripper` (pinning the underlying `*tls.Conn` per active session and reading `tlsConn.ConnectionState().PeerCertificates[0]` directly from that exact socket for RFC 5929 CBT).
  - **Never upload a large SOAP request body 3 times**: initiate Type 1 Negotiate using an empty-body `POST` (`Content-Length: 0`, `Authorization: NTLM <type1>`) or tiny warmup probe, and transmit the real SOAP body only on the authenticated request.
  - **Safe `401` re-authentication on BOTH reads and writes**: HTTP `401 Unauthorized` is emitted by IIS/Exchange *before* EWS executes the SOAP action. If an idle connection closed and either a read OR a write receives `401`, transparently open a fresh socket, re-run the handshake, and execute the request once (max 1 re-auth attempt). Only network/5xx/malformed errors occurring *after* transmitting an authenticated write body yield `OutcomeUnknown`.

---

## 2. Pluggable Authentication Pipeline (`auth`)

- **Supported schemes behind an `Authenticator` interface**:
  1. **OAuth2 (`Bearer`)**: token source with single refresh retry on `401` and `X-MS-DIAGNOSTICS` (`invalid_grant`) inspection.
  2. **Kerberos / SPNEGO (`Negotiate`)**: pluggable interface ready for pure-Go SPNEGO (`HTTP/<host>` SPN).
  3. **NTLMv2 with Full Extended Protection for Authentication (EPA)**:
     - Emit **`MsvAvTargetName`** (`0x0009`) encoded as UTF-16LE `"HTTP/<lowercase-host>"` (omit default `:443`, include non-default port if configured).
     - Emit **`MsvAvChannelBindings`** (`0x000A`) per RFC 5929 `tls-server-end-point`: map certificate signature digest (`MD5`/`SHA-1` -> `SHA-256`, `SHA-224/256/384/512` -> same digest, `RSASSA-PSS` -> parameter hash defaulting omitted param to `SHA-1` -> `SHA-256`, `Ed25519`/`Ed448` -> `SHA-512` / `SHA-256`), pack `gss_channel_bindings_struct` (16 zero bytes + LE32 length + `"tls-server-end-point:" || hash`), MD5-hash it, and set `0x000A`.
     - Emit **`MsvAvFlags`** (`0x00000002` — MIC provided) and compute the 16-byte **MIC** (`HMAC-MD5(ExportedSessionKey, Type1 || Type2 || Type3WithZeroMIC)`).
     - Note: Inspect `github.com/bodgit/ntlmssp` carefully; if it omits `MsvAvTargetName` (`0x0009`), implement/wrap Type 3 AV_PAIR + MIC construction in pure Go and prove all four fields (`MsvAvTargetName`, `MsvAvChannelBindings`, `MsvAvFlags`, `MIC`) in wire-level unit tests!
     - Parse `DOMAIN\user`, `user@upn`, and bare `user` cleanly.
  4. **Basic**: strictly TLS-only (`https://`) and explicitly opted-in or challenge-negotiated.
- **RFC 7235 `WWW-Authenticate` challenge parser**:
  - Parse both multiple `WWW-Authenticate` header lines AND comma-separated folded challenges on one header (e.g., `Negotiate, NTLM TlRMTV..., Basic realm="..."`) and choose the strongest supported scheme (`Bearer` > `Negotiate` > `NTLM` > `Basic`).
- **Credentials & password diagnostics**:
  - Store secrets per account in `internal/persistence/crypto.SecretStore` (keyed by account ID/identifier, never a single global key).
  - Inspect `X-MS-Credential-Service-CredExpired`, `X-MS-Credentials-Expire`, `X-MS-Credential-Service-Url`, and `X-MS-DIAGNOSTICS` to surface typed auth diagnostics (`ErrPasswordExpired{ServiceURL}`, `ErrGrantRevoked`, `ErrAuthFailed`).

---

## 3. Autodiscover (`autodiscover`)

- **Optional mail server seed** (`Config.SeedURL`, the form's `Mail server (optional)` field; see the ADR in `docs/architecture.md`, issue #705):
  - One normalizer, `appaccount.NormalizeExchangeEwsDiscoverySeed`, serves the form preview, the pre-flight check and `NormalizeSeedURL`, which delegates to it and wraps failures in `ErrInvalidSeed` (surfaced as `ErrInvalidDiscoverySeed`).
  - It accepts a bare hostname (`mail.example.test`, `mail.example.test:8443`, a bracketed IPv6 literal) as `https://<host>`, or a plain `https` URL, of at most 2 KiB. It rejects `http` and other schemes, `//host`, userinfo (including a pasted email address), fragments, whitespace, control characters, backslashes, a single-label bare name, an unbracketed IPv6 literal, and a port outside `1..=65535` written with anything but ASCII digits. Rejection happens before any HTTP or DNS call. A blank seed is ignored.
  - The host is lower-cased and an explicit `:443` dropped. A URL whose path ends in `/autodiscover/autodiscover.xml` (any case) keeps its path and query. Any other input is an Exchange homepage or bare host (`mail.example.test`, `https://mail.example.test/owa/`, `:8443/owa`) and maps to `/autodiscover/autodiscover.xml` on its origin with the query cleared.
  - **Not verified live:** Exchange Server sign-in with the simplified `Mail server` setup has not been tested against a real Exchange host (see the ADR in `docs/architecture.md`).
  - **Never guess `/EWS/Exchange.asmx`**: the seed only names where to ask, even when the user types just a hostname. The EWS endpoint comes solely from the POX `<EwsUrl>` / `<ASUrl>` or from the manual override under `Advanced`.
  - Discovery runs automatically on `Connect` after the identity and the seed are validated locally. A non-blank manual `Server URL (optional)` under the collapsed `Advanced` disclosure skips Autodiscover. `Advanced` opens by itself when Autodiscover fails or needs authentication.
  - `appaccount.ExchangeEwsOriginKey` yields the exact-origin key (`host`, or `host:port` when the port is not 443) that the form and the provider's `originKey` share. If the discovered `<EwsUrl>` origin is not the mailbox domain, `autodiscover.<domain>`, the seed origin or an origin the user already approved, the form asks before connecting (`Confirm Exchange Server endpoint`) and never connects on its own.
  - The seed is probed **first**. On success discovery returns without probing the mailbox domain or SRV hosts. On failure (unless cancelled) the candidates below run, skipping a built-in HTTPS candidate whose canonical URL (lower-cased scheme, host, path, and query, `:443` stripped) equals the seed. If every candidate fails, the most informative error across the seed and the fallbacks is reported, so a seed `401` or TLS error is not hidden behind a DNS error.
- **Concurrent prioritized POX probing (challenge-first authentication)**:
  1. `POST https://autodiscover.<domain>/autodiscover/autodiscover.xml`
  2. `POST https://<domain>/autodiscover/autodiscover.xml`
  3. `GET http://autodiscover.<domain>/autodiscover/autodiscover.xml` (**unauthenticated**, redirects disabled; follow only `301`/`302`/`307`/`308` `Location` upgrading to `https://`, gated behind explicit user confirmation)
  4. DNS SRV `_autodiscover._tcp.<domain>` (sorted by `Priority` ASC, `Weight` DESC): if target port is `80`, treat strictly as an unauthenticated HTTP redirect probe (never attempt TLS on port 80); otherwise build `https://<target>[:<port>]/autodiscover/autodiscover.xml` and require explicit origin confirmation before contacting the host.
- **Challenge-first credential safety**:
  - Start every HTTPS POX probe anonymously (never pre-sending `Authorization` headers to unknown or non-Exchange hosts). Only respond to an `HTTP 401` challenge (`NTLM`, `Basic`, `Automatic`, or optional `Negotiate`/`Bearer`) when the user provided discovery credentials and already confirmed any host outside the mailbox domain.
  - The account form has one `Username` field, prefilled from the mailbox address and accepting a UPN or `DOMAIN\user`; there is no separate NTLM domain field. Editing it stops the prefill. The manual `Server URL (optional)` under `Advanced` can be typed by hand when discovery fails.
  - Surface `401` without credentials as `ErrAuthRequired` / `ErrAutodiscoverAuthRequired` so the user is prompted for credentials rather than a generic lookup failure.
- **Per-candidate error isolation**:
  - Never abort sibling candidates or DNS SRV when one candidate returns HTML `200 OK`, an invalid redirect, a DNS failure, or times out. Exhaust all candidates and surface the highest-signal error (`401` / TLS error > POX error > network/timeout).
- **Origin confirmation & redirect safety**:
  - Auto-approve only the exact origins of the initial domain's `https://autodiscover.<domain>` and `https://<domain>` (port 443) and of the user's own seed URL (its exact `host[:port]`). The form shows the seed host before discovery starts.
  - A redirect from the seed (`3xx`, `<RedirectUrl>`, `<RedirectAddr>`) to any other host **or port** is a new origin and needs confirmation before it is contacted.
  - Require explicit user confirmation (deduplicated per host) before contacting (and, if challenged with HTTP 401, authenticating to) any third-party/redirected HTTPS origin from HTTP 3xx, SRV, `<RedirectUrl>`, or `<RedirectAddr>`.
  - Allow query parameters on validated HTTPS redirect URLs; still reject non-HTTPS schemes, userinfo, URL fragments, port 0, URLs > 2 KiB, redirect chains > 5 hops, and cycles.
  - On `<RedirectAddr>`, update `<EMailAddress>` in the POX request body while keeping the **original** user authentication credentials.
- **Dual-namespace POX XML parser**:
  - Accept `<Autodiscover xmlns="http://schemas.microsoft.com/exchange/autodiscover/responseschema/2006">` with `<Response xmlns="http://schemas.microsoft.com/exchange/autodiscover/outlook/responseschema/2006a">` (and tolerate omitted `<Response>` namespace).
  - Enforce bounded size (`1 MiB`) and depth limits; reject `DOCTYPE`.
  - Parse `<Response><Error>` (`ErrorCode`, `Message`), `<Account><Action>` (`settings` | `redirectUrl` | `redirectAddr`), `<RedirectUrl>`, `<RedirectAddr>`.
  - Select EWS endpoint across `<Protocol>` entries in priority order **`EXPR` > `EXHTTP` > `EXCH` > `WEB`** (`External` before `Internal`); within a protocol, prefer **`<EwsUrl>`** with fallback to **`<ASUrl>`** (never error if both exist with different values or casing).

---

## 4. SOAP Envelope, Sanitization, Version Negotiation & Throttling (`wire`, `transport`)

- **Dynamic `RequestServerVersion` & `ServerVersionInfo` parsing**:
  - Begin every new endpoint session with `RequestServerVersion="Exchange2007_SP1"` (compatible with Exchange 2007 SP1 – Exchange Online).
  - Parse `<h:ServerVersionInfo MajorVersion="..." MinorVersion="..." MajorBuildNumber="..." MinorBuildNumber="..." Version="..."/>` on every response.
  - Map known `Version` tokens (`Exchange2007_SP1`, `Exchange2010`, `Exchange2010_SP1`, `Exchange2010_SP2`, `Exchange2013`, `Exchange2013_SP1`), map unknown newer strings (`V201x_xx_xx`, `V2_x`) to `Exchange2013_SP1`, and fall back to numeric `(Major, Minor, MajorBuild)` when `Version` is omitted (`Major > 15`, `Major == 15 && Minor >= 1`, or `Major == 15 && Minor == 0 && MajorBuild >= 847 && MinorBuild >= 32` -> `Exchange2013_SP1`).
  - Cache the negotiated version per session, cap outbound `<t:RequestServerVersion>` at `Exchange2013_SP1`, and handle HTTP 500 `ErrorInvalidServerVersion` with a bounded step-down retry.
- **Per-operation version gates**:
  - `>= Exchange2007_SP1`: Folder CRUD (`CreateFolder`, `UpdateFolder`, `MoveFolder`, `DeleteFolder`), `SyncFolderHierarchy`, `GetFolder`, `SyncFolderItems`, `GetItem`, `UpdateItem`, `MoveItem`, `CopyItem`, `DeleteItem`, MIME `CreateItem` (send/reply/forward/drafts), `<t:SuppressReadReceipt>` item creation, MAPI `0x1090` follow-up flags, `FindItem`, `ResolveNames`, `ExpandDL`.
  - `>= Exchange2010`: `EmptyFolder` (`SyncScope="NormalItems"` optional). Folder management (issue #500) sends the recoverable `DeleteType="MoveToDeletedItems" DeleteSubFolders="false"` form; Exchange 2007 SP1 advertises `DeleteFolder` but not `EmptyFolder`, and the action is hidden there rather than emulated with `FindItem` + `MoveItem`.
  - `>= Exchange2010_SP1`: `<m:ReturnNewItemIds>true</m:ReturnNewItemIds>` on `MoveItem`/`CopyItem` (omit on older servers and trigger destination folder sync).
  - `>= Exchange2013`: `FindItem` with `<m:QueryString>` (`FindItem.MinVersion` is `Exchange2013` whenever a query string is set; it excludes a restriction and a `CalendarView`; `OperationSupport.QueryStringSearch`, `MailActionSearchServer`), `MarkAllItemsAsRead`, `MarkAsJunk` (fall back to `MoveItem` on `< 2013`), `DeleteItem/@SuppressReadReceipts`, `item:Preview` & `item:Flag` in `GetItem`, `GetUserPhoto`.
  - `>= Exchange2013_SP1` (`15.0.847.32`): `UpdateItem/@SuppressReadReceipts`.
- **SOAP XML safety & batch handling**:
  - Pre-strip illegal XML 1.0 character references (`&#x0;`, `&#x00;`, `&#0;`, `&#00;`, invalid control char refs) before `encoding/xml` decoding.
  - Treat `<soap:Header>` as optional (real Exchange HTTP 500 SOAP Faults often omit it).
  - Parse HTTP 500 `text/xml` bodies into typed `SoapFault{FaultCode, FaultString, ResponseCode, MessageText, MessageXml}` (stripping namespace prefix from `FaultCode`).
  - Treat `ResponseClass="Warning"` as non-fatal success with attached warning metadata.
  - Return per-item results `[]ItemResult` for batched operations, preserving partial successes and typed `ResponseCode` values.
  - Always format outbound timestamps as whole-second RFC3339 UTC (`2006-01-02T15:04:05Z`, never nanoseconds) and accept both `Z` and numeric `+/-HH:MM` offsets on decode.
- **Unified throttling & shared account backoff gate**:
  - Detect throttling uniformly across:
    1. HTTP `429 Too Many Requests` (`Retry-After` delta-seconds or HTTP-date)
    2. HTTP `503 Service Unavailable` (`Retry-After` or jittered backoff)
    3. HTTP `500` SOAP Faults (`ErrorServerBusy`, `ErrorExceededConnectionCount`, `ErrorInternalServerTransientError`, `ErrorMailboxStoreUnavailable`, `ErrorADUnavailable`, `ErrorTimeoutExpired` + `BackOffMilliseconds`)
    4. HTTP `200 OK` `ResponseMessage` (`ErrorServerBusy`, `ErrorInternalServerError`, `ErrorExceededConnectionCount`, `ErrorInternalServerTransientError` + `BackOffMilliseconds`)
  - Maintain a per-account shared `backoffUntil` timestamp so concurrent goroutines pause cooperatively (honoring `ctx.Done()`); retry boundedly on safe reads and surface typed `ErrThrottled{RetryAfter}` on exhaustion or non-idempotent writes.

---

## 5. Mail, Folder, Calendar & Contacts/GAL Wire Operations (`wire`)

- **Shared composable primitives**:
  - `FieldURI`, `IndexedFieldURI` (`FieldURI`, `FieldIndex`), `ExtendedFieldURI` (`DistinguishedPropertySetID` / `PropertySetID` / `PropertyTag` / `PropertyName` / `PropertyID` + `PropertyType`).
  - `BaseFolderID` (`FolderID{ID, ChangeKey}`, `DistinguishedFolderID{ID, ChangeKey, Mailbox}`).
  - `BaseItemID` (`ItemID{ID, ChangeKey}`, `OccurrenceItemID{RecurringMasterID, ChangeKey, InstanceIndex}`, `RecurringMasterItemID{OccurrenceID, ChangeKey}`).
  - Optional SOAP header `<t:TimeZoneContext><t:TimeZoneDefinition Id="..."/></t:TimeZoneContext>`.
- **Folders**:
  - Incremental `SyncFolderHierarchy` on `msgfolderroot` with `ExtendedFieldURI(0x10F4, Boolean)`: default `Hidden = false` when absent; never fail on missing or extra extended properties. Keep `<t:Folder>` with empty `FolderClass`, `"IPF.Note"`, or prefix `"IPF.Note."`. Persist `SyncState` and reset on `ErrorInvalidSyncStateData`.
  - **`GetFolder` isolation**: Batch 1 queries only Exchange 2007 SP1-safe IDs (`msgfolderroot`, `inbox`, `sentitems`, `drafts`, `deleteditems`, `junkemail`); probe `"archive"` (or `"archivemsgfolderroot"`) in a separate isolated request that catches `ErrorSchemaValidation` and `ErrorFolderNotFound` without breaking Batch 1.
  - `CreateFolder`, `UpdateFolder` (always pass `ChangeKey`, refreshing via `GetFolder` if missing or stale), `MoveFolder` (omit `ChangeKey` on destination `ToFolderId`), `DeleteFolder` (`MoveToDeletedItems` / `HardDelete`), `EmptyFolder`.
  - Folder management (issue #500, see `docs/architecture.md`) uses `DeleteFolder DeleteType="MoveToDeletedItems"` (`>= Exchange2007_SP1`) and `EmptyFolder DeleteType="MoveToDeletedItems" DeleteSubFolders="false"` (`>= Exchange2010`) so both stay recoverable. Neither is retried after dispatch; `ErrorTimeoutExpired`, `ErrorInternalServerError`, a non-single response or a lost connection is an uncertain outcome that blocks writes until a sync. `EmptyFolder` takes no read-receipt refusal and no `FindItem` scan (see the Writes bullet below). EWS Delete and Empty are not verified against a live Exchange host.
- **Mail sync, fetch & writes**:
  - Two-step sync: `SyncFolderItems` (`BaseShape="IdOnly"`, `MaxChangesReturned=200`, handling `Create`, `Update`, `Delete`, `ReadFlagChange`, resetting on `ErrorInvalidSyncStateData`) followed by chunked `GetItem` (25–50 IDs/batch, grouped by item type, `item:Preview` gated `>= 2013`, MAPI `0x1090` flag, `0x0E07` `PidTagMessageFlags`).
  - Tolerant mapping: `DateTimeReceived` falls back to `DateTimeSent -> DateTimeCreated -> LastModifiedTime` (so Drafts sync cleanly); `IsRead` defaults `false`; accept `IPM.Note*`, `IPM.Schedule.Meeting*`, `REPORT.IPM.Note*`, `IPM.Post*`; handle `RoutingType="EX"` / `"SYSTEM"` recipients without dropping messages.
  - Body fetch: prefer `GetItem(IdOnly, IncludeMimeContent=true)` (generous cap e.g. 32 MiB) with fallback to `GetItem(BodyType=Best, item:Body, item:Attachments)` + `GetAttachment`, treating empty `<Body/>` as `""`.
  - Opening a message reads To, Cc and Bcc in the same `GetItem`, in both the MIME request and the fallback, with `message:ToRecipients`, `message:CcRecipients` and `message:BccRecipients`. Microsoft documents that a property that does not exist for an item is left out of the response, and Bcc is only there on mail the user sent or drafted. If the server answers `ErrorInvalidPropertyRequest`, `ErrorInvalidPropertyForOperation` or `ErrorSchemaValidation`, one more read without the recipient paths opens the message with no recipients. Reply, reply all and forward keep their own read (`composeSourcePaths`) and ask for no Bcc.
  - Looking up a legacy (`RoutingType="EX"`) recipient costs one `ResolveNames` call. One opened message makes at most 5 new lookups and spends at most 1 second on all of them, counted from when the recipients are mapped. An address the session already resolved costs none. Past either limit, and when a lookup fails, the entry keeps its name and has no address. A failed lookup is not remembered. The From and Sender lookups during sync have no such limit.
  - Writes:
    - Do **not** implement `receipt_safe_to_move` refusals on moves, deletes, or junk marking.
    - Accept all message-derived elements (`Message`, `MeetingRequest`, `MeetingResponse`, `MeetingCancellation`, `MeetingMessage`, `PostItem`) in write response decoders.
    - Read-state: batched `UpdateItem(SaveOnly, AlwaysOverwrite)`, setting `SuppressReadReceipts="true"` on `IsRead=true` (`>= 2013_SP1`), or pre-sending `CreateItem(SaveOnly, <t:SuppressReadReceipt>)` on `< 2013_SP1` when `0x0E07` bit `0x100` (`RN_PENDING`) is set.
    - Follow-up flags: single batched `UpdateItem(AlwaysOverwrite)` setting MAPI `0x1090` (`2`=Flagged, `1`=Complete + `0x1091`/task props) + `0x0E2B` + `Common/0x8530`, and using **`DeleteItemField`** to clear (`NotFlagged`).
    - `MoveItem` / `CopyItem` (`ReturnNewItemIds` iff `>= 2010_SP1`); `DeleteItem` (`SendToNone`, `AllOccurrences`, `SuppressReadReceipts` on `>= 2013`, `ErrorItemNotFound` treated as idempotent success); permanent delete is `DeleteItem DeleteType="HardDelete"` on every supported version and is the exception: `ErrorItemNotFound` is a definite failure (`ErrMessageChanged`), never a confirmed deletion; `MarkAsJunk` (`>= 2013`, optional `*ItemID` `MovedItemId`, `< 2013` fallback to `MoveItem`); `MarkAllItemsAsRead` (`>= 2013`, fallback `< 2013`).
    - Send / Reply / Forward / Drafts: RFC 5322/MIME via `CreateItem` (`SendAndSaveCopy` / `SendOnly` / `SaveOnly`), `SavedItemFolderId` without `ChangeKey`, BCC stripped from MIME and passed via `BccRecipients`, and MAPI `0x0E07` set on saved drafts (`9`) vs non-drafts (`1`/`0`).
- **Calendar**:
  - `FindItem` with `CalendarView` (+ automatic recursive `[start, end]` window splitting on `IncludesLastItemInRange == false` or `ErrorCalendarViewRangeTooBig`), plus `SyncFolderItems` / `GetItem` / `ModifiedOccurrences` primitives.
  - Windows <-> IANA timezone table with graceful fallback (`StartTimeZone.Id` -> `StartTimeZoneId` -> `EndTimeZone.Id` -> `EndTimeZoneId` -> UTC -> local TZ; never abort view over `"tzone://Microsoft/Utc"`, `"Customized Time Zone"`, or stray non-`CalendarItem` items).
  - Do not reject appointments when `IsOnlineMeeting` (or `IsAllDayEvent` / `IsMeeting` / `IsRecurring`) is omitted; default absent booleans to `false`.
  - Calendar discovery (issue #467): the primary calendar is the well-known `calendar` folder. Other calendars are the visible `<t:CalendarFolder>` (or `IPF.Appointment*`) folders of the `SyncFolderHierarchy` result, excluding any below Deleted Items or Junk Email (bounded, cycle-safe parent walk). `GetFolder` with `folder:EffectiveRights` (batches of 50) decides `canEdit`: only `CreateContents`, `Modify` and `Delete` all true allow it, and a missing answer is read-only. An error answer for one folder inside a successful response leaves out only that folder; a failure of any whole `GetFolder` request fails `ListCalendars` with no partial list, so the cached calendars, visibility choices and views are kept. A secondary calendar is read with the same `FindItem` + `CalendarView` on its `FolderId`; `ErrorFolderNotFound` and `ErrorCalendarFolderIsInvalidForCalendarView` mean the calendar is gone. Every create, recovery, load, update and delete on a secondary calendar returns `ErrUnsupportedOperation` before any request. Live Exchange behavior is unverified.
  - Do not unconditionally request `calendar:Recurrence` on `GetItem` without handling `ErrorCorruptData`.
  - Send SOAP `<t:TimeZoneContext>` + `<t:StartTimeZone>` / `<t:EndTimeZone>` (in `types.xsd` child order after `Start`/`End`/`Recurrence`) on `CreateItem` & `UpdateItem`.
- **Contacts & GAL primitives**:
  - `SyncFolderItems` (`contacts`) + `GetItem(BaseShape="Default")` with `IndexedFieldURI` (`contacts:EmailAddress`, `contacts:PhoneNumber`, `contacts:PhysicalAddress:*`) + `UpdateItem` (`SetItemField` / `DeleteItemField`) + `IsContactPhoto` attachment helpers.
  - `ResolveNames` (`SearchScope="ActiveDirectory"`, `ReturnFullContactData="true"`, `ContactDataShape="AllProperties"`, non-fatal `Warning`/`ErrorNameResolutionMultipleResults`, `SMTP:` prefix strip & `EX`→SMTP resolution), `ExpandDL` (`DLExpansion/Mailbox`), and `GetUserPhoto`.
