package calendar_test

// rewindToSchema31SQL undoes migration 32: it rebuilds every calendar view
// table without calendar_id, keeping the primary calendar's rows, and drops the
// calendars table. Tests that rewind a cache to an older schema run it first,
// because the older migrations create tables whose foreign keys name the view
// key without calendar_id.
const rewindToSchema31SQL = `
CREATE TABLE calendar_view_sync_state_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds, replacement_active, write_sync_required FROM calendar_view_sync_state WHERE calendar_id = '';

CREATE TABLE calendar_view_snapshot_state_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, completed_seconds, completed_nanoseconds FROM calendar_view_snapshot_state WHERE calendar_id = '';

CREATE TABLE calendar_events_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled FROM calendar_events WHERE calendar_id = '';

CREATE TABLE calendar_event_rebuild_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_in_view, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled FROM calendar_event_rebuild WHERE calendar_id = '';

CREATE TABLE calendar_event_rebuild_removed_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id FROM calendar_event_rebuild_removed WHERE calendar_id = '';

CREATE TABLE calendar_series_template_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, master_id, is_rebuild, subject, location, is_all_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled FROM calendar_series_template WHERE calendar_id = '';

CREATE TABLE calendar_series_instance_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds FROM calendar_series_instance WHERE calendar_id = '';

CREATE TABLE calendar_series_exception_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id FROM calendar_series_exception WHERE calendar_id = '';

CREATE TABLE calendar_pending_event_creation_v32_bak AS SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, creation_id, subject, local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution, view_scope, is_all_day, reminder_mode, reminder_minutes, online_meeting_mode, online_meeting_provider, recurrence_json, attendees_json FROM calendar_pending_event_creation WHERE calendar_id = '';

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

CREATE INDEX calendar_series_exception_master
    ON calendar_series_exception (account_id, master_id, is_rebuild);

CREATE INDEX calendar_series_instance_master
    ON calendar_series_instance (account_id, master_id, is_rebuild);

INSERT INTO calendar_view_sync_state (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds, replacement_active, write_sync_required) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, delta_link, next_link, last_sync_seconds, last_sync_nanoseconds, replacement_active, write_sync_required FROM calendar_view_sync_state_v32_bak;

INSERT INTO calendar_view_snapshot_state (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, completed_seconds, completed_nanoseconds) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, completed_seconds, completed_nanoseconds FROM calendar_view_snapshot_state_v32_bak;

INSERT INTO calendar_events (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled FROM calendar_events_v32_bak;

INSERT INTO calendar_event_rebuild (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_in_view, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_in_view, subject, location, is_all_day, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, start_julian_day, end_julian_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled FROM calendar_event_rebuild_v32_bak;

INSERT INTO calendar_event_rebuild_removed (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id FROM calendar_event_rebuild_removed_v32_bak;

INSERT INTO calendar_series_template (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, master_id, is_rebuild, subject, location, is_all_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, master_id, is_rebuild, subject, location, is_all_day, original_start_time_zone, original_end_time_zone, reminder_minutes, is_online_meeting, online_meeting_provider, is_organizer, organizer_json, attendees_json, my_response, response_requested, is_cancelled FROM calendar_series_template_v32_bak;

INSERT INTO calendar_series_instance (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds FROM calendar_series_instance_v32_bak;

INSERT INTO calendar_series_exception (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, event_id, is_rebuild, master_id FROM calendar_series_exception_v32_bak;

INSERT INTO calendar_pending_event_creation (account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, creation_id, subject, local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution, view_scope, is_all_day, reminder_mode, reminder_minutes, online_meeting_mode, online_meeting_provider, recurrence_json, attendees_json) SELECT account_id, range_start_seconds, range_start_nanoseconds, range_end_seconds, range_end_nanoseconds, local_start_julian_day, local_end_julian_day, creation_id, subject, local_start_seconds, local_start_nanoseconds, local_end_seconds, local_end_nanoseconds, time_zone, start_seconds, start_nanoseconds, end_seconds, end_nanoseconds, resolution, view_scope, is_all_day, reminder_mode, reminder_minutes, online_meeting_mode, online_meeting_provider, recurrence_json, attendees_json FROM calendar_pending_event_creation_v32_bak;

DROP TABLE calendar_view_sync_state_v32_bak;

DROP TABLE calendar_view_snapshot_state_v32_bak;

DROP TABLE calendar_events_v32_bak;

DROP TABLE calendar_event_rebuild_v32_bak;

DROP TABLE calendar_event_rebuild_removed_v32_bak;

DROP TABLE calendar_series_template_v32_bak;

DROP TABLE calendar_series_instance_v32_bak;

DROP TABLE calendar_series_exception_v32_bak;

DROP TABLE calendar_pending_event_creation_v32_bak;

DROP TABLE calendars;
`
