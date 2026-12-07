package mail

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	appmail "einfach-mail/internal/application/mail"
	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
	domainshared "einfach-mail/internal/domain/shared"
)

// ListMasterCategories returns the account's cached category catalog in the
// order the provider returned it. Stored rows are untrusted: one that no longer
// parses is appshared.ErrCacheInvalidData and never reaches the interface.
func (c *Cache) ListMasterCategories(ctx context.Context, accountID domainshared.AccountID) ([]domainmail.MasterCategory, error) {
	if err := c.checkAccount(accountID); err != nil {
		return nil, err
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(
		ctx,
		`SELECT category_id, display_name, color
		 FROM mail_master_categories
		 WHERE account_id = ?1
		 ORDER BY sort_order ASC, display_name ASC`,
		accountID.Value(),
	)
	if err != nil {
		return nil, mapStorageError("list master categories", err)
	}
	defer func() { _ = rows.Close() }()

	categories := []domainmail.MasterCategory{}
	for rows.Next() {
		var id, displayName, color string
		if err := rows.Scan(&id, &displayName, &color); err != nil {
			return nil, mapStorageError("scan master category", err)
		}
		category, err := decodeMasterCategory(id, displayName, color)
		if err != nil {
			return nil, err
		}
		categories = append(categories, category)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate master categories", err)
	}
	return categories, nil
}

// ReplaceMasterCategories replaces the account's category catalog in one
// transaction, keeping the order of categories. A list that repeats an
// identifier, holds a zero value, or is longer than
// domainmail.MaxMasterCategories is appshared.ErrCacheInvalidData and leaves the
// stored catalog alone.
func (c *Cache) ReplaceMasterCategories(
	ctx context.Context,
	accountID domainshared.AccountID,
	categories []domainmail.MasterCategory,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	if err := validateMasterCategories(categories); err != nil {
		return err
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM mail_master_categories WHERE account_id = ?1`, accountID.Value()); err != nil {
			return mapStorageError("clear master categories", err)
		}
		for order, category := range categories {
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO mail_master_categories (account_id, category_id, display_name, color, sort_order)
				 VALUES (?1, ?2, ?3, ?4, ?5)`,
				accountID.Value(),
				category.ID(),
				category.DisplayName().Value(),
				category.Color().WireName(),
				order,
			); err != nil {
				return mapStorageError("store master category", err)
			}
		}
		return nil
	})
}

func validateMasterCategories(categories []domainmail.MasterCategory) error {
	if len(categories) > domainmail.MaxMasterCategories {
		return appshared.ErrCacheInvalidData
	}
	seen := make(map[string]struct{}, len(categories))
	for _, category := range categories {
		if _, err := domainmail.NewMasterCategory(category.ID(), category.DisplayName(), category.Color()); err != nil {
			return appshared.ErrCacheInvalidData
		}
		if _, duplicate := seen[category.ID()]; duplicate {
			return appshared.ErrCacheInvalidData
		}
		seen[category.ID()] = struct{}{}
	}
	return nil
}

// decodeMasterCategory rebuilds a catalog entry from stored text. The name and
// color must already be in the form this package wrote, so a row another
// writer padded, recased, or damaged is refused rather than repaired.
func decodeMasterCategory(id, displayName, color string) (domainmail.MasterCategory, error) {
	name, err := domainmail.ParseCategoryName(displayName)
	if err != nil || name.Value() != displayName {
		return domainmail.MasterCategory{}, fmt.Errorf("invalid cached category name: %w", appshared.ErrCacheInvalidData)
	}
	parsed, ok := domainmail.ParseCategoryColor(color)
	if !ok || parsed.WireName() != color {
		return domainmail.MasterCategory{}, fmt.Errorf("invalid cached category color: %w", appshared.ErrCacheInvalidData)
	}
	category, err := domainmail.NewMasterCategory(id, name, parsed)
	if err != nil {
		return domainmail.MasterCategory{}, fmt.Errorf("invalid cached category id: %w", appshared.ErrCacheInvalidData)
	}
	return category, nil
}

// SetMessageCategories stores a confirmed category list and clears the folder
// write marker atomically. An empty list is stored as "[]", never NULL, so a
// message known to have no categories stays distinct from an unknown one.
func (c *Cache) SetMessageCategories(
	ctx context.Context,
	folder domainmail.FolderReference,
	messageID domainshared.MessageID,
	categories []domainmail.CategoryName,
) error {
	if err := c.checkFolder(folder); err != nil {
		return err
	}
	encoded, err := encodeCategories(domainshared.Some(categories))
	if err != nil {
		return err
	}

	return c.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(
			ctx,
			`UPDATE mail_messages SET categories_json = ?4
			 WHERE account_id = ?1 AND folder_id = ?2 AND message_id = ?3`,
			folder.AccountID().Value(),
			folder.FolderID().Value(),
			messageID.Value(),
			encoded,
		)
		if err != nil {
			return mapStorageError("update message categories", err)
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return mapStorageError("inspect updated category rows", err)
		}
		if affected == 0 {
			return appmail.ErrMessageNotCached
		}
		return deleteFolderWriteSyncRequirement(ctx, tx, folder)
	})
}

// encodeCategories returns the column value for categories: NULL for unknown,
// otherwise a JSON array of names. A list that is not already normalized is
// appshared.ErrCacheInvalidData, so the cache never stores what it would refuse
// to read.
func encodeCategories(categories domainshared.Option[[]domainmail.CategoryName]) (sql.NullString, error) {
	list, known := categories.Get()
	if !known {
		return sql.NullString{}, nil
	}
	normalized, err := domainmail.NormalizeCategories(list)
	if err != nil || len(normalized) != len(list) {
		return sql.NullString{}, appshared.ErrCacheInvalidData
	}
	names := make([]string, 0, len(normalized))
	for _, name := range normalized {
		names = append(names, name.Value())
	}
	encoded, err := json.Marshal(names)
	if err != nil {
		return sql.NullString{}, appshared.ErrCacheInvalidData
	}
	return sql.NullString{String: string(encoded), Valid: true}, nil
}

// decodeCategories reads the nullable category list. NULL is unknown and "[]"
// is known to be empty. Anything that is not a JSON array of distinct,
// valid, already trimmed names is a damaged cache.
func decodeCategories(col sql.NullString) (domainshared.Option[[]domainmail.CategoryName], error) {
	invalid := domainshared.None[[]domainmail.CategoryName]()
	if !col.Valid {
		return invalid, nil
	}
	var stored []string
	if err := json.Unmarshal([]byte(col.String), &stored); err != nil || stored == nil {
		return invalid, fmt.Errorf("invalid cached categories: %w", appshared.ErrCacheInvalidData)
	}
	names := make([]domainmail.CategoryName, 0, len(stored))
	for _, raw := range stored {
		name, err := domainmail.ParseCategoryName(raw)
		if err != nil || name.Value() != raw {
			return invalid, fmt.Errorf("invalid cached category name: %w", appshared.ErrCacheInvalidData)
		}
		names = append(names, name)
	}
	normalized, err := domainmail.NormalizeCategories(names)
	if err != nil || len(normalized) != len(names) {
		return invalid, fmt.Errorf("invalid cached categories: %w", appshared.ErrCacheInvalidData)
	}
	return domainshared.Some(normalized), nil
}
