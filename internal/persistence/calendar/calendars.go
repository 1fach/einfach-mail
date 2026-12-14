package calendar

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
)

// ListCalendars returns the account's cached calendars, primary first and then
// by provider order. Every row is validated again: a damaged row, an invalid
// color, or too many calendars returns appshared.ErrCacheInvalidData.
func (c *Cache) ListCalendars(
	ctx context.Context,
	accountID domainshared.AccountID,
) ([]domaincalendar.Calendar, error) {
	if err := c.checkAccount(accountID); err != nil {
		return nil, err
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(
		ctx,
		`SELECT calendar_id, name, color, is_primary, can_edit, visible, sort_order
		 FROM calendars
		 WHERE account_id = ?1
		 ORDER BY is_primary DESC, sort_order ASC, name ASC, calendar_id ASC`,
		accountID.Value(),
	)
	if err != nil {
		return nil, mapStorageError("list cached calendars", err)
	}
	defer func() { _ = rows.Close() }()

	calendars := []domaincalendar.Calendar{}
	for rows.Next() {
		var (
			id, name, color                        string
			isPrimary, canEdit, visible, sortOrder int64
		)
		if err := rows.Scan(&id, &name, &color, &isPrimary, &canEdit, &visible, &sortOrder); err != nil {
			return nil, mapStorageError("scan cached calendar", err)
		}
		calendar, err := decodeCalendar(accountID, id, name, color, isPrimary, canEdit, visible, sortOrder)
		if err != nil {
			return nil, err
		}
		calendars = append(calendars, calendar)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate cached calendars", err)
	}
	if err := domaincalendar.ValidateCalendarList(accountID, calendars); err != nil {
		return nil, appshared.ErrCacheInvalidData
	}
	return calendars, nil
}

func decodeCalendar(
	accountID domainshared.AccountID,
	id, name, color string,
	isPrimary, canEdit, visible, sortOrder int64,
) (domaincalendar.Calendar, error) {
	calendarID, err := domaincalendar.NewCalendarID(id)
	if err != nil {
		return domaincalendar.Calendar{}, appshared.ErrCacheInvalidData
	}
	parsed, ok := domaincalendar.ParseCalendarColor(color)
	if !ok || parsed.String() != color {
		return domaincalendar.Calendar{}, appshared.ErrCacheInvalidData
	}
	if !isBool(isPrimary) || !isBool(canEdit) || !isBool(visible) || sortOrder < 0 || sortOrder > int64(int(^uint(0)>>1)) {
		return domaincalendar.Calendar{}, appshared.ErrCacheInvalidData
	}
	calendar, err := domaincalendar.NewCalendar(domaincalendar.CalendarInput{
		AccountID: accountID,
		ID:        calendarID,
		Name:      name,
		Color:     parsed,
		IsPrimary: isPrimary == 1,
		CanEdit:   canEdit == 1,
		Visible:   visible == 1,
		SortOrder: int(sortOrder),
	})
	if err != nil || calendar.Name() != name {
		return domaincalendar.Calendar{}, appshared.ErrCacheInvalidData
	}
	return calendar, nil
}

func isBool(value int64) bool { return value == 0 || value == 1 }

func boolToInt(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

// ReplaceCalendars stores a discovered calendar list atomically. A calendar
// that is already cached keeps the user's visibility; a new one is shown. The
// cached views of secondary calendars that are no longer listed are deleted
// with their events and series. Primary views are never pruned.
func (c *Cache) ReplaceCalendars(
	ctx context.Context,
	accountID domainshared.AccountID,
	calendars []domaincalendar.Calendar,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	if err := domaincalendar.ValidateCalendarList(accountID, calendars); err != nil {
		return fmt.Errorf("%w: %w", appshared.ErrCacheInvalidData, err)
	}
	return c.withTx(ctx, func(tx *sql.Tx) error {
		account := accountID.Value()
		visible, err := cachedCalendarVisibility(ctx, tx, account)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM calendars WHERE account_id = ?1`, account); err != nil {
			return mapStorageError("clear cached calendars", err)
		}
		secondaryIDs := make([]any, 0, len(calendars))
		for _, cal := range calendars {
			shown, known := visible[cal.ID().Value()]
			if !known {
				shown = true
			}
			if _, err := tx.ExecContext(
				ctx,
				`INSERT INTO calendars (
					account_id, calendar_id, name, color, is_primary, can_edit, visible, sort_order
				) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8)`,
				account, cal.ID().Value(), cal.Name(), cal.Color().String(),
				boolToInt(cal.IsPrimary()), boolToInt(cal.CanEdit()), boolToInt(shown), cal.SortOrder(),
			); err != nil {
				return mapStorageError("store cached calendar", err)
			}
			if !cal.IsPrimary() {
				secondaryIDs = append(secondaryIDs, cal.ID().Value())
			}
		}
		return pruneSecondaryViews(ctx, tx, account, secondaryIDs)
	})
}

func cachedCalendarVisibility(ctx context.Context, exec sqlExecutor, account string) (map[string]bool, error) {
	rows, err := exec.QueryContext(ctx, `SELECT calendar_id, visible FROM calendars WHERE account_id = ?1`, account)
	if err != nil {
		return nil, mapStorageError("read cached calendar visibility", err)
	}
	defer func() { _ = rows.Close() }()
	visible := map[string]bool{}
	for rows.Next() {
		var (
			id    string
			shown int64
		)
		if err := rows.Scan(&id, &shown); err != nil {
			return nil, mapStorageError("scan cached calendar visibility", err)
		}
		if !isBool(shown) {
			return nil, appshared.ErrCacheInvalidData
		}
		visible[id] = shown == 1
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate cached calendar visibility", err)
	}
	return visible, nil
}

// pruneSecondaryViews deletes the cached views of secondary calendars outside
// keep. The foreign keys of the child tables cascade to events, series, and
// snapshots. The primary calendar's views have an empty calendar_id and stay.
func pruneSecondaryViews(ctx context.Context, exec sqlExecutor, account string, keep []any) error {
	query := `DELETE FROM calendar_view_sync_state WHERE account_id = ?1 AND calendar_id <> ''`
	args := append([]any{account}, keep...)
	if len(keep) > 0 {
		placeholders := make([]string, len(keep))
		for i := range keep {
			placeholders[i] = fmt.Sprintf("?%d", i+2)
		}
		query += ` AND calendar_id NOT IN (` + strings.Join(placeholders, ", ") + `)`
	}
	if _, err := exec.ExecContext(ctx, query, args...); err != nil {
		return mapStorageError("remove views of deleted calendars", err)
	}
	return nil
}

// SetCalendarVisible stores the user's visibility choice. It returns
// appcalendar.ErrCalendarNotFound when the calendar is not cached.
func (c *Cache) SetCalendarVisible(
	ctx context.Context,
	accountID domainshared.AccountID,
	calendarID domaincalendar.CalendarID,
	visible bool,
) error {
	if err := c.checkAccount(accountID); err != nil {
		return err
	}
	db, err := c.db()
	if err != nil {
		return err
	}
	res, err := db.ExecContext(
		ctx,
		`UPDATE calendars SET visible = ?3 WHERE account_id = ?1 AND calendar_id = ?2`,
		accountID.Value(), calendarID.Value(), boolToInt(visible),
	)
	if err != nil {
		return mapStorageError("set calendar visibility", err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return mapStorageError("inspect calendar visibility rows", err)
	}
	if affected == 0 {
		return appcalendar.ErrCalendarNotFound
	}
	return nil
}
