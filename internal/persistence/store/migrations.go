package store

import (
	"context"
	"database/sql"
	"fmt"
)

const (
	// MessageQueryVersion versions the mail delta query and projection.
	MessageQueryVersion = 8
	LatestSchemaVersion = 35
)

type schemaMigration struct {
	version int
	sql     string
}

// schemaMigrations is ordered by version. Each entry runs in its own
// transaction.
var schemaMigrations = []schemaMigration{
	{
		version: 1,
		sql: `
CREATE TABLE mail_folders (
    account_id TEXT NOT NULL,
    folder_id TEXT NOT NULL,
    parent_folder_id TEXT,
    display_name TEXT NOT NULL,
    PRIMARY KEY (account_id, folder_id),
    FOREIGN KEY (account_id, parent_folder_id)
        REFERENCES mail_folders (account_id, folder_id)
        ON DELETE CASCADE
        DEFERRABLE INITIALLY DEFERRED
);

CREATE TABLE mail_messages (
    account_id TEXT NOT NULL,
    folder_id TEXT NOT NULL,
    message_id TEXT NOT NULL,
    subject TEXT,
    from_display_name TEXT,
    from_address TEXT,
    sender_display_name TEXT,
    sender_address TEXT,
    received_seconds INTEGER NOT NULL,
    received_nanoseconds INTEGER NOT NULL
        CHECK (received_nanoseconds BETWEEN 0 AND 999999999),
    is_read INTEGER NOT NULL CHECK (is_read IN (0, 1)),
    body_type TEXT CHECK (body_type IN ('html', 'text')),
    body_content TEXT,
    PRIMARY KEY (account_id, folder_id, message_id),
    FOREIGN KEY (account_id, folder_id)
        REFERENCES mail_folders (account_id, folder_id)
        ON DELETE CASCADE,
    CHECK (from_address IS NOT NULL OR from_display_name IS NULL),
    CHECK (sender_address IS NOT NULL OR sender_display_name IS NULL),
    CHECK ((body_type IS NULL) = (body_content IS NULL))
);

CREATE INDEX mail_messages_received_order
    ON mail_messages (
        account_id, folder_id, received_seconds DESC,
        received_nanoseconds DESC, message_id ASC
    );

CREATE TABLE mail_account_sync_scope (
    account_id TEXT PRIMARY KEY,
    query_version INTEGER NOT NULL,
    cutoff_seconds INTEGER NOT NULL,
    cutoff_nanoseconds INTEGER NOT NULL
        CHECK (cutoff_nanoseconds BETWEEN 0 AND 999999999)
);

CREATE TABLE mail_sync_state (
    account_id TEXT NOT NULL,
    folder_id TEXT NOT NULL,
    delta_link TEXT,
    next_link TEXT,
    last_sync_seconds INTEGER,
    last_sync_nanoseconds INTEGER,
    PRIMARY KEY (account_id, folder_id),
    FOREIGN KEY (account_id, folder_id)
        REFERENCES mail_folders (account_id, folder_id)
        ON DELETE CASCADE,
    FOREIGN KEY (account_id)
        REFERENCES mail_account_sync_scope (account_id)
        ON DELETE CASCADE,
    CHECK ((last_sync_seconds IS NULL) = (last_sync_nanoseconds IS NULL)),
    CHECK (last_sync_nanoseconds IS NULL
           OR last_sync_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (last_sync_seconds IS NULL OR delta_link IS NOT NULL)
);
`,
	},
	{
		version: 2,
		sql: `
ALTER TABLE mail_sync_state
    ADD COLUMN full_sync_generation INTEGER NOT NULL DEFAULT 0
    CHECK (full_sync_generation >= 0);

ALTER TABLE mail_sync_state
    ADD COLUMN full_sync_active INTEGER NOT NULL DEFAULT 0
    CHECK (full_sync_active IN (0, 1));

ALTER TABLE mail_messages
    ADD COLUMN full_sync_generation INTEGER
    CHECK (full_sync_generation IS NULL OR full_sync_generation >= 0);
`,
	},
	{
		version: 3,
		sql: `
ALTER TABLE mail_sync_state
    ADD COLUMN checkpoint_revision INTEGER NOT NULL DEFAULT 0
    CHECK (checkpoint_revision >= 0);
`,
	},
	{
		version: 4,
		sql: `
CREATE TABLE calendar_view_sync_state (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    delta_link TEXT,
    next_link TEXT,
    last_sync_seconds INTEGER,
    last_sync_nanoseconds INTEGER,
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ),
    CHECK (
        range_start_seconds < range_end_seconds
        OR (range_start_seconds = range_end_seconds
            AND range_start_nanoseconds < range_end_nanoseconds)
    ),
    CHECK (local_start_julian_day < local_end_julian_day),
    CHECK ((last_sync_seconds IS NULL) = (last_sync_nanoseconds IS NULL)),
    CHECK (last_sync_nanoseconds IS NULL
           OR last_sync_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (last_sync_seconds IS NULL OR delta_link IS NOT NULL)
);

CREATE TABLE calendar_events (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL,
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL,
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    subject TEXT,
    location TEXT,
    is_all_day INTEGER NOT NULL CHECK (is_all_day IN (0, 1)),
    start_seconds INTEGER,
    start_nanoseconds INTEGER,
    end_seconds INTEGER,
    end_nanoseconds INTEGER,
    start_julian_day INTEGER,
    end_julian_day INTEGER,
    original_start_time_zone TEXT,
    original_end_time_zone TEXT,
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id
    ),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK ((start_nanoseconds IS NULL) = (start_seconds IS NULL)),
    CHECK ((end_nanoseconds IS NULL) = (end_seconds IS NULL)),
    CHECK (start_nanoseconds IS NULL
           OR start_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (end_nanoseconds IS NULL
           OR end_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (
        (is_all_day = 0
         AND start_seconds IS NOT NULL
         AND end_seconds IS NOT NULL
         AND start_julian_day IS NULL
         AND end_julian_day IS NULL)
        OR
        (is_all_day = 1
         AND start_seconds IS NULL
         AND end_seconds IS NULL
         AND start_julian_day IS NOT NULL
         AND end_julian_day IS NOT NULL
         AND start_julian_day < end_julian_day)
    )
);
`,
	},
	{
		version: 5,
		sql:     flagSchemaTransitionSQL,
	},
	{
		version: 6,
		sql:     folderWriteSyncRequirementTableSQL,
	},
	{
		version: 7,
		sql: `
CREATE TABLE IF NOT EXISTS mail_pending_send (
    account_id TEXT PRIMARY KEY NOT NULL,
    operation_id TEXT NOT NULL UNIQUE,
    recipient TEXT NOT NULL CHECK (length(recipient) > 0),
    subject TEXT NOT NULL CHECK (length(subject) > 0),
    created_seconds INTEGER NOT NULL,
    created_nanoseconds INTEGER NOT NULL
        CHECK (created_nanoseconds BETWEEN 0 AND 999999999)
);
`,
	},
	{
		version: 8,
		sql: `
ALTER TABLE mail_pending_send RENAME TO mail_pending_send_v1;

CREATE TABLE mail_pending_send (
    account_id TEXT PRIMARY KEY NOT NULL,
    operation_id TEXT NOT NULL UNIQUE,
    target_kind TEXT NOT NULL CHECK (target_kind IN ('new_message', 'reply')),
    recipient TEXT,
    subject TEXT,
    source_folder_id TEXT,
    source_message_id TEXT,
    created_seconds INTEGER NOT NULL,
    created_nanoseconds INTEGER NOT NULL
        CHECK (created_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (
        (target_kind = 'new_message'
         AND recipient IS NOT NULL AND length(recipient) > 0
         AND subject IS NOT NULL AND length(subject) > 0
         AND source_folder_id IS NULL AND source_message_id IS NULL)
        OR
        (target_kind = 'reply'
         AND recipient IS NULL
         AND source_folder_id IS NOT NULL AND length(source_folder_id) > 0
         AND source_message_id IS NOT NULL AND length(source_message_id) > 0)
    )
);

INSERT INTO mail_pending_send (
    account_id, operation_id, target_kind, recipient, subject,
    source_folder_id, source_message_id,
    created_seconds, created_nanoseconds
)
SELECT account_id, operation_id, 'new_message', recipient, subject,
       NULL, NULL, created_seconds, created_nanoseconds
FROM mail_pending_send_v1;

DROP TABLE mail_pending_send_v1;
`,
	},
	{
		version: 9,
		sql: `
CREATE TABLE calendar_pending_event_creation (
    account_id TEXT PRIMARY KEY NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    creation_id TEXT NOT NULL UNIQUE,
    subject TEXT NOT NULL,
    local_start_seconds INTEGER NOT NULL,
    local_start_nanoseconds INTEGER NOT NULL
        CHECK (local_start_nanoseconds BETWEEN 0 AND 999999999),
    local_end_seconds INTEGER NOT NULL,
    local_end_nanoseconds INTEGER NOT NULL
        CHECK (local_end_nanoseconds BETWEEN 0 AND 999999999),
    time_zone TEXT NOT NULL,
    start_seconds INTEGER NOT NULL,
    start_nanoseconds INTEGER NOT NULL
        CHECK (start_nanoseconds BETWEEN 0 AND 999999999),
    end_seconds INTEGER NOT NULL,
    end_nanoseconds INTEGER NOT NULL
        CHECK (end_nanoseconds BETWEEN 0 AND 999999999),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK (local_start_julian_day < local_end_julian_day),
    CHECK (
        local_start_seconds < local_end_seconds
        OR (local_start_seconds = local_end_seconds
            AND local_start_nanoseconds < local_end_nanoseconds)
    ),
    CHECK (
        start_seconds < end_seconds
        OR (start_seconds = end_seconds
            AND start_nanoseconds < end_nanoseconds)
    )
);
`,
	},
	{
		version: 10,
		sql: `
ALTER TABLE calendar_pending_event_creation
    ADD COLUMN resolution TEXT NOT NULL DEFAULT 'unresolved'
    CHECK (resolution IN ('unresolved', 'rejected'));
`,
	},
	{
		version: 11,
		sql: `
ALTER TABLE calendar_pending_event_creation
    ADD COLUMN view_scope TEXT NOT NULL DEFAULT 'legacy_unbounded'
    CHECK (view_scope IN ('bounded', 'legacy_unbounded'));
`,
	},
	{
		version: 12,
		sql: `
ALTER TABLE calendar_view_sync_state
    ADD COLUMN replacement_active INTEGER NOT NULL DEFAULT 0
    CHECK (replacement_active IN (0, 1));

CREATE TABLE calendar_event_rebuild (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL,
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL,
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    is_in_view INTEGER NOT NULL CHECK (is_in_view IN (0, 1)),
    subject TEXT,
    location TEXT,
    is_all_day INTEGER NOT NULL CHECK (is_all_day IN (0, 1)),
    start_seconds INTEGER,
    start_nanoseconds INTEGER,
    end_seconds INTEGER,
    end_nanoseconds INTEGER,
    start_julian_day INTEGER,
    end_julian_day INTEGER,
    original_start_time_zone TEXT,
    original_end_time_zone TEXT,
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id
    ),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK ((start_nanoseconds IS NULL) = (start_seconds IS NULL)),
    CHECK ((end_nanoseconds IS NULL) = (end_seconds IS NULL)),
    CHECK (start_nanoseconds IS NULL
           OR start_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (end_nanoseconds IS NULL
           OR end_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (
        (is_all_day = 0
         AND start_seconds IS NOT NULL
         AND end_seconds IS NOT NULL
         AND start_julian_day IS NULL
         AND end_julian_day IS NULL)
        OR
        (is_all_day = 1
         AND start_seconds IS NULL
         AND end_seconds IS NULL
         AND start_julian_day IS NOT NULL
         AND end_julian_day IS NOT NULL
         AND start_julian_day < end_julian_day)
    )
);

CREATE TABLE calendar_event_rebuild_removed (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL,
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL,
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id
    ),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);
`,
	},
	{
		version: 13,
		sql: `
ALTER TABLE calendar_view_sync_state
    ADD COLUMN write_sync_required INTEGER NOT NULL DEFAULT 0
    CHECK (write_sync_required IN (0, 1));

UPDATE calendar_view_sync_state
SET write_sync_required = 1
WHERE last_sync_seconds IS NOT NULL;
`,
	},
	{
		version: 14,
		sql: `
CREATE TABLE calendar_view_snapshot_state (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    completed_seconds INTEGER NOT NULL,
    completed_nanoseconds INTEGER NOT NULL
        CHECK (completed_nanoseconds BETWEEN 0 AND 999999999),
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);
`,
	},
	{
		version: 15,
		sql: `
ALTER TABLE mail_messages ADD COLUMN preview TEXT
    CHECK (preview IS NULL OR length(preview) BETWEEN 1 AND 256);

ALTER TABLE mail_folders ADD COLUMN kind TEXT
    CHECK (kind IS NULL OR kind IN (
        'inbox', 'sent_items', 'drafts', 'archive', 'deleted_items', 'junk_email',
        'other'
    ));

ALTER TABLE mail_folders ADD COLUMN unread_reported INTEGER
    CHECK (unread_reported IS NULL OR unread_reported >= 0);

ALTER TABLE mail_folders ADD COLUMN unread_uncached INTEGER
    CHECK (unread_uncached IS NULL OR unread_uncached >= 0);

CREATE UNIQUE INDEX mail_folders_one_per_kind ON mail_folders (account_id, kind)
    WHERE kind IS NOT NULL AND kind <> 'other';

CREATE INDEX mail_messages_unread ON mail_messages (account_id, folder_id)
    WHERE is_read = 0;

UPDATE mail_account_sync_scope SET query_version = 3;

UPDATE mail_sync_state
SET delta_link = NULL,
    next_link = NULL,
    last_sync_seconds = NULL,
    last_sync_nanoseconds = NULL,
    full_sync_generation = 0,
    full_sync_active = 0,
    checkpoint_revision = checkpoint_revision + 1;

UPDATE mail_messages SET full_sync_generation = NULL;
`,
	},
	{
		version: 16,
		sql: `
CREATE TABLE mail_folder_kind_retries (
    account_id TEXT PRIMARY KEY
);
`,
	},
	{
		version: 17,
		sql: `
ALTER TABLE mail_pending_send RENAME TO mail_pending_send_v2;

CREATE TABLE mail_pending_send (
    account_id TEXT PRIMARY KEY NOT NULL,
    operation_id TEXT NOT NULL UNIQUE,
    target_kind TEXT NOT NULL CHECK (target_kind IN (
        'new_message', 'reply', 'reply_all', 'forward'
    )),
    recipient TEXT,
    recipients_json TEXT,
    subject TEXT,
    source_folder_id TEXT,
    source_message_id TEXT,
    phase TEXT NOT NULL CHECK (phase IN (
        'single_request_may_have_dispatched',
        'create_may_have_dispatched',
        'draft_ready',
        'send_may_have_dispatched'
    )),
    draft_id TEXT,
    created_seconds INTEGER NOT NULL,
    created_nanoseconds INTEGER NOT NULL
        CHECK (created_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (
        (target_kind = 'new_message'
         AND recipient IS NOT NULL AND length(recipient) > 0
         AND recipients_json IS NULL
         AND subject IS NOT NULL AND length(subject) > 0
         AND source_folder_id IS NULL AND source_message_id IS NULL)
        OR
        (target_kind IN ('reply', 'reply_all')
         AND recipient IS NULL AND recipients_json IS NULL
         AND source_folder_id IS NOT NULL AND length(source_folder_id) > 0
         AND source_message_id IS NOT NULL AND length(source_message_id) > 0)
        OR
        (target_kind = 'forward'
         AND recipient IS NULL
         AND recipients_json IS NOT NULL AND length(recipients_json) > 0
         AND source_folder_id IS NOT NULL AND length(source_folder_id) > 0
         AND source_message_id IS NOT NULL AND length(source_message_id) > 0)
    ),
    CHECK (
        (target_kind IN ('new_message', 'reply')
         AND phase = 'single_request_may_have_dispatched'
         AND draft_id IS NULL)
        OR
        (target_kind IN ('reply_all', 'forward')
         AND phase = 'create_may_have_dispatched'
         AND draft_id IS NULL)
        OR
        (target_kind IN ('reply_all', 'forward')
         AND phase IN ('draft_ready', 'send_may_have_dispatched')
         AND draft_id IS NOT NULL AND length(draft_id) > 0)
    )
);

INSERT INTO mail_pending_send (
    account_id, operation_id, target_kind, recipient, recipients_json,
    subject, source_folder_id, source_message_id, phase, draft_id,
    created_seconds, created_nanoseconds
)
SELECT account_id, operation_id, target_kind, recipient, NULL,
       subject, source_folder_id, source_message_id,
       'single_request_may_have_dispatched', NULL,
       created_seconds, created_nanoseconds
FROM mail_pending_send_v2;

DROP TABLE mail_pending_send_v2;
`,
	},
	{
		version: 18,
		sql: `
-- Recurring-series templates and instances of a Graph calendar view. A series
-- master is never an event: its template supplies the fields of its instances.
-- is_rebuild separates the active snapshot (0) from a replacement scan (1).
CREATE TABLE calendar_series_template (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    master_id TEXT NOT NULL,
    is_rebuild INTEGER NOT NULL CHECK (is_rebuild IN (0, 1)),
    subject TEXT,
    location TEXT,
    is_all_day INTEGER NOT NULL CHECK (is_all_day IN (0, 1)),
    original_start_time_zone TEXT,
    original_end_time_zone TEXT,
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        master_id,
        is_rebuild
    ),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);

CREATE TABLE calendar_series_instance (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    is_rebuild INTEGER NOT NULL CHECK (is_rebuild IN (0, 1)),
    master_id TEXT NOT NULL,
    start_seconds INTEGER NOT NULL,
    start_nanoseconds INTEGER NOT NULL
        CHECK (start_nanoseconds BETWEEN 0 AND 999999999),
    end_seconds INTEGER NOT NULL,
    end_nanoseconds INTEGER NOT NULL
        CHECK (end_nanoseconds BETWEEN 0 AND 999999999),
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id,
        is_rebuild
    ),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK (
        start_seconds < end_seconds
        OR (start_seconds = end_seconds AND start_nanoseconds < end_nanoseconds)
    )
);

CREATE INDEX calendar_series_instance_master
    ON calendar_series_instance (account_id, master_id, is_rebuild);
`,
	},
	{
		version: 19,
		sql: `
-- The series master of each exception, so the removal of a master, which Graph
-- sends without naming its exceptions, removes them too. An exception keeps its
-- own fields in calendar_events; this table only records the link.
CREATE TABLE calendar_series_exception (
    account_id TEXT NOT NULL,
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    is_rebuild INTEGER NOT NULL CHECK (is_rebuild IN (0, 1)),
    master_id TEXT NOT NULL,
    PRIMARY KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id,
        is_rebuild
    ),
    FOREIGN KEY (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);

CREATE INDEX calendar_series_exception_master
    ON calendar_series_exception (account_id, master_id, is_rebuild);

-- Exceptions cached before this table existed have no link and none can be
-- recovered from the cache, so a series deleted on the server would leave them
-- as ghost events. Every Graph (delta-backed) view restarts as a replacement
-- scan from its initial query: the cached events stay visible until the scan
-- completes and then give way to what the server still holds. A scan already
-- under way, or an interrupted round, cached exceptions without links too, so
-- the scan's partial rows are discarded. Snapshot views and views never synced
-- have no delta state and are left alone.
DELETE FROM calendar_series_template WHERE is_rebuild = 1;
DELETE FROM calendar_series_instance WHERE is_rebuild = 1;
DELETE FROM calendar_event_rebuild;
DELETE FROM calendar_event_rebuild_removed;

UPDATE calendar_view_sync_state
SET replacement_active = 1,
    next_link = NULL
WHERE delta_link IS NOT NULL
   OR next_link IS NOT NULL
   OR replacement_active = 1;
`,
	},
	{
		version: 20,
		sql: `
-- A saved all-day creation keeps its date range in the same columns as a timed
-- one: the local values and the UTC instants are the midnights of its dates.
-- Without this flag a one-day UTC timed event would read as an all-day event.
ALTER TABLE calendar_pending_event_creation
    ADD COLUMN is_all_day INTEGER NOT NULL DEFAULT 0
    CHECK (is_all_day IN (0, 1));
`,
	}, {
		version: 21,
		sql: `
-- Whether the server reports a non-inline attachment. NULL is unknown: cached
-- rows have no value, and neither Graph delta nor EWS SyncFolderItems re-sends
-- an unchanged message. Every folder restarts from its initial query, as
-- migration 15 did for the preview, so the value fills in without user action.
-- Cached rows stay visible and show no paperclip until the scan reaches them.
ALTER TABLE mail_messages ADD COLUMN has_attachments INTEGER
    CHECK (has_attachments IS NULL OR has_attachments IN (0, 1));

UPDATE mail_account_sync_scope SET query_version = 4;

UPDATE mail_sync_state
SET delta_link = NULL,
    next_link = NULL,
    last_sync_seconds = NULL,
    last_sync_nanoseconds = NULL,
    full_sync_generation = 0,
    full_sync_active = 0,
    checkpoint_revision = checkpoint_revision + 1;

UPDATE mail_messages SET full_sync_generation = NULL;

-- A folder that caches messages restarts as a replacement scan, the state
-- BeginMessageFullResync sets, with no link yet because its first request is the
-- initial query. The old delta link is gone, so no removal it would have carried
-- can arrive: only a replacement scan can drop a message the server deleted or
-- moved before the upgrade. Rows are pruned only when a complete round commits,
-- and an interrupted scan resumes from its saved link. A folder with no cached
-- message has nothing to prune and stays a plain initial sync.
UPDATE mail_sync_state
SET full_sync_generation = 1,
    full_sync_active = 1
WHERE EXISTS (
    SELECT 1 FROM mail_messages
    WHERE mail_messages.account_id = mail_sync_state.account_id
      AND mail_messages.folder_id = mail_sync_state.folder_id
);
`,
	},
	{
		version: 22,
		sql: `
-- The sender-set importance: low, normal or high. NULL is unknown: cached rows
-- have no value, and neither Graph delta nor EWS SyncFolderItems re-sends an
-- unchanged message. Like migration 21, every folder restarts as a replacement
-- scan so the value fills in without user action. A cache that runs 21 and 22
-- together ends in this same state: the statements below reset and set again
-- what 21 set, so it rescans once.
ALTER TABLE mail_messages ADD COLUMN importance TEXT
    CHECK (importance IS NULL OR importance IN ('low', 'normal', 'high'));

UPDATE mail_account_sync_scope SET query_version = 5;

UPDATE mail_sync_state
SET delta_link = NULL,
    next_link = NULL,
    last_sync_seconds = NULL,
    last_sync_nanoseconds = NULL,
    full_sync_generation = 0,
    full_sync_active = 0,
    checkpoint_revision = checkpoint_revision + 1;

UPDATE mail_messages SET full_sync_generation = NULL;

-- A folder that caches messages restarts as a replacement scan with no link yet,
-- because its first request is the initial query. Rows are pruned only when a
-- complete round commits, and an interrupted scan resumes from its saved link. A
-- folder with no cached message has nothing to prune and stays a plain initial
-- sync.
UPDATE mail_sync_state
SET full_sync_generation = 1,
    full_sync_active = 1
WHERE EXISTS (
    SELECT 1 FROM mail_messages
    WHERE mail_messages.account_id = mail_sync_state.account_id
      AND mail_messages.folder_id = mail_sync_state.folder_id
);
`,
	},
	{
		version: 23,
		sql: `
-- The account's plain-text signature. It is user-authored text, so it lives in
-- the encrypted cache and goes away with it at sign-out. One row per account:
-- the empty signature is the absence of a row, so an old cache needs no
-- backfill, and no cached message or sync checkpoint changes. The length bound
-- matches domain/mail.MaxSignatureRunes.
CREATE TABLE mail_signature (
    account_id TEXT PRIMARY KEY NOT NULL,
    body TEXT NOT NULL CHECK (length(body) BETWEEN 1 AND 1000)
);
`,
	}, {
		version: 24,
		sql: `
-- An event's reminder lead time in minutes, whether it is an online meeting,
-- and the meeting's provider. A NULL reminder means the event has no reminder;
-- the provider is NULL unless the event is an online meeting. Cached rows have
-- none of these values and the delta of an unchanged event never re-sends them.
ALTER TABLE calendar_events ADD COLUMN reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0);
ALTER TABLE calendar_events ADD COLUMN is_online_meeting INTEGER NOT NULL DEFAULT 0
    CHECK (is_online_meeting IN (0, 1));
ALTER TABLE calendar_events ADD COLUMN online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer'));

ALTER TABLE calendar_event_rebuild ADD COLUMN reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0);
ALTER TABLE calendar_event_rebuild ADD COLUMN is_online_meeting INTEGER NOT NULL DEFAULT 0
    CHECK (is_online_meeting IN (0, 1));
ALTER TABLE calendar_event_rebuild ADD COLUMN online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer'));

ALTER TABLE calendar_series_template ADD COLUMN reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0);
ALTER TABLE calendar_series_template ADD COLUMN is_online_meeting INTEGER NOT NULL DEFAULT 0
    CHECK (is_online_meeting IN (0, 1));
ALTER TABLE calendar_series_template ADD COLUMN online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer'));

-- A saved creation keeps what the user asked for, so recovery matches the same
-- request. The mode distinguishes "leave to the server" from "off" and "on".
ALTER TABLE calendar_pending_event_creation ADD COLUMN reminder_mode TEXT NOT NULL DEFAULT 'unspecified'
    CHECK (reminder_mode IN ('unspecified', 'off', 'on'));
ALTER TABLE calendar_pending_event_creation ADD COLUMN reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0);
ALTER TABLE calendar_pending_event_creation ADD COLUMN online_meeting_mode TEXT NOT NULL DEFAULT 'unspecified'
    CHECK (online_meeting_mode IN ('unspecified', 'off', 'on'));
ALTER TABLE calendar_pending_event_creation ADD COLUMN online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer'));

-- Cached events never had these values, and Graph delta does not re-send an
-- unchanged event, so every Graph (delta-backed) view restarts as the
-- replacement scan migration 12 added: the cached events stay visible until
-- the scan completes and then give way to what the server holds, now with
-- their reminders and meetings. A scan already under way or an interrupted
-- round started without these values, so its partial rows are discarded.
-- Snapshot views and views never synced have no delta state and are left alone.
DELETE FROM calendar_series_template WHERE is_rebuild = 1;
DELETE FROM calendar_series_instance WHERE is_rebuild = 1;
DELETE FROM calendar_event_rebuild;
DELETE FROM calendar_event_rebuild_removed;

UPDATE calendar_view_sync_state
SET replacement_active = 1,
    next_link = NULL
WHERE delta_link IS NOT NULL
   OR next_link IS NOT NULL
   OR replacement_active = 1;
`,
	},
	{
		version: 25,
		sql: `
-- Where the server put a message in the Inbox: focused or other. NULL is
-- unknown: cached rows have no value, and neither Graph delta nor EWS
-- SyncFolderItems re-sends an unchanged message. Like migrations 21 and 22,
-- every folder restarts as a replacement scan so the value fills in without
-- user action. A cache that runs 22 and 25 together ends in this same state:
-- the statements below reset and set again what 22 set, so it rescans once.
ALTER TABLE mail_messages ADD COLUMN inference_classification TEXT
    CHECK (inference_classification IS NULL OR inference_classification IN ('focused', 'other'));

UPDATE mail_account_sync_scope SET query_version = 6;

UPDATE mail_sync_state
SET delta_link = NULL,
    next_link = NULL,
    last_sync_seconds = NULL,
    last_sync_nanoseconds = NULL,
    full_sync_generation = 0,
    full_sync_active = 0,
    checkpoint_revision = checkpoint_revision + 1;

UPDATE mail_messages SET full_sync_generation = NULL;

-- A folder that caches messages restarts as a replacement scan with no link yet,
-- because its first request is the initial query. Rows are pruned only when a
-- complete round commits, and an interrupted scan resumes from its saved link. A
-- folder with no cached message has nothing to prune and stays a plain initial
-- sync.
UPDATE mail_sync_state
SET full_sync_generation = 1,
    full_sync_active = 1
WHERE EXISTS (
    SELECT 1 FROM mail_messages
    WHERE mail_messages.account_id = mail_sync_state.account_id
      AND mail_messages.folder_id = mail_sync_state.folder_id
);
`,
	},
	{
		version: 26,
		sql: `
-- The mailbox category catalog, in the order the server returned it. Names are
-- private user data and stay inside the encrypted database. The color is a
-- Graph preset name or none; the schema rejects anything else so a damaged row
-- cannot reach the interface.
CREATE TABLE mail_master_categories (
    account_id TEXT NOT NULL,
    category_id TEXT NOT NULL,
    display_name TEXT NOT NULL CHECK (length(display_name) BETWEEN 1 AND 255),
    color TEXT NOT NULL CHECK (color IN (
        'none',
        'preset0','preset1','preset2','preset3','preset4',
        'preset5','preset6','preset7','preset8','preset9',
        'preset10','preset11','preset12','preset13','preset14',
        'preset15','preset16','preset17','preset18','preset19',
        'preset20','preset21','preset22','preset23','preset24'
    )),
    sort_order INTEGER NOT NULL CHECK (sort_order >= 0),
    PRIMARY KEY (account_id, category_id)
);
CREATE INDEX mail_master_categories_order
    ON mail_master_categories (account_id, sort_order ASC, display_name ASC);

-- The categories on a message as a JSON array of names. NULL is unknown: cached
-- rows have no value, and neither Graph delta nor an unchanged message re-sends
-- it. An empty array is a message known to have none. Like migrations 21, 22 and
-- 25, every folder restarts as a replacement scan so the value fills in without
-- user action. A cache that runs 25 and 26 together ends in this same state: the
-- statements below reset and set again what 25 set, so it rescans once.
ALTER TABLE mail_messages ADD COLUMN categories_json TEXT;

UPDATE mail_account_sync_scope SET query_version = 7;

UPDATE mail_sync_state
SET delta_link = NULL,
    next_link = NULL,
    last_sync_seconds = NULL,
    last_sync_nanoseconds = NULL,
    full_sync_generation = 0,
    full_sync_active = 0,
    checkpoint_revision = checkpoint_revision + 1;

UPDATE mail_messages SET full_sync_generation = NULL;

-- A folder that caches messages restarts as a replacement scan with no link yet,
-- because its first request is the initial query. Rows are pruned only when a
-- complete round commits, and an interrupted scan resumes from its saved link. A
-- folder with no cached message has nothing to prune and stays a plain initial
-- sync.
UPDATE mail_sync_state
SET full_sync_generation = 1,
    full_sync_active = 1
WHERE EXISTS (
    SELECT 1 FROM mail_messages
    WHERE mail_messages.account_id = mail_sync_state.account_id
      AND mail_messages.folder_id = mail_sync_state.folder_id
);
`,
	}, {
		version: 27,
		sql: `
-- The mailbox contacts that recipient suggestions read: a bounded snapshot the
-- sync replaces as a whole, in the order the server returned it. Display names
-- and addresses are private user data and stay inside the encrypted database.
-- The addresses are a JSON array of bare mail addresses, which the cache
-- re-validates on every read. Nothing here touches mail rows or scan checkpoints,
-- so no folder rescans.
CREATE TABLE mail_contacts (
    account_id TEXT NOT NULL,
    contact_id TEXT NOT NULL,
    display_name TEXT NOT NULL,
    email_addresses_json TEXT NOT NULL,
    sort_order INTEGER NOT NULL CHECK (sort_order >= 0),
    PRIMARY KEY (account_id, contact_id)
);
CREATE INDEX mail_contacts_order
    ON mail_contacts (account_id, sort_order ASC, display_name ASC);
`,
	}, {
		version: 28,
		sql: `
-- The recurrence of a pending recurring event creation, as a JSON document the
-- cache re-validates on every read, so crash recovery restores the draft with
-- its repeat rule. A one-off creation leaves it NULL. No mail row, calendar
-- sync checkpoint, or cached event changes, so no view resyncs.
ALTER TABLE calendar_pending_event_creation ADD COLUMN recurrence_json TEXT;
`,
	}, {
		version: 29,
		sql: `
-- The saved position of an account's folder hierarchy delta and the mailbox root
-- ID that its top-level folders name as their parent. The link is an opaque
-- provider URL and stays inside the encrypted database. A provider without a
-- folder delta never writes a row, and replacing the folder tree without a
-- cursor deletes it. No mail row or message checkpoint changes, so no folder
-- rescans.
CREATE TABLE mail_folder_sync_state (
    account_id TEXT PRIMARY KEY NOT NULL,
    delta_link TEXT NOT NULL CHECK (length(delta_link) > 0),
    mailbox_root_id TEXT NOT NULL CHECK (length(mailbox_root_id) > 0)
);

-- 1 when the last write to unread_reported came from the provider in the
-- current sync, so a completed message round may derive unread_uncached from
-- it. Existing rows start at 0 and become fresh at the next folder sync.
ALTER TABLE mail_folders ADD COLUMN unread_reported_fresh INTEGER NOT NULL DEFAULT 0
    CHECK (unread_reported_fresh IN (0, 1));
`,
	}, {
		version: 30,
		sql: `
-- Who organizes an event, its attendees and the user's answer. NULL is_organizer
-- means unknown; organizer_json and attendees_json are JSON documents the cache
-- re-validates on every read, and a NULL attendees_json means no attendees.
-- Cached rows have none of these values and Graph delta never re-sends an
-- unchanged event.
ALTER TABLE calendar_events ADD COLUMN is_organizer INTEGER
    CHECK (is_organizer IS NULL OR is_organizer IN (0, 1));
ALTER TABLE calendar_events ADD COLUMN organizer_json TEXT;
ALTER TABLE calendar_events ADD COLUMN attendees_json TEXT;
ALTER TABLE calendar_events ADD COLUMN my_response TEXT
    CHECK (my_response IS NULL OR my_response IN
        ('none', 'organizer', 'tentativelyAccepted', 'accepted', 'declined', 'notResponded'));
ALTER TABLE calendar_events ADD COLUMN response_requested INTEGER
    CHECK (response_requested IS NULL OR response_requested IN (0, 1));
ALTER TABLE calendar_events ADD COLUMN is_cancelled INTEGER NOT NULL DEFAULT 0
    CHECK (is_cancelled IN (0, 1));

ALTER TABLE calendar_event_rebuild ADD COLUMN is_organizer INTEGER
    CHECK (is_organizer IS NULL OR is_organizer IN (0, 1));
ALTER TABLE calendar_event_rebuild ADD COLUMN organizer_json TEXT;
ALTER TABLE calendar_event_rebuild ADD COLUMN attendees_json TEXT;
ALTER TABLE calendar_event_rebuild ADD COLUMN my_response TEXT
    CHECK (my_response IS NULL OR my_response IN
        ('none', 'organizer', 'tentativelyAccepted', 'accepted', 'declined', 'notResponded'));
ALTER TABLE calendar_event_rebuild ADD COLUMN response_requested INTEGER
    CHECK (response_requested IS NULL OR response_requested IN (0, 1));
ALTER TABLE calendar_event_rebuild ADD COLUMN is_cancelled INTEGER NOT NULL DEFAULT 0
    CHECK (is_cancelled IN (0, 1));

ALTER TABLE calendar_series_template ADD COLUMN is_organizer INTEGER
    CHECK (is_organizer IS NULL OR is_organizer IN (0, 1));
ALTER TABLE calendar_series_template ADD COLUMN organizer_json TEXT;
ALTER TABLE calendar_series_template ADD COLUMN attendees_json TEXT;
ALTER TABLE calendar_series_template ADD COLUMN my_response TEXT
    CHECK (my_response IS NULL OR my_response IN
        ('none', 'organizer', 'tentativelyAccepted', 'accepted', 'declined', 'notResponded'));
ALTER TABLE calendar_series_template ADD COLUMN response_requested INTEGER
    CHECK (response_requested IS NULL OR response_requested IN (0, 1));
ALTER TABLE calendar_series_template ADD COLUMN is_cancelled INTEGER NOT NULL DEFAULT 0
    CHECK (is_cancelled IN (0, 1));

-- A saved creation keeps the attendees it invited, so recovery matches the
-- request that was sent.
ALTER TABLE calendar_pending_event_creation ADD COLUMN attendees_json TEXT;

-- Every Graph (delta-backed) view restarts as the replacement scan migration 12
-- added: the cached events stay visible until the scan completes and then give
-- way to what the server holds, now with organizers, attendees and responses.
-- A scan already under way or an interrupted round started without these
-- values, so its partial rows are discarded. Snapshot views and views never
-- synced have no delta state and are left alone.
DELETE FROM calendar_series_template WHERE is_rebuild = 1;
DELETE FROM calendar_series_instance WHERE is_rebuild = 1;
DELETE FROM calendar_series_exception WHERE is_rebuild = 1;
DELETE FROM calendar_event_rebuild;
DELETE FROM calendar_event_rebuild_removed;

UPDATE calendar_view_sync_state
SET replacement_active = 1,
    next_link = NULL
WHERE delta_link IS NOT NULL
   OR next_link IS NOT NULL
   OR replacement_active = 1;
`,
	}, {
		version: 31,
		sql: `
-- Whether the server says a message is an unsent draft. NULL is unknown:
-- cached rows have no value, and neither Graph delta nor EWS SyncFolderItems
-- re-sends an unchanged message. Like migrations 21, 22, 25 and 26, every
-- folder restarts as a replacement scan so the value fills in without user
-- action. A cache that runs 26 and 31 together ends in this same state: the
-- statements below reset and set again what 26 set, so it rescans once.
ALTER TABLE mail_messages ADD COLUMN is_draft INTEGER
    CHECK (is_draft IS NULL OR is_draft IN (0, 1));

UPDATE mail_account_sync_scope SET query_version = 8;

UPDATE mail_sync_state
SET delta_link = NULL,
    next_link = NULL,
    last_sync_seconds = NULL,
    last_sync_nanoseconds = NULL,
    full_sync_generation = 0,
    full_sync_active = 0,
    checkpoint_revision = checkpoint_revision + 1;

UPDATE mail_messages SET full_sync_generation = NULL;

-- A folder that caches messages restarts as a replacement scan with no link yet,
-- because its first request is the initial query. Rows are pruned only when a
-- complete round commits, and an interrupted scan resumes from its saved link. A
-- folder with no cached message has nothing to prune and stays a plain initial
-- sync.
UPDATE mail_sync_state
SET full_sync_generation = 1,
    full_sync_active = 1
WHERE EXISTS (
    SELECT 1 FROM mail_messages
    WHERE mail_messages.account_id = mail_sync_state.account_id
      AND mail_messages.folder_id = mail_sync_state.folder_id
);

-- A draft creation request that may have reached the server. The row holds no
-- body and no address, only the operation ID the server stored on the draft, so
-- the draft can be found again without creating a second one. One row per
-- account, written before the request and removed when the draft is found or
-- known not to exist.
CREATE TABLE mail_pending_draft_creation (
    account_id TEXT PRIMARY KEY NOT NULL,
    operation_id TEXT NOT NULL UNIQUE,
    subject TEXT,
    created_seconds INTEGER NOT NULL,
    created_nanoseconds INTEGER NOT NULL
        CHECK (created_nanoseconds BETWEEN 0 AND 999999999)
);

-- A pending send may now target a draft that already exists on the server. Its
-- only request is the send, so the phase is send_may_have_dispatched and the
-- draft ID is required. Every existing row is copied unchanged.
ALTER TABLE mail_pending_send RENAME TO mail_pending_send_v3;

CREATE TABLE mail_pending_send (
    account_id TEXT PRIMARY KEY NOT NULL,
    operation_id TEXT NOT NULL UNIQUE,
    target_kind TEXT NOT NULL CHECK (target_kind IN (
        'new_message', 'reply', 'reply_all', 'forward', 'saved_draft'
    )),
    recipient TEXT,
    recipients_json TEXT,
    subject TEXT,
    source_folder_id TEXT,
    source_message_id TEXT,
    phase TEXT NOT NULL CHECK (phase IN (
        'single_request_may_have_dispatched',
        'create_may_have_dispatched',
        'draft_ready',
        'send_may_have_dispatched'
    )),
    draft_id TEXT,
    created_seconds INTEGER NOT NULL,
    created_nanoseconds INTEGER NOT NULL
        CHECK (created_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (
        (target_kind = 'new_message'
         AND recipient IS NOT NULL AND length(recipient) > 0
         AND recipients_json IS NULL
         AND subject IS NOT NULL AND length(subject) > 0
         AND source_folder_id IS NULL AND source_message_id IS NULL)
        OR
        (target_kind IN ('reply', 'reply_all')
         AND recipient IS NULL AND recipients_json IS NULL
         AND source_folder_id IS NOT NULL AND length(source_folder_id) > 0
         AND source_message_id IS NOT NULL AND length(source_message_id) > 0)
        OR
        (target_kind = 'forward'
         AND recipient IS NULL
         AND recipients_json IS NOT NULL AND length(recipients_json) > 0
         AND source_folder_id IS NOT NULL AND length(source_folder_id) > 0
         AND source_message_id IS NOT NULL AND length(source_message_id) > 0)
        OR
        (target_kind = 'saved_draft'
         AND recipient IS NULL
         AND recipients_json IS NOT NULL AND length(recipients_json) > 0
         AND source_folder_id IS NULL AND source_message_id IS NULL)
    ),
    CHECK (
        (target_kind IN ('new_message', 'reply')
         AND phase = 'single_request_may_have_dispatched'
         AND draft_id IS NULL)
        OR
        (target_kind IN ('reply_all', 'forward')
         AND phase = 'create_may_have_dispatched'
         AND draft_id IS NULL)
        OR
        (target_kind IN ('reply_all', 'forward')
         AND phase IN ('draft_ready', 'send_may_have_dispatched')
         AND draft_id IS NOT NULL AND length(draft_id) > 0)
        OR
        (target_kind = 'saved_draft'
         AND phase = 'send_may_have_dispatched'
         AND draft_id IS NOT NULL AND length(draft_id) > 0)
    )
);

INSERT INTO mail_pending_send (
    account_id, operation_id, target_kind, recipient, recipients_json,
    subject, source_folder_id, source_message_id, phase, draft_id,
    created_seconds, created_nanoseconds
)
SELECT account_id, operation_id, target_kind, recipient, recipients_json,
       subject, source_folder_id, source_message_id, phase, draft_id,
       created_seconds, created_nanoseconds
FROM mail_pending_send_v3;

DROP TABLE mail_pending_send_v3;
`,
	}, {
		version: 32,
		sql: `
-- Multiple calendars. calendars lists each account's calendars with the
-- user's visibility choice. Every calendar view table gains calendar_id, part
-- of each view key: '' is the primary calendar and every existing row keeps it,
-- so cached primary views, cursors, snapshots, and the pending creation survive
-- without a rescan. SQLite cannot change a primary key in place, so each table
-- is copied aside, dropped children first (foreign keys are on), recreated with
-- calendar_id, and refilled.
CREATE TABLE calendars (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL CHECK (length(calendar_id) > 0),
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 255),
    color TEXT NOT NULL CHECK (color IN ('auto', 'lightBlue', 'lightGreen', 'lightOrange', 'lightGray', 'lightYellow', 'lightTeal', 'lightPink', 'lightBrown', 'lightRed')),
    is_primary INTEGER NOT NULL CHECK (is_primary IN (0, 1)),
    can_edit INTEGER NOT NULL CHECK (can_edit IN (0, 1)),
    visible INTEGER NOT NULL CHECK (visible IN (0, 1)),
    sort_order INTEGER NOT NULL CHECK (sort_order >= 0),
    PRIMARY KEY (account_id, calendar_id)
);

CREATE UNIQUE INDEX calendars_one_primary ON calendars (account_id) WHERE is_primary = 1;

CREATE INDEX calendars_order ON calendars (account_id, is_primary DESC, sort_order ASC, name ASC, calendar_id ASC);

CREATE TABLE calendar_view_sync_state_v31_bak AS SELECT * FROM calendar_view_sync_state;

CREATE TABLE calendar_view_snapshot_state_v31_bak AS SELECT * FROM calendar_view_snapshot_state;

CREATE TABLE calendar_events_v31_bak AS SELECT * FROM calendar_events;

CREATE TABLE calendar_event_rebuild_v31_bak AS SELECT * FROM calendar_event_rebuild;

CREATE TABLE calendar_event_rebuild_removed_v31_bak AS SELECT * FROM calendar_event_rebuild_removed;

CREATE TABLE calendar_series_template_v31_bak AS SELECT * FROM calendar_series_template;

CREATE TABLE calendar_series_instance_v31_bak AS SELECT * FROM calendar_series_instance;

CREATE TABLE calendar_series_exception_v31_bak AS SELECT * FROM calendar_series_exception;

CREATE TABLE calendar_pending_event_creation_v31_bak AS SELECT * FROM calendar_pending_event_creation;

DROP TABLE calendar_pending_event_creation;
DROP TABLE calendar_view_snapshot_state;
DROP TABLE calendar_series_exception;
DROP TABLE calendar_series_instance;
DROP TABLE calendar_series_template;
DROP TABLE calendar_event_rebuild_removed;
DROP TABLE calendar_event_rebuild;
DROP TABLE calendar_events;
DROP TABLE calendar_view_sync_state;

CREATE TABLE calendar_view_sync_state (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    delta_link TEXT,
    next_link TEXT,
    last_sync_seconds INTEGER,
    last_sync_nanoseconds INTEGER, replacement_active INTEGER NOT NULL DEFAULT 0
    CHECK (replacement_active IN (0, 1)), write_sync_required INTEGER NOT NULL DEFAULT 0
    CHECK (write_sync_required IN (0, 1)),
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ),
    CHECK (
        range_start_seconds < range_end_seconds
        OR (range_start_seconds = range_end_seconds
            AND range_start_nanoseconds < range_end_nanoseconds)
    ),
    CHECK (local_start_julian_day < local_end_julian_day),
    CHECK ((last_sync_seconds IS NULL) = (last_sync_nanoseconds IS NULL)),
    CHECK (last_sync_nanoseconds IS NULL
           OR last_sync_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (last_sync_seconds IS NULL OR delta_link IS NOT NULL)
);

CREATE TABLE calendar_view_snapshot_state (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    completed_seconds INTEGER NOT NULL,
    completed_nanoseconds INTEGER NOT NULL
        CHECK (completed_nanoseconds BETWEEN 0 AND 999999999),
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ),
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);

CREATE TABLE calendar_events (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL,
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL,
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    subject TEXT,
    location TEXT,
    is_all_day INTEGER NOT NULL CHECK (is_all_day IN (0, 1)),
    start_seconds INTEGER,
    start_nanoseconds INTEGER,
    end_seconds INTEGER,
    end_nanoseconds INTEGER,
    start_julian_day INTEGER,
    end_julian_day INTEGER,
    original_start_time_zone TEXT,
    original_end_time_zone TEXT, reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0), is_online_meeting INTEGER NOT NULL DEFAULT 0
    CHECK (is_online_meeting IN (0, 1)), online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer')), is_organizer INTEGER
    CHECK (is_organizer IS NULL OR is_organizer IN (0, 1)), organizer_json TEXT, attendees_json TEXT, my_response TEXT
    CHECK (my_response IS NULL OR my_response IN
        ('none', 'organizer', 'tentativelyAccepted', 'accepted', 'declined', 'notResponded')), response_requested INTEGER
    CHECK (response_requested IS NULL OR response_requested IN (0, 1)), is_cancelled INTEGER NOT NULL DEFAULT 0
    CHECK (is_cancelled IN (0, 1)),
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id
    ),
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK ((start_nanoseconds IS NULL) = (start_seconds IS NULL)),
    CHECK ((end_nanoseconds IS NULL) = (end_seconds IS NULL)),
    CHECK (start_nanoseconds IS NULL
           OR start_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (end_nanoseconds IS NULL
           OR end_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (
        (is_all_day = 0
         AND start_seconds IS NOT NULL
         AND end_seconds IS NOT NULL
         AND start_julian_day IS NULL
         AND end_julian_day IS NULL)
        OR
        (is_all_day = 1
         AND start_seconds IS NULL
         AND end_seconds IS NULL
         AND start_julian_day IS NOT NULL
         AND end_julian_day IS NOT NULL
         AND start_julian_day < end_julian_day)
    )
);

CREATE TABLE calendar_event_rebuild (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL,
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL,
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    is_in_view INTEGER NOT NULL CHECK (is_in_view IN (0, 1)),
    subject TEXT,
    location TEXT,
    is_all_day INTEGER NOT NULL CHECK (is_all_day IN (0, 1)),
    start_seconds INTEGER,
    start_nanoseconds INTEGER,
    end_seconds INTEGER,
    end_nanoseconds INTEGER,
    start_julian_day INTEGER,
    end_julian_day INTEGER,
    original_start_time_zone TEXT,
    original_end_time_zone TEXT, reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0), is_online_meeting INTEGER NOT NULL DEFAULT 0
    CHECK (is_online_meeting IN (0, 1)), online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer')), is_organizer INTEGER
    CHECK (is_organizer IS NULL OR is_organizer IN (0, 1)), organizer_json TEXT, attendees_json TEXT, my_response TEXT
    CHECK (my_response IS NULL OR my_response IN
        ('none', 'organizer', 'tentativelyAccepted', 'accepted', 'declined', 'notResponded')), response_requested INTEGER
    CHECK (response_requested IS NULL OR response_requested IN (0, 1)), is_cancelled INTEGER NOT NULL DEFAULT 0
    CHECK (is_cancelled IN (0, 1)),
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id
    ),
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK ((start_nanoseconds IS NULL) = (start_seconds IS NULL)),
    CHECK ((end_nanoseconds IS NULL) = (end_seconds IS NULL)),
    CHECK (start_nanoseconds IS NULL
           OR start_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (end_nanoseconds IS NULL
           OR end_nanoseconds BETWEEN 0 AND 999999999),
    CHECK (
        (is_all_day = 0
         AND start_seconds IS NOT NULL
         AND end_seconds IS NOT NULL
         AND start_julian_day IS NULL
         AND end_julian_day IS NULL)
        OR
        (is_all_day = 1
         AND start_seconds IS NULL
         AND end_seconds IS NULL
         AND start_julian_day IS NOT NULL
         AND end_julian_day IS NOT NULL
         AND start_julian_day < end_julian_day)
    )
);

CREATE TABLE calendar_event_rebuild_removed (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL,
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL,
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id
    ),
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);

CREATE TABLE calendar_series_template (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    master_id TEXT NOT NULL,
    is_rebuild INTEGER NOT NULL CHECK (is_rebuild IN (0, 1)),
    subject TEXT,
    location TEXT,
    is_all_day INTEGER NOT NULL CHECK (is_all_day IN (0, 1)),
    original_start_time_zone TEXT,
    original_end_time_zone TEXT, reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0), is_online_meeting INTEGER NOT NULL DEFAULT 0
    CHECK (is_online_meeting IN (0, 1)), online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer')), is_organizer INTEGER
    CHECK (is_organizer IS NULL OR is_organizer IN (0, 1)), organizer_json TEXT, attendees_json TEXT, my_response TEXT
    CHECK (my_response IS NULL OR my_response IN
        ('none', 'organizer', 'tentativelyAccepted', 'accepted', 'declined', 'notResponded')), response_requested INTEGER
    CHECK (response_requested IS NULL OR response_requested IN (0, 1)), is_cancelled INTEGER NOT NULL DEFAULT 0
    CHECK (is_cancelled IN (0, 1)),
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        master_id,
        is_rebuild
    ),
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);

CREATE TABLE calendar_series_instance (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    is_rebuild INTEGER NOT NULL CHECK (is_rebuild IN (0, 1)),
    master_id TEXT NOT NULL,
    start_seconds INTEGER NOT NULL,
    start_nanoseconds INTEGER NOT NULL
        CHECK (start_nanoseconds BETWEEN 0 AND 999999999),
    end_seconds INTEGER NOT NULL,
    end_nanoseconds INTEGER NOT NULL
        CHECK (end_nanoseconds BETWEEN 0 AND 999999999),
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id,
        is_rebuild
    ),
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK (
        start_seconds < end_seconds
        OR (start_seconds = end_seconds AND start_nanoseconds < end_nanoseconds)
    )
);

CREATE TABLE calendar_series_exception (
    account_id TEXT NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '',
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    event_id TEXT NOT NULL,
    is_rebuild INTEGER NOT NULL CHECK (is_rebuild IN (0, 1)),
    master_id TEXT NOT NULL,
    PRIMARY KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day,
        event_id,
        is_rebuild
    ),
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE
);

CREATE TABLE calendar_pending_event_creation (
    account_id TEXT PRIMARY KEY NOT NULL,
    calendar_id TEXT NOT NULL DEFAULT '' CHECK (calendar_id = ''),
    range_start_seconds INTEGER NOT NULL,
    range_start_nanoseconds INTEGER NOT NULL
        CHECK (range_start_nanoseconds BETWEEN 0 AND 999999999),
    range_end_seconds INTEGER NOT NULL,
    range_end_nanoseconds INTEGER NOT NULL
        CHECK (range_end_nanoseconds BETWEEN 0 AND 999999999),
    local_start_julian_day INTEGER NOT NULL,
    local_end_julian_day INTEGER NOT NULL,
    creation_id TEXT NOT NULL UNIQUE,
    subject TEXT NOT NULL,
    local_start_seconds INTEGER NOT NULL,
    local_start_nanoseconds INTEGER NOT NULL
        CHECK (local_start_nanoseconds BETWEEN 0 AND 999999999),
    local_end_seconds INTEGER NOT NULL,
    local_end_nanoseconds INTEGER NOT NULL
        CHECK (local_end_nanoseconds BETWEEN 0 AND 999999999),
    time_zone TEXT NOT NULL,
    start_seconds INTEGER NOT NULL,
    start_nanoseconds INTEGER NOT NULL
        CHECK (start_nanoseconds BETWEEN 0 AND 999999999),
    end_seconds INTEGER NOT NULL,
    end_nanoseconds INTEGER NOT NULL
        CHECK (end_nanoseconds BETWEEN 0 AND 999999999), resolution TEXT NOT NULL DEFAULT 'unresolved'
    CHECK (resolution IN ('unresolved', 'rejected')), view_scope TEXT NOT NULL DEFAULT 'legacy_unbounded'
    CHECK (view_scope IN ('bounded', 'legacy_unbounded')), is_all_day INTEGER NOT NULL DEFAULT 0
    CHECK (is_all_day IN (0, 1)), reminder_mode TEXT NOT NULL DEFAULT 'unspecified'
    CHECK (reminder_mode IN ('unspecified', 'off', 'on')), reminder_minutes INTEGER
    CHECK (reminder_minutes IS NULL OR reminder_minutes >= 0), online_meeting_mode TEXT NOT NULL DEFAULT 'unspecified'
    CHECK (online_meeting_mode IN ('unspecified', 'off', 'on')), online_meeting_provider TEXT
    CHECK (online_meeting_provider IS NULL OR online_meeting_provider IN ('teamsForBusiness', 'skypeForBusiness', 'skypeForConsumer')), recurrence_json TEXT, attendees_json TEXT,
    FOREIGN KEY (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) REFERENCES calendar_view_sync_state (
        account_id,
        calendar_id,
        range_start_seconds,
        range_start_nanoseconds,
        range_end_seconds,
        range_end_nanoseconds,
        local_start_julian_day,
        local_end_julian_day
    ) ON DELETE CASCADE,
    CHECK (local_start_julian_day < local_end_julian_day),
    CHECK (
        local_start_seconds < local_end_seconds
        OR (local_start_seconds = local_end_seconds
            AND local_start_nanoseconds < local_end_nanoseconds)
    ),
    CHECK (
        start_seconds < end_seconds
        OR (start_seconds = end_seconds
            AND start_nanoseconds < end_nanoseconds)
    )
);

CREATE INDEX calendar_series_exception_master
    ON calendar_series_exception (account_id, calendar_id, master_id, is_rebuild);

CREATE INDEX calendar_series_instance_master
    ON calendar_series_instance (account_id, calendar_id, master_id, is_rebuild);

INSERT INTO calendar_view_sync_state (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds, replacement_active, write_sync_required)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds, replacement_active, write_sync_required
FROM calendar_view_sync_state_v31_bak;

INSERT INTO calendar_view_snapshot_state (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, completed_seconds, completed_nanoseconds)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, completed_seconds, completed_nanoseconds
FROM calendar_view_snapshot_state_v31_bak;

INSERT INTO calendar_events (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled
FROM calendar_events_v31_bak;

INSERT INTO calendar_event_rebuild (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_in_view, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_in_view, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled
FROM calendar_event_rebuild_v31_bak;

INSERT INTO calendar_event_rebuild_removed (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id
FROM calendar_event_rebuild_removed_v31_bak;

INSERT INTO calendar_series_template (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, master_id, is_rebuild, subject, location, is_all_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, master_id, is_rebuild, subject, location, is_all_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled
FROM calendar_series_template_v31_bak;

INSERT INTO calendar_series_instance (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds
FROM calendar_series_instance_v31_bak;

INSERT INTO calendar_series_exception (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id
FROM calendar_series_exception_v31_bak;

INSERT INTO calendar_pending_event_creation (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, creation_id, subject, local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution, view_scope, is_all_day, reminder_mode, reminder_minutes, online_meeting_mode, online_meeting_provider, recurrence_json, attendees_json)
SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, creation_id, subject, local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution, view_scope, is_all_day, reminder_mode, reminder_minutes, online_meeting_mode, online_meeting_provider, recurrence_json, attendees_json
FROM calendar_pending_event_creation_v31_bak;

DROP TABLE calendar_view_sync_state_v31_bak;
DROP TABLE calendar_view_snapshot_state_v31_bak;
DROP TABLE calendar_events_v31_bak;
DROP TABLE calendar_event_rebuild_v31_bak;
DROP TABLE calendar_event_rebuild_removed_v31_bak;
DROP TABLE calendar_series_template_v31_bak;
DROP TABLE calendar_series_instance_v31_bak;
DROP TABLE calendar_series_exception_v31_bak;
DROP TABLE calendar_pending_event_creation_v31_bak;
`,
	}, {
		version: 33,
		sql: `
-- A message's To, Cc and Bcc come with its body when it opens and live exactly
-- as long as the body does. Cached bodies are cleared once, so no message shows
-- a body without its recipients. Each message loads again the next time it
-- opens online. The statement clears only the two body columns and leaves every
-- other column, sync checkpoint, query version and marker as it is.
UPDATE mail_messages SET body_type = NULL, body_content = NULL;

ALTER TABLE mail_messages ADD COLUMN recipients_json TEXT
    CHECK ((recipients_json IS NULL) = (body_content IS NULL));
`,
	}, {
		version: 34,
		sql: `
-- A draft save can be more than one write: the draft, then its files. The
-- marker of a draft save now says where an unfinished save stands, so a draft
-- that holds only part of a save is never taken for complete. The row still
-- holds no body, address or file name. phase create_uncertain has no draft
-- yet, and every other phase names the draft. Every existing row is a
-- create_uncertain row without files and is copied unchanged.
ALTER TABLE mail_pending_draft_creation RENAME TO mail_pending_draft_creation_v33;

CREATE TABLE mail_pending_draft_save (
    account_id TEXT PRIMARY KEY NOT NULL,
    operation_id TEXT NOT NULL UNIQUE,
    subject TEXT,
    created_seconds INTEGER NOT NULL,
    created_nanoseconds INTEGER NOT NULL
        CHECK (created_nanoseconds BETWEEN 0 AND 999999999),
    phase TEXT NOT NULL
        CHECK (phase IN ('create_uncertain', 'step_uncertain', 'incomplete')),
    draft_id TEXT CHECK (draft_id IS NULL OR draft_id <> ''),
    has_files INTEGER NOT NULL CHECK (has_files IN (0, 1)),
    CHECK ((phase = 'create_uncertain') = (draft_id IS NULL))
);

INSERT INTO mail_pending_draft_save (
    account_id, operation_id, subject, created_seconds, created_nanoseconds,
    phase, draft_id, has_files
)
SELECT account_id, operation_id, subject, created_seconds, created_nanoseconds,
    'create_uncertain', NULL, 0
FROM mail_pending_draft_creation_v33;

DROP TABLE mail_pending_draft_creation_v33;
`,
	}, {
		version: 35,
		sql: `
-- The message being written, kept so that a logout, a shutdown or a crash does
-- not lose it. One row per account, because one message is written at a time.
-- It holds what the person typed: the recipient lists and subject as text, the
-- body as the editor's JSON, the From address, and the paths of the files to
-- attach, never their content. It is replaced as the person types and removed on
-- send, discard, a saved draft and sign-out, and it goes away with the cache.
-- The bounds match domain/mail.MaxRecovery*. An answer names the message it
-- answers, and a new message names none. A cache from before has no row, so
-- nothing is backfilled and no message, checkpoint or marker changes.
CREATE TABLE mail_composer_recovery (
    account_id TEXT PRIMARY KEY NOT NULL,
    kind TEXT NOT NULL CHECK (kind IN ('new_message', 'reply', 'reply_all', 'forward')),
    source_folder_id TEXT CHECK (source_folder_id IS NULL OR source_folder_id <> ''),
    source_message_id TEXT CHECK (source_message_id IS NULL OR source_message_id <> ''),
    source_subject TEXT CHECK (source_subject IS NULL OR length(CAST(source_subject AS BLOB)) <= 65536),
    to_text TEXT NOT NULL CHECK (length(CAST(to_text AS BLOB)) <= 65536),
    cc_text TEXT NOT NULL CHECK (length(CAST(cc_text AS BLOB)) <= 65536),
    bcc_text TEXT NOT NULL CHECK (length(CAST(bcc_text AS BLOB)) <= 65536),
    subject TEXT NOT NULL CHECK (length(CAST(subject AS BLOB)) <= 65536),
    body TEXT NOT NULL CHECK (length(CAST(body AS BLOB)) <= 8388608),
    plain_only INTEGER NOT NULL CHECK (plain_only IN (0, 1)),
    from_address TEXT NOT NULL CHECK (length(CAST(from_address AS BLOB)) <= 65536),
    files_json TEXT NOT NULL,
    CHECK ((kind = 'new_message') = (source_folder_id IS NULL)),
    CHECK ((source_folder_id IS NULL) = (source_message_id IS NULL)),
    CHECK (source_subject IS NULL OR source_folder_id IS NOT NULL)
);
`,
	},
}

func SchemaVersion(ctx context.Context, db *sql.DB) (int, error) {
	return readUserVersion(ctx, db)
}

func readUserVersion(ctx context.Context, db queryRower) (int, error) {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return 0, fmt.Errorf("read schema version: %w: %w", ErrUnavailable, err)
	}
	return version, nil
}

func ApplySchema(ctx context.Context, db *sql.DB) error {
	if err := ApplyParallelSchemaCompatibility(ctx, db); err != nil {
		return err
	}
	return MigrateToVersion(ctx, db, LatestSchemaVersion)
}

// MigrateToVersion skips applied migrations and fails with ErrNewerSchema if
// the database is newer than targetVersion or than this build knows.
func MigrateToVersion(ctx context.Context, db *sql.DB, targetVersion int) error {
	if targetVersion < 0 || targetVersion > len(schemaMigrations) {
		return fmt.Errorf("target schema version %d out of range: %w", targetVersion, ErrInvalidData)
	}

	current, err := SchemaVersion(ctx, db)
	if err != nil {
		return err
	}
	if current < 0 {
		return fmt.Errorf("unsupported schema version %d: %w", current, ErrUnavailable)
	}
	if current > len(schemaMigrations) || current > targetVersion {
		return fmt.Errorf("cannot downgrade schema from %d to %d: %w", current, targetVersion, ErrNewerSchema)
	}

	for version := current + 1; version <= targetVersion; version++ {
		if err := applySingleMigration(ctx, db, schemaMigrations[version-1]); err != nil {
			return err
		}
	}
	return nil
}

func applySingleMigration(ctx context.Context, db *sql.DB, migration schemaMigration) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration %d: %w: %w", migration.version, ErrUnavailable, err)
	}
	defer func() { _ = tx.Rollback() }()

	if err := applyMigrationSQL(ctx, tx, migration); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration %d: %w: %w", migration.version, ErrUnavailable, err)
	}
	return nil
}

// applyMigrationsAtomically publishes either the original or the target
// schema, including any repairs for parallel branch layouts.
func (m *Manager) applyMigrationsAtomically(ctx context.Context, db *sql.DB, target int) error {
	if target < 0 || target > len(schemaMigrations) {
		return fmt.Errorf("target schema version %d out of range: %w", target, ErrInvalidData)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schema migration: %w: %w", ErrUnavailable, err)
	}
	defer func() { _ = tx.Rollback() }()
	if err := m.applyPendingMigrations(ctx, tx, target); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit schema migration: %w: %w", ErrUnavailable, err)
	}
	return nil
}

func (m *Manager) applyPendingMigrations(ctx context.Context, tx *sql.Tx, target int) error {
	current, err := readUserVersion(ctx, tx)
	if err != nil {
		return err
	}
	if current < 0 || current > target {
		return fmt.Errorf("unexpected schema version %d: %w", current, ErrUnavailable)
	}
	current, err = repairSchemaInMigration(ctx, tx, current)
	if err != nil {
		return err
	}
	if current > target {
		return fmt.Errorf("compatibility repair exceeds schema target: %w", ErrNewerSchema)
	}
	for version := current + 1; version <= target; version++ {
		if err := applyMigrationSQL(ctx, tx, schemaMigrations[version-1]); err != nil {
			return err
		}
		if m.afterMigration != nil {
			if err := m.afterMigration(version); err != nil {
				return err
			}
		}
	}
	return nil
}

func repairSchemaInMigration(ctx context.Context, tx *sql.Tx, current int) (int, error) {
	switch current {
	case flagSchemaVersion:
		hasFlag, err := hasColumn(ctx, tx, "mail_messages", "flag_status")
		if err != nil || hasFlag {
			return current, err
		}
		if _, err := tx.ExecContext(ctx, flagSchemaTransitionSQL); err != nil {
			return current, fmt.Errorf("apply flag schema transition repair: %w: %w", ErrUnavailable, err)
		}
	case replySchemaBaseVersion:
		parallel, err := hasColumn(ctx, tx, "mail_pending_send", "target_kind")
		if err != nil || !parallel {
			return current, err
		}
		return replySchemaRepairedVersion, repairReplyInMigration(ctx, tx)
	}
	return current, nil
}

func repairReplyInMigration(ctx context.Context, tx *sql.Tx) error {
	exists, err := hasTable(ctx, tx, "mail_folder_write_sync_requirement")
	if err != nil {
		return err
	}
	if !exists {
		if _, err := tx.ExecContext(ctx, folderWriteSyncRequirementTableSQL); err != nil {
			return fmt.Errorf("create folder write sync table during repair: %w: %w", ErrUnavailable, err)
		}
	}
	return setMigrationVersion(ctx, tx, replySchemaRepairedVersion)
}

func applyMigrationSQL(ctx context.Context, tx *sql.Tx, migration schemaMigration) error {
	if _, err := tx.ExecContext(ctx, migration.sql); err != nil {
		return fmt.Errorf("execute migration %d: %w: %w", migration.version, ErrUnavailable, err)
	}
	return setMigrationVersion(ctx, tx, migration.version)
}

func setMigrationVersion(ctx context.Context, tx *sql.Tx, version int) error {
	if _, err := tx.ExecContext(ctx, fmt.Sprintf("PRAGMA user_version = %d", version)); err != nil {
		return fmt.Errorf("update user_version to %d: %w: %w", version, ErrUnavailable, err)
	}
	return nil
}
