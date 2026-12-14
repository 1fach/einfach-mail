// Package calendar implements the encrypted SQLite CalendarCache repository over store.AccountDB.
package calendar

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	appcalendar "einfach-mail/internal/application/calendar"
	appshared "einfach-mail/internal/application/shared"
	domaincalendar "einfach-mail/internal/domain/calendar"
	domainshared "einfach-mail/internal/domain/shared"
	"einfach-mail/internal/persistence/store"
)

var _ appcalendar.CalendarCache = (*Cache)(nil)

const (
	unixEpochJulianDay int64 = 2440588
	secondsPerDay      int64 = 86400
	// Restrict Julian days to valid proleptic Gregorian years 0001..9999.
	minJulianDay int64 = 1721426
	maxJulianDay int64 = 5373484
)

// Cache implements appcalendar.CalendarCache over a single account's encrypted SQLite handle.
type Cache struct {
	accountDB *store.AccountDB
}

// NewCache constructs a CalendarCache bound to accountDB.
func NewCache(accountDB *store.AccountDB) (*Cache, error) {
	if accountDB == nil {
		return nil, fmt.Errorf("nil account database: %w", appshared.ErrCacheUnavailable)
	}
	return &Cache{accountDB: accountDB}, nil
}

type calendarScope struct {
	startSeconds        int64
	startNanoseconds    int64
	endSeconds          int64
	endNanoseconds      int64
	localStartJulianDay int64
	localEndJulianDay   int64
	// calendarID is empty for the primary calendar.
	calendarID string
}

func scopeFromView(view domaincalendar.ViewReference) calendarScope {
	r := view.Range()
	var calendarID string
	if id, ok := view.CalendarID().Get(); ok {
		calendarID = id.Value()
	}
	startSec, startNano := store.TimeToParts(r.Start())
	endSec, endNano := store.TimeToParts(r.End())
	return calendarScope{
		startSeconds:        startSec,
		startNanoseconds:    startNano,
		endSeconds:          endSec,
		endNanoseconds:      endNano,
		localStartJulianDay: dateToJulianDay(r.StartDate()),
		localEndJulianDay:   dateToJulianDay(r.EndDateExclusive()),
		calendarID:          calendarID,
	}
}

func (s calendarScope) viewRange() (domaincalendar.ViewRange, error) {
	start, err := store.TimeFromParts(s.startSeconds, s.startNanoseconds)
	if err != nil {
		return domaincalendar.ViewRange{}, mapStorageError("decode view start", err)
	}
	end, err := store.TimeFromParts(s.endSeconds, s.endNanoseconds)
	if err != nil {
		return domaincalendar.ViewRange{}, mapStorageError("decode view end", err)
	}
	startDate, err := julianDayToDate(s.localStartJulianDay)
	if err != nil {
		return domaincalendar.ViewRange{}, err
	}
	endDate, err := julianDayToDate(s.localEndJulianDay)
	if err != nil {
		return domaincalendar.ViewRange{}, err
	}
	viewRange, err := domaincalendar.NewViewRange(start, end, startDate, endDate)
	if err != nil {
		return domaincalendar.ViewRange{}, appshared.ErrCacheInvalidData
	}
	return viewRange, nil
}

func (s calendarScope) params(accountID string) []any {
	return []any{
		accountID,
		s.startSeconds,
		s.startNanoseconds,
		s.endSeconds,
		s.endNanoseconds,
		s.localStartJulianDay,
		s.localEndJulianDay,
		s.calendarID,
	}
}

func (c *Cache) checkAccount(accountID domainshared.AccountID) error {
	if err := c.accountDB.CheckAccountScope(accountID.Value()); err != nil {
		return appshared.ErrCacheAccountMismatch
	}
	return nil
}

func (c *Cache) checkView(view domaincalendar.ViewReference) (calendarScope, error) {
	if err := c.checkAccount(view.AccountID()); err != nil {
		return calendarScope{}, err
	}
	return scopeFromView(view), nil
}

// checkPrimaryView is checkView for writes. Event writes, recovery markers,
// and the pending creation belong to the primary calendar alone, so a view of
// a secondary calendar never reaches them.
func (c *Cache) checkPrimaryView(view domaincalendar.ViewReference) (calendarScope, error) {
	scope, err := c.checkView(view)
	if err != nil {
		return calendarScope{}, err
	}
	if !view.IsPrimaryCalendar() {
		return calendarScope{}, appshared.ErrUnsupportedOperation
	}
	return scope, nil
}

func (c *Cache) db() (*sql.DB, error) {
	db := c.accountDB.DB()
	if db == nil {
		return nil, appshared.ErrCacheUnavailable
	}
	return db, nil
}

func (c *Cache) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	db, err := c.db()
	if err != nil {
		return err
	}
	tx, err := db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return mapStorageError("begin calendar transaction", err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return mapStorageError("commit calendar transaction", err)
	}
	return nil
}

type sqlExecutor interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func dateToJulianDay(d domaincalendar.Date) int64 {
	return d.MidnightUTC().Unix()/secondsPerDay + unixEpochJulianDay
}

func julianDayToDate(jd int64) (domaincalendar.Date, error) {
	if jd < minJulianDay || jd > maxJulianDay {
		return domaincalendar.Date{}, appshared.ErrCacheInvalidData
	}
	t := time.Unix((jd-unixEpochJulianDay)*secondsPerDay, 0).UTC()
	return domaincalendar.DateOf(t), nil
}

func mapStorageError(op string, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, appshared.ErrCacheAccountMismatch),
		errors.Is(err, appshared.ErrCacheInvalidData),
		errors.Is(err, appshared.ErrCacheUnavailable),
		errors.Is(err, appcalendar.ErrCreationAlreadyPending):
		return err
	case errors.Is(err, store.ErrAccountMismatch):
		return appshared.ErrCacheAccountMismatch
	case errors.Is(err, store.ErrInvalidData):
		return appshared.ErrCacheInvalidData
	default:
		return fmt.Errorf("%s: %w", op, appshared.ErrCacheUnavailable)
	}
}
