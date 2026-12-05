package mail

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/ncruces/go-sqlite3"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

// foldFunction is the SQL name of domainmail.FoldSearchText. It is registered
// on the connection a search runs on: SQLite's own case folding covers ASCII
// only, and one Go function keeps the cache, the preview and the fakes agreeing.
const foldFunction = "fold_search"

// searchMessagesSQL matches the text fields the list shows. The pattern is
// always a bound parameter: the query text is never part of the SQL text, so a
// storage error cannot echo it. Bodies are not searched, because only opened
// messages have one cached.
var searchMessagesSQL = fmt.Sprintf(
	`SELECT message_id, %s
	 FROM mail_messages
	 WHERE account_id = ?1 AND folder_id = ?2
	   AND (fold_search(subject) LIKE ?3 ESCAPE '\'
	     OR fold_search(from_display_name) LIKE ?3 ESCAPE '\'
	     OR fold_search(from_address) LIKE ?3 ESCAPE '\'
	     OR fold_search(sender_display_name) LIKE ?3 ESCAPE '\'
	     OR fold_search(sender_address) LIKE ?3 ESCAPE '\'
	     OR fold_search(preview) LIKE ?3 ESCAPE '\')
	 ORDER BY received_seconds DESC, received_nanoseconds DESC, message_id ASC
	 LIMIT ?4`,
	allMessageColumns,
)

// foldSearchSQL is foldFunction for SQLite: NULL stays NULL, text is folded.
func foldSearchSQL(ctx sqlite3.Context, arg ...sqlite3.Value) {
	if arg[0].Type() == sqlite3.NULL {
		ctx.ResultNull()
		return
	}
	ctx.ResultText(domainmail.FoldSearchText(arg[0].Text()))
}

// withFoldFunction registers foldFunction on conn's SQLite connection.
func withFoldFunction(conn *sql.Conn) error {
	return conn.Raw(func(driverConn any) error {
		raw, ok := driverConn.(interface{ Raw() *sqlite3.Conn })
		if !ok {
			return appshared.ErrCacheUnavailable
		}
		return raw.Raw().CreateFunction(foldFunction, 1, sqlite3.DETERMINISTIC|sqlite3.INNOCUOUS, foldSearchSQL)
	})
}

// likeContains turns text into a LIKE pattern that matches its case folding
// literally anywhere: the pattern characters %, _ and the escape character are
// escaped after the folding.
func likeContains(text string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(domainmail.FoldSearchText(text))
	return "%" + escaped + "%"
}

// SearchMessages returns the folder's cached messages whose subject, sender
// names, sender addresses or preview contain query, newest first. Letters
// match in any Unicode case (see domainmail.FoldSearchText). It reads rows and
// changes nothing.
func (c *Cache) SearchMessages(
	ctx context.Context,
	folder domainmail.FolderReference,
	query domainmail.SearchQuery,
	limit int,
) ([]domainmail.Message, error) {
	if err := c.checkFolder(folder); err != nil {
		return nil, err
	}
	if limit < 1 || query.IsZero() {
		return nil, appshared.ErrCacheInvalidData
	}
	db, err := c.db()
	if err != nil {
		return nil, err
	}
	exists, err := folderExists(ctx, db, folder)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, appshared.ErrCacheInvalidData
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, mapStorageError("open search connection", err)
	}
	defer func() { _ = conn.Close() }()
	if err := withFoldFunction(conn); err != nil {
		return nil, mapStorageError("register search folding", err)
	}

	rows, err := conn.QueryContext(ctx, searchMessagesSQL,
		folder.AccountID().Value(), folder.FolderID().Value(), likeContains(query.Text()), limit)
	if err != nil {
		return nil, mapStorageError("search cached messages", err)
	}
	defer func() { _ = rows.Close() }()

	messages := []domainmail.Message{}
	for rows.Next() {
		raw, err := scanRawMessage(rows)
		if err != nil {
			return nil, err
		}
		msg, err := decodeMessage(folder, raw)
		if err != nil {
			return nil, err
		}
		messages = append(messages, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, mapStorageError("iterate searched messages", err)
	}
	return messages, nil
}
