package wire

import (
	"context"
	"encoding/json"

	"einfach-mail/internal/domain/mail"
	"einfach-mail/internal/domain/shared"
	"einfach-mail/internal/providers/msgraph/auth"
	"einfach-mail/internal/providers/msgraph/transport"
)

// MaxMasterCategoryPages bounds the pages read for the category catalog. The
// catalog holds at most mail.MaxMasterCategories entries, so a long chain of
// pages is a misbehaving server.
const MaxMasterCategoryPages = 10

// wireMasterCategory keeps every field raw so one malformed entry can be
// skipped without failing the whole catalog.
type wireMasterCategory struct {
	ID          json.RawMessage `json:"id"`
	DisplayName json.RawMessage `json:"displayName"`
	Color       json.RawMessage `json:"color"`
}

// ListMasterCategories reads GET /v1.0/me/outlook/masterCategories.
//
// An entry with no usable id or name is skipped, a repeated name or id keeps its
// first entry, and a color that is not none or a preset becomes none. It
// returns transport.ErrPaginationLimitExceeded when the catalog has more than
// MaxMasterCategoryPages pages or mail.MaxMasterCategories entries.
func (a *API) ListMasterCategories(ctx context.Context, token *auth.AccessToken) ([]mail.MasterCategory, error) {
	next, err := a.authority.MasterCategoriesURL()
	if err != nil {
		return nil, err
	}
	traversal := newPageTraversal(a, transport.ReadMasterCategories, token)
	traversal.budget.maxPages = MaxMasterCategoryPages
	seen := map[string]struct{}{}
	seenIDs := map[string]struct{}{}
	entries := 0
	catalog := []mail.MasterCategory{}
	for {
		if _, dup := seen[next.Raw()]; dup {
			return nil, transport.ErrUnsafeLink
		}
		seen[next.Raw()] = struct{}{}

		page, err := loadPage[wireMasterCategory](ctx, traversal, next)
		if err != nil {
			return nil, err
		}
		entries += len(page.Value)
		if entries > mail.MaxMasterCategories {
			return nil, transport.ErrPaginationLimitExceeded
		}
		for _, entry := range page.Value {
			category, ok := entry.toDomain()
			if !ok || catalogHasName(catalog, category.DisplayName()) {
				continue
			}
			if _, dup := seenIDs[category.ID()]; dup {
				continue
			}
			seenIDs[category.ID()] = struct{}{}
			catalog = append(catalog, category)
		}
		if page.NextLink == nil {
			return catalog, nil
		}
		if next, err = a.authority.OpaqueLink(*page.NextLink); err != nil {
			return nil, err
		}
	}
}

func (w wireMasterCategory) toDomain() (mail.MasterCategory, bool) {
	var id, displayName string
	if json.Unmarshal(w.ID, &id) != nil || json.Unmarshal(w.DisplayName, &displayName) != nil {
		return mail.MasterCategory{}, false
	}
	name, err := mail.ParseCategoryName(displayName)
	if err != nil {
		return mail.MasterCategory{}, false
	}
	color := mail.CategoryColorNone
	var rawColor string
	if json.Unmarshal(w.Color, &rawColor) == nil {
		if parsed, ok := mail.ParseCategoryColor(rawColor); ok {
			color = parsed
		}
	}
	category, err := mail.NewMasterCategory(id, name, color)
	return category, err == nil
}

func catalogHasName(catalog []mail.MasterCategory, name mail.CategoryName) bool {
	for _, existing := range catalog {
		if existing.DisplayName().EqualFold(name) {
			return true
		}
	}
	return false
}

// parseCategoryList reads a JSON array of valid category names. Anything else,
// including a null element, a name Graph would refuse, or more than
// mail.MaxMessageCategories distinct names, reports false.
func parseCategoryList(raw []*string) ([]mail.CategoryName, bool) {
	names := make([]mail.CategoryName, 0, len(raw))
	for _, value := range raw {
		if value == nil {
			return nil, false
		}
		name, err := mail.ParseCategoryName(*value)
		if err != nil {
			return nil, false
		}
		names = append(names, name)
	}
	normalized, err := mail.NormalizeCategories(names)
	return normalized, err == nil
}

// applyCategoriesField leaves the categories unchanged when Graph omits them.
// An array of valid names is the known list, and an empty array is known to be
// empty. Null or anything else makes the list unknown, never empty.
func applyCategoriesField(categories Field[json.RawMessage], patch *mail.MessageMetadataPatch) {
	if categories.State == FieldMissing {
		return
	}
	var raw []*string
	if categories.State == FieldValue && json.Unmarshal(categories.Value, &raw) == nil && raw != nil {
		if names, ok := parseCategoryList(raw); ok {
			patch.SetCategories(shared.Some(names))
			return
		}
	}
	patch.SetCategories(shared.None[[]mail.CategoryName]())
}

// SetMessageCategories sends a single PATCH {"categories":[...]} and confirms
// the echoed list. It never retries.
func (a *API) SetMessageCategories(
	ctx context.Context,
	messageID shared.MessageID,
	requested []mail.CategoryName,
	token *auth.AccessToken,
) ([]mail.CategoryName, error) {
	payload, err := CategoriesPatchBody(requested)
	if err != nil {
		return nil, err
	}
	target, err := a.authority.MessageUpdateURL(messageID.Value())
	if err != nil {
		return nil, err
	}
	body, err := a.transport.PatchJSON(ctx, transport.PatchJSONRequest{
		Operation: transport.PatchMessageUpdate,
		URL:       target,
		Body:      payload,
	}, token)
	if err != nil {
		return nil, err
	}
	return ConfirmCategoriesResponse(body, requested)
}

// CategoriesPatchBody encodes the PATCH body that replaces a message's
// categories. An empty list is sent as [], which clears them, never as null.
func CategoriesPatchBody(categories []mail.CategoryName) ([]byte, error) {
	normalized, err := mail.NormalizeCategories(categories)
	if err != nil {
		return nil, transport.ErrInvalidRecord
	}
	values := make([]string, 0, len(normalized))
	for _, name := range normalized {
		values = append(values, name.Value())
	}
	return json.Marshal(struct {
		Categories []string `json:"categories"`
	}{values})
}

// ConfirmCategoriesResponse verifies Graph's PATCH response echoes the
// requested categories, ignoring case, order and duplicates. A missing, null,
// malformed or different list is an unknown outcome.
func ConfirmCategoriesResponse(raw []byte, requested []mail.CategoryName) ([]mail.CategoryName, error) {
	var resp struct {
		Categories *[]*string `json:"categories"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil || resp.Categories == nil {
		return nil, transport.ErrMessageUpdateOutcomeUnknown
	}
	echoed, ok := parseCategoryList(*resp.Categories)
	if !ok || !mail.EqualCategorySetsCaseInsensitive(echoed, requested) {
		return nil, transport.ErrMessageUpdateOutcomeUnknown
	}
	return echoed, nil
}
