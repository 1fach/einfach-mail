package mail

import (
	"context"
	"fmt"
	"strings"

	appshared "einfach-mail/internal/application/shared"
	domainmail "einfach-mail/internal/domain/mail"
)

// searchMessagesSQL matches the text fields the list shows. The pattern is
// always a bound parameter: the query text is never part of the SQL text, so a
// storage error cannot echo it. Bodies are not searched, because only opened
// messages have one cached.
var searchMessagesSQL = fmt.Sprintf(
	`SELECT message_id, %s
	 FROM mail_messages
	 WHERE account_id = ?1 AND folder_id = ?2
	   AND (subject LIKE ?3 ESCAPE '\'
	     OR from_display_name LIKE ?3 ESCAPE '\'
	     OR from_address LIKE ?3 ESCAPE '\'
	     OR sender_display_name LIKE ?3 ESCAPE '\'
	     OR sender_address LIKE ?3 ESCAPE '\'
	     OR preview LIKE ?3 ESCAPE '\')
	 ORDER BY received_seconds DESC, received_nanoseconds DESC, message_id ASC
	 LIMIT ?4`,
	allMessageColumns,
)

// likeContains turns text into a LIKE pattern that matches it literally
// anywhere: the pattern characters %, _ and the escape character are escaped.
func likeContains(text string) string {
	escaped := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(text)
	return "%" + escaped + "%"
}

// SearchMessages returns the folder's cached messages whose subject, sender
// names, sender addresses or preview contain query, newest first. LIKE ignores
// the case of ASCII letters only. It reads rows and changes nothing.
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

	rows, err := db.QueryContext(ctx, searchMessagesSQL,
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
