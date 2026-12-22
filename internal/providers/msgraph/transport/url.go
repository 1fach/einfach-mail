package transport

import (
	"fmt"
	"net/netip"
	"net/url"
	"path"
	"strconv"
	"strings"
	"time"

	"einfach-mail/internal/domain/calendar"
	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
)

const (
	// GraphAPIPathPrefix is the mandatory Graph v1.0 path prefix for every authenticated request.
	GraphAPIPathPrefix = "/v1.0/"
	// FolderSelect is the Graph $select projection for folder listing and well-known folder lookup.
	FolderSelect = "id,displayName,isHidden,unreadItemCount"
	// FolderUnreadSelect is the Graph $select projection that reads one folder's unread count.
	FolderUnreadSelect = "unreadItemCount"
	// MessageSelect is the Graph $select projection for folder message delta sync.
	MessageSelect = "id,subject,from,sender,receivedDateTime,isRead,flag,bodyPreview,hasAttachments,importance,inferenceClassification,categories,isDraft"
	// MaxSearchLinkBytes bounds a message search continuation link. Real links
	// are a few hundred bytes; the cap keeps a bad server from making the
	// client hold or send an unbounded URL.
	MaxSearchLinkBytes = 8 << 10
	// SearchPageSize is the $top of one message search request.
	SearchPageSize = 50
	// ForwardSourceSelect is the Graph $select projection for verified plain-text forward source reads.
	ForwardSourceSelect = "id,from,toRecipients,ccRecipients,subject,sentDateTime,body"
	// ReplyContextSelect is the Graph $select projection for the addressing a reply all is computed from.
	ReplyContextSelect = "id,from,sender,replyTo,toRecipients,ccRecipients"
	// CalendarEventEditSelect is the Graph $select projection for versioned calendar event reads.
	CalendarEventEditSelect = "id,subject,location,start,end,isAllDay,originalStartTimeZone,originalEndTimeZone,type,isOrganizer,organizer,attendees,responseStatus,responseRequested,isCancelled,hideAttendees,isOnlineMeeting,isReminderOn,reminderMinutesBeforeStart,onlineMeetingProvider,seriesMasterId,recurrence,changeKey"
	// CalendarOnlineMeetingSupportSelect is the Graph $select projection that reads which online
	// meeting providers the user's primary calendar allows and which one it defaults to.
	CalendarOnlineMeetingSupportSelect = "allowedOnlineMeetingProviders,defaultOnlineMeetingProvider"
	// DraftEditSelect is the Graph $select projection for reading one draft for editing.
	DraftEditSelect = "id,subject,body,toRecipients,ccRecipients,bccRecipients,from,isDraft,hasAttachments,changeKey"
	// DraftOperationPropertyID names the extended property that tags a draft with the
	// operation ID of the request that created it. It lets a creation whose outcome is
	// unknown be found again without creating a second draft.
	DraftOperationPropertyID = "String {4c2a2922-972e-54f9-bf4a-21e6b6d66d82} Name EinfachMailDraftOperationId"
	// DraftLookupPageSize is the $top of the draft-by-operation lookup. Two results are
	// enough to tell a unique match from an ambiguous one.
	DraftLookupPageSize = 2
	// MaxCalendarDeltaURLBytes bounds calendar delta continuation and reset URLs.
	MaxCalendarDeltaURLBytes = 16 * 1024
	// MaxFolderDeltaURLBytes bounds folder hierarchy delta continuation URLs.
	MaxFolderDeltaURLBytes = 16 * 1024
	// MessageAttachmentsSelect is the Graph $select projection for listing message attachments.
	MessageAttachmentsSelect = "id,name,contentType,size,isInline"
	// MaxAttachmentUploadURLBytes bounds provider-supplied attachment upload session URLs.
	MaxAttachmentUploadURLBytes = 16 * 1024
)

// URL is a validated Microsoft Graph URL belonging to a configured Authority.
// All fmt formatting verbs print a redacted placeholder so tokens/cursors never appear in logs.
type URL struct {
	raw string
}

// Raw returns the exact validated URL string without normalization.
func (u URL) Raw() string {
	return u.raw
}

// Format prints a redacted representation for every fmt verb.
func (u URL) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "GraphURL(<redacted>)")
}

// String prevents accidental URL or cursor disclosure.
func (URL) String() string {
	return "GraphURL(<redacted>)"
}

// GoString prevents URL disclosure via %#v.
func (URL) GoString() string {
	return "GraphURL(<redacted>)"
}

// UploadSessionURL is a validated Microsoft Graph attachment upload session URL.
// It is distinct from URL so bearer tokens can never be attached to upload PUT/DELETE calls.
// All fmt verbs print a redacted placeholder.
type UploadSessionURL struct {
	raw string
}

// Raw returns the exact validated upload session URL string without normalization.
func (u UploadSessionURL) Raw() string {
	return u.raw
}

// Format prints a redacted representation for every fmt verb.
func (UploadSessionURL) Format(state fmt.State, _ rune) {
	shared.WriteFormatted(state, "GraphUploadSessionURL(<redacted>)")
}

// String prevents accidental upload URL or SAS token disclosure.
func (UploadSessionURL) String() string {
	return "GraphUploadSessionURL(<redacted>)"
}

// GoString prevents upload URL disclosure via %#v.
func (UploadSessionURL) GoString() string {
	return "GraphUploadSessionURL(<redacted>)"
}

type graphOrigin struct {
	scheme string
	host   string
	port   string
}

// Authority pins all Graph requests and opaque continuation/reset links to one validated origin.
type Authority struct {
	baseURL       *url.URL
	origin        graphOrigin
	allowLoopback bool
}

// NewAuthorityFromProfileEndpoint derives the production Microsoft Graph v1.0 Authority from
// a /v1.0/me endpoint, strictly requiring https://graph.microsoft.com:443.
func NewAuthorityFromProfileEndpoint(endpoint *url.URL) (Authority, error) {
	return newAuthorityFromProfileEndpoint(endpoint, false)
}

// NewLoopbackAuthorityFromProfileEndpoint derives an Authority for synthetic httptest fixtures
// bound to a literal loopback IP (127.0.0.1 or ::1). All subsequent links must still match
// the exact scheme, loopback IP, and port of endpoint.
func NewLoopbackAuthorityFromProfileEndpoint(endpoint *url.URL) (Authority, error) {
	return newAuthorityFromProfileEndpoint(endpoint, true)
}

func newAuthorityFromProfileEndpoint(endpoint *url.URL, allowLoopback bool) (Authority, error) {
	if endpoint == nil || endpoint.Path != "/v1.0/me" || endpoint.User != nil || endpoint.Fragment != "" {
		return Authority{}, ErrUnsafeLink
	}
	base := &url.URL{
		Scheme: endpoint.Scheme,
		Host:   endpoint.Host,
		Path:   GraphAPIPathPrefix,
	}
	if !isAllowedGraphOrigin(base, allowLoopback) {
		return Authority{}, ErrUnsafeLink
	}
	origin, err := originFromURL(base)
	if err != nil {
		return Authority{}, ErrUnsafeLink
	}
	return Authority{
		baseURL:       base,
		origin:        origin,
		allowLoopback: allowLoopback,
	}, nil
}

// ProfileURL validates endpoint against a.
func (a Authority) ProfileURL(endpoint *url.URL) (URL, error) {
	if endpoint == nil {
		return URL{}, ErrUnsafeLink
	}
	return a.OpaqueLink(endpoint.String())
}

// RootFoldersURL returns GET /v1.0/me/mailFolders?$select=...
func (a Authority) RootFoldersURL() (URL, error) {
	return a.buildURL("me/mailFolders", "$select="+url.QueryEscape(FolderSelect))
}

// FolderHierarchyRootURL returns GET /v1.0/me/mailFolders?includeHiddenFolders=true.
func (a Authority) FolderHierarchyRootURL() (URL, error) {
	return a.buildURL("me/mailFolders", "includeHiddenFolders=true")
}

// folderDeltaPath is the escaped path of every folder hierarchy delta request and link.
const folderDeltaPath = "/v1.0/me/mailFolders/delta"

// FolderDeltaURL returns GET /v1.0/me/mailFolders/delta, which starts a delta
// over the whole visible folder tree.
func (a Authority) FolderDeltaURL() (URL, error) {
	return a.buildURL("me/mailFolders/delta", "")
}

// FolderDeltaContinuationURL validates a folder delta @odata.nextLink or
// @odata.deltaLink: within the 16 KiB cap, on the pinned origin, at exactly the
// folder delta path, and carrying a query for the state token.
func (a Authority) FolderDeltaContinuationURL(raw string) (URL, error) {
	if len(raw) > MaxFolderDeltaURLBytes {
		return URL{}, ErrResponseTooLarge
	}
	link, err := a.OpaqueLink(raw)
	if err != nil {
		return URL{}, err
	}
	parsed, err := url.Parse(link.raw)
	if err != nil || parsed.EscapedPath() != folderDeltaPath || parsed.RawQuery == "" {
		return URL{}, ErrUnsafeLink
	}
	return link, nil
}

// FolderUnreadURL returns GET /v1.0/me/mailFolders/{id}?$select=unreadItemCount.
func (a Authority) FolderUnreadURL(folderID string) (URL, error) {
	p, err := folderItemRelPath(folderID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select="+FolderUnreadSelect)
}

// FolderCreateRootURL returns POST /v1.0/me/mailFolders.
func (a Authority) FolderCreateRootURL() (URL, error) {
	return a.buildURL("me/mailFolders", "")
}

// FolderRenameURL returns PATCH /v1.0/me/mailFolders/{id}.
func (a Authority) FolderRenameURL(folderID string) (URL, error) {
	p, err := folderItemRelPath(folderID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "")
}

// FolderMoveURL returns POST /v1.0/me/mailFolders/{id}/move.
func (a Authority) FolderMoveURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "move")
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "")
}

// FolderDeleteURL returns DELETE /v1.0/me/mailFolders/{id}.
func (a Authority) FolderDeleteURL(folderID string) (URL, error) {
	p, err := folderItemRelPath(folderID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "")
}

// WellKnownFolderURL returns GET /v1.0/me/mailFolders/{alias}?$select=...
func (a Authority) WellKnownFolderURL(kind mail.FolderKind) (URL, error) {
	alias, err := wellKnownFolderAlias(kind)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL("me/mailFolders/"+alias, "$select="+url.QueryEscape(FolderSelect))
}

// FolderKindURL returns GET /v1.0/me/mailFolders/{alias}?$select=id.
func (a Authority) FolderKindURL(kind mail.FolderKind) (URL, error) {
	alias, err := wellKnownFolderAlias(kind)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL("me/mailFolders/"+alias, "$select=id")
}

// ChildFoldersURL returns GET /v1.0/me/mailFolders/{id}/childFolders?$select=...
func (a Authority) ChildFoldersURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "childFolders")
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select="+url.QueryEscape(FolderSelect))
}

// FolderHierarchyChildrenURL returns GET /v1.0/me/mailFolders/{id}/childFolders?includeHiddenFolders=true.
func (a Authority) FolderHierarchyChildrenURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "childFolders")
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "includeHiddenFolders=true")
}

// FolderCreateChildURL returns POST /v1.0/me/mailFolders/{id}/childFolders.
func (a Authority) FolderCreateChildURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "childFolders")
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "")
}

// FolderMessageDeltaURL returns GET /v1.0/me/mailFolders/{id}/messages/delta?$select=...
func (a Authority) FolderMessageDeltaURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "messages/delta")
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select="+url.QueryEscape(MessageSelect))
}

// FolderUnreadMessagesURL returns GET /v1.0/me/mailFolders/{id}/messages?$filter=isRead eq false&...
func (a Authority) FolderUnreadMessagesURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "messages")
	if err != nil {
		return URL{}, err
	}
	q := "$filter=" + url.QueryEscape("isRead eq false") +
		"&$select=" + url.QueryEscape("id,isReadReceiptRequested") +
		"&$top=1000"
	return a.buildURL(p, q)
}

// FolderMessageIDsURL returns GET /v1.0/me/mailFolders/{id}/messages?$select=id&$top=100.
// It reads no message content and sends no $filter or $orderby.
func (a Authority) FolderMessageIDsURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "messages")
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select=id&$top=100")
}

// FolderEmptyMessageListURL returns
// GET /v1.0/me/mailFolders/{id}/messages?$select=id,isRead,isReadReceiptRequested&$top=100.
// It reads no message content and sends no $filter or $orderby; the empty
// preflight needs both receipt fields of every direct message.
func (a Authority) FolderEmptyMessageListURL(folderID string) (URL, error) {
	p, err := folderSubRelPath(folderID, "messages")
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select=id,isRead,isReadReceiptRequested&$top=100")
}

// FolderSearchMessagesURL returns
// GET /v1.0/me/mailFolders/{id}/messages?$search="<phrase>"&$select=...&$top=50.
//
// The user's text is always one KQL phrase: backslash and double quote are
// escaped with a backslash and the phrase is wrapped in double quotes, so
// operators such as OR, AND, from: and parentheses are literal words. The whole
// value is percent-encoded with %20 for space. The URL sends no $orderby,
// $filter or $skip: $search fixes the order, and paging follows only the
// opaque @odata.nextLink.
func (a Authority) FolderSearchMessagesURL(folderID string, query mail.SearchQuery) (URL, error) {
	if query.IsZero() {
		return URL{}, ErrInvalidRecord
	}
	p, err := folderSubRelPath(folderID, "messages")
	if err != nil {
		return URL{}, err
	}
	phrase := `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(query.Text()) + `"`
	q := "$search=" + strings.ReplaceAll(url.QueryEscape(phrase), "+", "%20") +
		"&$select=" + url.QueryEscape(MessageSelect) +
		"&$top=" + strconv.Itoa(SearchPageSize)
	return a.buildURL(p, q)
}

// TranslateExchangeIDsURL returns POST /v1.0/me/translateExchangeIds.
func (a Authority) TranslateExchangeIDsURL() (URL, error) {
	return a.buildURL("me/translateExchangeIds", "")
}

// BatchURL returns POST /v1.0/$batch.
func (a Authority) BatchURL() (URL, error) {
	return a.buildURL("$batch", "")
}

// MessageBatchUpdatePath returns the relative batch subrequest URL "/me/messages/{escaped-id}".
func (a Authority) MessageBatchUpdatePath(messageID string) (string, error) {
	p, err := messageItemRelPath(messageID)
	if err != nil {
		return "", err
	}
	return "/" + p, nil
}

// MessagePermanentDeleteBatchPath returns the relative batch subrequest URL
// "/me/messages/{escaped-id}/permanentDelete".
func (a Authority) MessagePermanentDeleteBatchPath(messageID string) (string, error) {
	p, err := a.MessageBatchUpdatePath(messageID)
	if err != nil {
		return "", err
	}
	return p + "/permanentDelete", nil
}

// MessageMoveBatchPath returns the relative batch subrequest URL
// "/me/messages/{escaped-id}/move".
func (a Authority) MessageMoveBatchPath(messageID string) (string, error) {
	p, err := a.MessageBatchUpdatePath(messageID)
	if err != nil {
		return "", err
	}
	return p + "/move", nil
}

// InferenceClassificationOverridesURL returns POST /v1.0/me/inferenceClassification/overrides.
func (a Authority) InferenceClassificationOverridesURL() (URL, error) {
	return a.buildURL("me/inferenceClassification/overrides", "")
}

// MasterCategoriesURL returns GET /v1.0/me/outlook/masterCategories with the
// fields the cache keeps. It is always v1.0, never beta.
func (a Authority) MasterCategoriesURL() (URL, error) {
	return a.buildURL("me/outlook/masterCategories", "$select=id,displayName,color")
}

// ContactsURL returns GET /v1.0/me/contacts selecting only the identifier, the
// display name and the mail addresses, 100 to a page. It is always v1.0, never
// beta, and never asks for phone numbers, street addresses, notes, photos or
// any other contact detail.
func (a Authority) ContactsURL() (URL, error) {
	return a.buildURL("me/contacts", "$select=id,displayName,emailAddresses&$top=100")
}

// MessageBodyURL returns GET /v1.0/me/messages/{id}?$select=body.
func (a Authority) MessageBodyURL(messageID string) (URL, error) {
	p, err := messageItemRelPath(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select=body")
}

// MessagesCreateURL returns POST /v1.0/me/messages, which creates a draft.
func (a Authority) MessagesCreateURL() (URL, error) {
	return a.buildURL("me/messages", "")
}

// ServerDraftURL returns GET /v1.0/me/messages/{id} with the draft projection and
// the operation tag expanded.
func (a Authority) ServerDraftURL(messageID string) (URL, error) {
	p, err := messageItemRelPath(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, draftReadQuery())
}

// FindDraftByOperationIDURL returns GET /v1.0/me/mailFolders/drafts/messages filtered to
// the draft tagged with operationID, at most DraftLookupPageSize results. The ID is parsed
// as a UUID and re-serialized, so no other text can reach the filter.
func (a Authority) FindDraftByOperationIDURL(operationID string) (URL, error) {
	id, err := shared.ParseUUID(operationID)
	if err != nil {
		return URL{}, ErrInvalidRecord
	}
	filter := "singleValueExtendedProperties/any(ep: ep/id eq '" + DraftOperationPropertyID +
		"' and ep/value eq '" + id.String() + "')"
	query := "$filter=" + escapeODataQuery(filter) +
		"&$top=" + strconv.Itoa(DraftLookupPageSize) + "&" + draftReadQuery()
	return a.buildURL("me/mailFolders/drafts/messages", query)
}

func draftReadQuery() string {
	expand := "singleValueExtendedProperties($filter=id eq '" + DraftOperationPropertyID + "')"
	return "$select=" + url.QueryEscape(DraftEditSelect) + "&$expand=" + escapeODataQuery(expand)
}

// escapeODataQuery escapes a query value, writing spaces as %20 as Graph documents.
func escapeODataQuery(value string) string {
	return strings.ReplaceAll(url.QueryEscape(value), "+", "%20")
}

// MessageUpdateURL returns PATCH /v1.0/me/messages/{id}.
func (a Authority) MessageUpdateURL(messageID string) (URL, error) {
	p, err := messageItemRelPath(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "")
}

// MessageMoveURL returns POST /v1.0/me/messages/{id}/move.
func (a Authority) MessageMoveURL(messageID string) (URL, error) {
	return a.messageActionURL(messageID, "move")
}

// MessageCopyURL returns POST /v1.0/me/messages/{id}/copy.
func (a Authority) MessageCopyURL(messageID string) (URL, error) {
	return a.messageActionURL(messageID, "copy")
}

// MessagePermanentDeleteURL returns POST /v1.0/me/messages/{id}/permanentDelete.
func (a Authority) MessagePermanentDeleteURL(messageID string) (URL, error) {
	return a.messageActionURL(messageID, "permanentDelete")
}

// MessageReplyURL returns POST /v1.0/me/messages/{id}/reply.
func (a Authority) MessageReplyURL(messageID string) (URL, error) {
	return a.messageActionURL(messageID, "reply")
}

// MessageForwardSourceURL returns GET /v1.0/me/messages/{id}?$select=...
func (a Authority) MessageForwardSourceURL(messageID string) (URL, error) {
	p, err := messageItemRelPath(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select="+url.QueryEscape(ForwardSourceSelect))
}

// MessageReplyContextURL returns GET /v1.0/me/messages/{id}?$select=...
func (a Authority) MessageReplyContextURL(messageID string) (URL, error) {
	p, err := messageItemRelPath(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select="+url.QueryEscape(ReplyContextSelect))
}

// MessageCreateReplyAllURL returns POST /v1.0/me/messages/{id}/createReplyAll.
func (a Authority) MessageCreateReplyAllURL(messageID string) (URL, error) {
	return a.messageActionURL(messageID, "createReplyAll")
}

// MessageCreateForwardURL returns POST /v1.0/me/messages/{id}/createForward.
func (a Authority) MessageCreateForwardURL(messageID string) (URL, error) {
	return a.messageActionURL(messageID, "createForward")
}

// MessageSendDraftURL returns POST /v1.0/me/messages/{id}/send.
func (a Authority) MessageSendDraftURL(messageID string) (URL, error) {
	return a.messageActionURL(messageID, "send")
}

// MessageAttachmentsURL returns GET /v1.0/me/messages/{id}/attachments?$select=id,name,contentType,size,isInline.
func (a Authority) MessageAttachmentsURL(messageID string) (URL, error) {
	escapedMsg, err := escapeStrictPathSegment(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL("me/messages/"+escapedMsg+"/attachments", "$select="+url.QueryEscape(MessageAttachmentsSelect))
}

// MessageAttachmentsCreateURL returns POST /v1.0/me/messages/{id}/attachments.
func (a Authority) MessageAttachmentsCreateURL(messageID string) (URL, error) {
	escapedMsg, err := escapeStrictPathSegment(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL("me/messages/"+escapedMsg+"/attachments", "")
}

// MessageAttachmentValueURL returns GET /v1.0/me/messages/{id}/attachments/{attId}/$value.
func (a Authority) MessageAttachmentValueURL(messageID, attachmentID string) (URL, error) {
	escapedMsg, err := escapeStrictPathSegment(messageID)
	if err != nil {
		return URL{}, err
	}
	escapedAtt, err := escapeStrictPathSegment(attachmentID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL("me/messages/"+escapedMsg+"/attachments/"+escapedAtt+"/$value", "")
}

// MessageAttachmentCreateUploadSessionURL returns POST /v1.0/me/messages/{id}/attachments/createUploadSession.
func (a Authority) MessageAttachmentCreateUploadSessionURL(messageID string) (URL, error) {
	escapedMsg, err := escapeStrictPathSegment(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL("me/messages/"+escapedMsg+"/attachments/createUploadSession", "")
}

var allowedUploadSessionDomains = []string{
	"graph.microsoft.com",
	"outlook.office.com",
	"outlook.office365.com",
	"outlook.com",
	"live.com",
	"1drv.com",
	"sharepoint.com",
}

// AttachmentUploadSessionURL validates a provider-supplied uploadUrl for large attachment
// chunk uploads without normalizing it. In loopback mode it pins exact a.origin; in
// production mode it requires HTTPS port 443 and a non-IP hostname matching the allowed
// Microsoft upload domains.
func (a Authority) AttachmentUploadSessionURL(raw string) (UploadSessionURL, error) {
	if raw == "" {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	if len(raw) > MaxAttachmentUploadURLBytes {
		return UploadSessionURL{}, ErrResponseTooLarge
	}
	if hasUserInfoSeparator(raw) {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Fragment != "" || parsed.Opaque != "" {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	if !hasSafeUploadPath(parsed) {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	if a.allowLoopback {
		origin, err := originFromURL(parsed)
		if err != nil || origin != a.origin {
			return UploadSessionURL{}, ErrUnsafeLink
		}
		return UploadSessionURL{raw: raw}, nil
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	if port := parsed.Port(); port != "" && port != "443" {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || strings.HasSuffix(host, ".") {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	if !isAllowedUploadSessionHost(host) {
		return UploadSessionURL{}, ErrUnsafeLink
	}
	return UploadSessionURL{raw: raw}, nil
}

func isAllowedUploadSessionHost(host string) bool {
	for _, domain := range allowedUploadSessionDomains {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func hasSafeUploadPath(u *url.URL) bool {
	escaped := u.EscapedPath()
	if !strings.HasPrefix(escaped, "/") {
		return false
	}
	for _, seg := range strings.Split(escaped, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func escapeStrictPathSegment(seg string) (string, error) {
	if seg == "" || seg == "." || seg == ".." {
		return "", ErrInvalidRecord
	}
	for _, r := range seg {
		if r < 0x20 || r == 0x7f || r == '/' || r == '\\' {
			return "", ErrInvalidRecord
		}
	}
	return url.PathEscape(seg), nil
}

// MailSendURL returns POST /v1.0/me/sendMail.
func (a Authority) MailSendURL() (URL, error) {
	return a.buildURL("me/sendMail", "")
}

// CalendarListSelect is the $select of the calendar list request. Color and
// hexColor are untrusted: the wire layer maps them to a closed token and never
// keeps the raw value.
const CalendarListSelect = "id,name,color,hexColor,isDefaultCalendar,canEdit"

// CalendarListPageSize is the $top of the calendar list request.
const CalendarListPageSize = 100

// CalendarsURL returns GET /v1.0/me/calendars?$select=...&$top=100.
func (a Authority) CalendarsURL() (URL, error) {
	return a.buildURL("me/calendars", "$select="+url.QueryEscape(CalendarListSelect)+"&$top="+strconv.Itoa(CalendarListPageSize))
}

// calendarViewDeltaPath returns the escaped path under /v1.0/ of a view's
// calendarView delta: the primary calendar's, or a secondary calendar's by id.
func calendarViewDeltaPath(view calendar.ViewReference) (string, error) {
	id, secondary := view.CalendarID().Get()
	if !secondary {
		return "me/calendarView/delta", nil
	}
	segment, err := escapeStrictPathSegment(id.Value())
	if err != nil {
		return "", err
	}
	return "me/calendars/" + segment + "/calendarView/delta", nil
}

// CalendarViewDeltaURL returns GET /v1.0/me/calendarView/delta?startDateTime=...&endDateTime=...
// for the primary calendar, or the same query on /v1.0/me/calendars/{id}/calendarView/delta
// for a secondary calendar.
func (a Authority) CalendarViewDeltaURL(view calendar.ViewReference) (URL, error) {
	viewRange := view.Range()
	start := formatRFC3339UTC(viewRange.Start())
	end := formatRFC3339UTC(viewRange.End())
	q := "startDateTime=" + url.QueryEscape(start) + "&endDateTime=" + url.QueryEscape(end)
	path, err := calendarViewDeltaPath(view)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(path, q)
}

// PrimaryCalendarEventsURL returns POST /v1.0/me/calendar/events.
func (a Authority) PrimaryCalendarEventsURL() (URL, error) {
	return a.buildURL("me/calendar/events", "")
}

// PrimaryCalendarOnlineMeetingSupportURL returns
// GET /v1.0/me/calendar?$select=allowedOnlineMeetingProviders,defaultOnlineMeetingProvider.
func (a Authority) PrimaryCalendarOnlineMeetingSupportURL() (URL, error) {
	return a.buildURL("me/calendar", "$select="+url.QueryEscape(CalendarOnlineMeetingSupportSelect))
}

// CalendarEventURL returns /v1.0/me/events/{id}.
func (a Authority) CalendarEventURL(eventID string) (URL, error) {
	p, err := eventItemRelPath(eventID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "")
}

// CalendarEventResponseURL returns POST /v1.0/me/events/{id}/{accept|tentativelyAccept|decline}.
// It returns ErrUnsafeLink for an unknown action.
func (a Authority) CalendarEventResponseURL(eventID string, action calendar.MeetingResponseAction) (URL, error) {
	if !action.Valid() {
		return URL{}, ErrUnsafeLink
	}
	p, err := eventItemRelPath(eventID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p+"/"+action.ActionPath(), "")
}

// VersionedCalendarEventURL returns GET /v1.0/me/events/{id}?$select=...
func (a Authority) VersionedCalendarEventURL(eventID string) (URL, error) {
	p, err := eventItemRelPath(eventID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p, "$select="+url.QueryEscape(CalendarEventEditSelect))
}

// OpaqueLink validates a provider-supplied @odata.nextLink or @odata.deltaLink against a
// without normalizing the link string.
func (a Authority) OpaqueLink(raw string) (URL, error) {
	// Boundary cases: empty string, userinfo with '@', http scheme on production host,
	// spoofed host or port, fragment, path outside /v1.0/ or /v1.0/../ traversal.
	if raw == "" || hasUserInfoSeparator(raw) {
		return URL{}, ErrUnsafeLink
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return URL{}, ErrUnsafeLink
	}
	if err := a.validateParsedURL(parsed); err != nil {
		return URL{}, err
	}
	return URL{raw: raw}, nil
}

// SearchOpaqueLink validates a message search @odata.nextLink within
// MaxSearchLinkBytes, checking the length before anything parses the link.
func (a Authority) SearchOpaqueLink(raw string) (URL, error) {
	if len(raw) > MaxSearchLinkBytes {
		return URL{}, ErrResponseTooLarge
	}
	return a.OpaqueLink(raw)
}

// CalendarDeltaOpaqueLink validates a calendar delta continuation link within the 16 KiB cap.
func (a Authority) CalendarDeltaOpaqueLink(raw string) (URL, error) {
	if len(raw) > MaxCalendarDeltaURLBytes {
		return URL{}, ErrResponseTooLarge
	}
	return a.OpaqueLink(raw)
}

// CalendarDeltaContinuationURL validates a calendar delta link, a stored cursor or a
// provider next or delta link, within the 16 KiB cap. The link must name the delta path of
// view's own calendar and carry a query, so a cursor of one calendar can never be followed
// for another. The path is compared decoded, which tolerates how the provider escapes an id,
// and a secondary calendar may be named as calendars/{id} or as the OData key calendars('{id}').
func (a Authority) CalendarDeltaContinuationURL(view calendar.ViewReference, raw string) (URL, error) {
	link, err := a.CalendarDeltaOpaqueLink(raw)
	if err != nil {
		return URL{}, err
	}
	parsed, err := url.Parse(link.raw)
	if err != nil || parsed.RawQuery == "" {
		return URL{}, ErrUnsafeLink
	}
	if err := requireCalendarDeltaPath(view, parsed); err != nil {
		return URL{}, err
	}
	return link, nil
}

func requireCalendarDeltaPath(view calendar.ViewReference, parsed *url.URL) error {
	relative, err := calendarViewDeltaPath(view)
	if err != nil {
		return ErrUnsafeLink
	}
	expected, err := url.PathUnescape(GraphAPIPathPrefix + relative)
	if err != nil {
		return ErrUnsafeLink
	}
	if parsed.Path == expected {
		return nil
	}
	// Graph names a secondary calendar in its own links with the OData key form
	// calendars('<id>'), where a quote inside the id is doubled.
	if id, secondary := view.CalendarID().Get(); secondary {
		odata := GraphAPIPathPrefix + "me/calendars('" + strings.ReplaceAll(id.Value(), "'", "''") + "')/calendarView/delta"
		if parsed.Path == odata {
			return nil
		}
	}
	return ErrUnsafeLink
}

// CalendarDeltaResetLink validates a 410 Gone or syncStateNotFound Location header against
// the configured authority, the delta path of view's own calendar, the view's exact range
// bounds, and a single empty $deltatoken parameter.
func (a Authority) CalendarDeltaResetLink(view calendar.ViewReference, location string) (URL, error) {
	viewRange := view.Range()
	resetLink, err := a.CalendarDeltaOpaqueLink(location)
	if err != nil {
		return URL{}, err
	}
	parsed, err := url.Parse(resetLink.raw)
	if err != nil {
		return URL{}, ErrUnsafeLink
	}
	if parsed.RawQuery == "" {
		return URL{}, ErrUnsafeLink
	}
	if err := requireCalendarDeltaPath(view, parsed); err != nil {
		return URL{}, err
	}
	pairs, err := parseStrictQueryPairs(parsed.RawQuery)
	if err != nil {
		return URL{}, ErrUnsafeLink
	}

	expectedStart := formatRFC3339UTC(viewRange.Start())
	expectedEnd := formatRFC3339UTC(viewRange.End())
	var hasStart, hasEnd, hasEmptyDeltaToken bool
	for _, pair := range pairs {
		switch pair.name {
		case "startDateTime":
			if hasStart || pair.value != expectedStart {
				return URL{}, ErrUnsafeLink
			}
			hasStart = true
		case "endDateTime":
			if hasEnd || pair.value != expectedEnd {
				return URL{}, ErrUnsafeLink
			}
			hasEnd = true
		case "$deltatoken":
			if hasEmptyDeltaToken || pair.value != "" {
				return URL{}, ErrUnsafeLink
			}
			hasEmptyDeltaToken = true
		default:
			return URL{}, ErrUnsafeLink
		}
	}
	if !hasStart || !hasEnd || !hasEmptyDeltaToken {
		return URL{}, ErrUnsafeLink
	}
	return resetLink, nil
}

// MessageDeltaResetLink validates a 410 Gone Location header for a folder message delta request
// against the configured authority, exact folder delta path, empty $deltatoken, and exact $select.
func (a Authority) MessageDeltaResetLink(folderID string, location string) (URL, error) {
	resetLink, err := a.OpaqueLink(location)
	if err != nil {
		return URL{}, err
	}
	expectedURL, err := a.FolderMessageDeltaURL(folderID)
	if err != nil {
		return URL{}, err
	}
	parsedReset, err := url.Parse(resetLink.raw)
	if err != nil {
		return URL{}, ErrUnsafeLink
	}
	parsedExpected, err := url.Parse(expectedURL.raw)
	if err != nil {
		return URL{}, ErrUnsafeLink
	}
	if parsedReset.EscapedPath() != parsedExpected.EscapedPath() || parsedReset.RawQuery == "" {
		return URL{}, ErrUnsafeLink
	}
	pairs, err := parseStrictQueryPairs(parsedReset.RawQuery)
	if err != nil {
		return URL{}, ErrUnsafeLink
	}

	var hasEmptyDeltaToken, hasSelect bool
	for _, pair := range pairs {
		switch pair.name {
		case "$deltatoken":
			if hasEmptyDeltaToken || pair.value != "" {
				return URL{}, ErrUnsafeLink
			}
			hasEmptyDeltaToken = true
		case "$select":
			if hasSelect || pair.value != MessageSelect {
				return URL{}, ErrUnsafeLink
			}
			hasSelect = true
		default:
			return URL{}, ErrUnsafeLink
		}
	}
	if !hasEmptyDeltaToken || !hasSelect {
		return URL{}, ErrUnsafeLink
	}
	return resetLink, nil
}

func (a Authority) messageActionURL(messageID, action string) (URL, error) {
	p, err := messageItemRelPath(messageID)
	if err != nil {
		return URL{}, err
	}
	return a.buildURL(p+"/"+action, "")
}

func (a Authority) buildURL(escapedRelPath string, rawQuery string) (URL, error) {
	if a.baseURL == nil {
		return URL{}, ErrUnsafeLink
	}
	raw := a.baseURL.Scheme + "://" + a.baseURL.Host + GraphAPIPathPrefix + escapedRelPath
	if rawQuery != "" {
		raw += "?" + rawQuery
	}
	return a.OpaqueLink(raw)
}

func (a Authority) validateParsedURL(u *url.URL) error {
	if u.User != nil || u.Fragment != "" {
		return ErrUnsafeLink
	}
	if !isSafeGraphPath(u.EscapedPath()) {
		return ErrUnsafeLink
	}
	if !isAllowedGraphOrigin(u, a.allowLoopback) {
		return ErrUnsafeLink
	}
	origin, err := originFromURL(u)
	if err != nil || origin != a.origin {
		return ErrUnsafeLink
	}
	return nil
}

func isSafeGraphPath(escapedPath string) bool {
	if !strings.HasPrefix(escapedPath, GraphAPIPathPrefix) {
		return false
	}
	for _, seg := range strings.Split(escapedPath, "/") {
		if seg == ".." || seg == "." {
			return false
		}
	}
	cleaned := path.Clean(escapedPath)
	return cleaned == "/v1.0" || strings.HasPrefix(cleaned, GraphAPIPathPrefix)
}

func originFromURL(u *url.URL) (graphOrigin, error) {
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return graphOrigin{}, ErrUnsafeLink
	}
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		case "http":
			port = "80"
		default:
			return graphOrigin{}, ErrUnsafeLink
		}
	}
	return graphOrigin{
		scheme: strings.ToLower(u.Scheme),
		host:   host,
		port:   port,
	}, nil
}

func isAllowedGraphOrigin(u *url.URL, allowLoopback bool) bool {
	origin, err := originFromURL(u)
	if err != nil {
		return false
	}
	if origin.scheme == "https" && origin.host == "graph.microsoft.com" && origin.port == "443" {
		return true
	}
	if !allowLoopback {
		return false
	}
	if origin.scheme != "https" && origin.scheme != "http" {
		return false
	}
	addr, err := netip.ParseAddr(origin.host)
	return err == nil && addr.IsLoopback() && u.Port() != ""
}

func hasUserInfoSeparator(rawURL string) bool {
	_, rest, ok := strings.Cut(rawURL, "://")
	if !ok {
		return false
	}
	authority := rest
	if idx := strings.IndexAny(rest, "/?#"); idx >= 0 {
		authority = rest[:idx]
	}
	return strings.Contains(authority, "@")
}

type queryPair struct {
	name  string
	value string
}

func parseStrictQueryPairs(rawQuery string) ([]queryPair, error) {
	parts := strings.Split(rawQuery, "&")
	pairs := make([]queryPair, 0, len(parts))
	for _, part := range parts {
		if !strings.Contains(part, "=") || !hasValidPercentEncoding(part) {
			return nil, ErrUnsafeLink
		}
		rawName, rawVal, _ := strings.Cut(part, "=")
		name, err := url.QueryUnescape(rawName)
		if err != nil {
			return nil, ErrUnsafeLink
		}
		val, err := url.QueryUnescape(rawVal)
		if err != nil {
			return nil, ErrUnsafeLink
		}
		pairs = append(pairs, queryPair{name: name, value: val})
	}
	return pairs, nil
}

func hasValidPercentEncoding(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '%' {
			continue
		}
		if i+2 >= len(s) || !isHexDigit(s[i+1]) || !isHexDigit(s[i+2]) {
			return false
		}
		i += 2
	}
	return true
}

func isHexDigit(b byte) bool {
	return (b >= '0' && b <= '9') || (b >= 'a' && b <= 'f') || (b >= 'A' && b <= 'F')
}

func wellKnownFolderAlias(kind mail.FolderKind) (string, error) {
	switch kind {
	case mail.FolderKindInbox:
		return "inbox", nil
	case mail.FolderKindSentItems:
		return "sentitems", nil
	case mail.FolderKindDrafts:
		return "drafts", nil
	case mail.FolderKindArchive:
		return "archive", nil
	case mail.FolderKindDeletedItems:
		return "deleteditems", nil
	case mail.FolderKindJunkEmail:
		return "junkemail", nil
	default:
		return "", ErrInvalidRecord
	}
}

func folderItemRelPath(folderID string) (string, error) {
	if folderID == "" {
		return "", ErrInvalidRecord
	}
	return "me/mailFolders/" + url.PathEscape(folderID), nil
}

func folderSubRelPath(folderID, tail string) (string, error) {
	base, err := folderItemRelPath(folderID)
	if err != nil {
		return "", err
	}
	return base + "/" + tail, nil
}

func messageItemRelPath(messageID string) (string, error) {
	if messageID == "" {
		return "", ErrInvalidRecord
	}
	return "me/messages/" + url.PathEscape(messageID), nil
}

func eventItemRelPath(eventID string) (string, error) {
	if eventID == "" {
		return "", ErrInvalidRecord
	}
	return "me/events/" + url.PathEscape(eventID), nil
}

func formatRFC3339UTC(t time.Time) string {
	return t.UTC().Format(time.RFC3339Nano)
}
