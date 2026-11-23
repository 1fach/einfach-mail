use super::*;

struct StoredPendingSend {
    account_id: String,
    operation_id: String,
    target_kind: String,
    target: StoredPendingSendTarget,
    phase: String,
    draft_id: Option<String>,
    created_seconds: i64,
    created_nanoseconds: i64,
}

struct StoredPendingSendTarget {
    recipient: Option<String>,
    recipients_json: Option<String>,
    subject: Option<String>,
    source_folder_id: Option<String>,
    source_message_id: Option<String>,
}

impl StoredPendingSend {
    fn read(connection: &Connection, account_id: &str) -> CacheResult<Option<Self>> {
        connection
            .query_row(
                "SELECT account_id, operation_id, target_kind, recipient, recipients_json, subject,
                        source_folder_id, source_message_id, phase, draft_id,
                        created_seconds, created_nanoseconds
                 FROM mail_pending_send WHERE account_id = ?1",
                [account_id],
                Self::from_row,
            )
            .optional()
            .map_err(Into::into)
    }

    fn from_row(row: &async_sqlite::rusqlite::Row<'_>) -> SqlResult<Self> {
        Ok(Self {
            account_id: row.get(0)?,
            operation_id: row.get(1)?,
            target_kind: row.get(2)?,
            target: StoredPendingSendTarget {
                recipient: row.get(3)?,
                recipients_json: row.get(4)?,
                subject: row.get(5)?,
                source_folder_id: row.get(6)?,
                source_message_id: row.get(7)?,
            },
            phase: row.get(8)?,
            draft_id: row.get(9)?,
            created_seconds: row.get(10)?,
            created_nanoseconds: row.get(11)?,
        })
    }

    fn from_domain(pending: &PendingMailSend, seconds: i64, nanoseconds: i64) -> CacheResult<Self> {
        let (target_kind, target) = StoredPendingSendTarget::from_domain(pending.target())?;
        let (phase, draft_id) = phase_values(pending.phase())?;
        Ok(Self {
            account_id: pending.account_id().as_str().to_owned(),
            operation_id: pending.operation_id().as_uuid().to_string(),
            target_kind: target_kind.to_owned(),
            target,
            phase: phase.to_owned(),
            draft_id: draft_id.map(str::to_owned),
            created_seconds: seconds,
            created_nanoseconds: nanoseconds,
        })
    }

    fn into_domain(self) -> CacheResult<PendingMailSend> {
        let account_id =
            AccountId::try_from(self.account_id).map_err(|_| CacheFailure::InvalidData)?;
        let operation_id = Uuid::parse_str(&self.operation_id)
            .map(MailSendOperationId::from_uuid)
            .map_err(|_| CacheFailure::InvalidData)?;
        let created_at = system_time_from_parts(self.created_seconds, self.created_nanoseconds)?;
        let pending =
            self.target
                .into_domain(&self.target_kind, account_id, operation_id, created_at)?;
        let phase = decode_phase(&self.phase, self.draft_id)?;
        pending
            .with_recovered_phase(phase)
            .map_err(|_| CacheFailure::InvalidData)
    }
}

impl StoredPendingSendTarget {
    fn from_domain(target: &MailSendTarget) -> CacheResult<(&'static str, Self)> {
        match target {
            MailSendTarget::NewMessage { recipient, subject } => {
                Ok(("new_message", Self::new_message(recipient, subject)))
            }
            MailSendTarget::Reply { source, subject } => {
                Ok(("reply", Self::for_source(source, subject.as_deref())))
            }
            MailSendTarget::ReplyAll { source, subject } => {
                Ok(("reply_all", Self::for_source(source, subject.as_deref())))
            }
            MailSendTarget::Forward {
                source,
                recipients,
                subject,
            } => Ok((
                "forward",
                Self::for_forward(source, recipients, subject.as_deref())?,
            )),
            _ => Err(CacheFailure::InvalidData),
        }
    }

    fn new_message(recipient: &MailRecipient, subject: &MailSubject) -> Self {
        Self {
            recipient: Some(recipient.as_str().to_owned()),
            recipients_json: None,
            subject: Some(subject.as_str().to_owned()),
            source_folder_id: None,
            source_message_id: None,
        }
    }

    fn for_source(source: &MailReplySource, subject: Option<&str>) -> Self {
        Self {
            recipient: None,
            recipients_json: None,
            subject: subject.map(str::to_owned),
            source_folder_id: Some(source.folder().folder_id().as_str().to_owned()),
            source_message_id: Some(source.message_id().as_str().to_owned()),
        }
    }

    fn for_forward(
        source: &MailReplySource,
        recipients: &MailRecipients,
        subject: Option<&str>,
    ) -> CacheResult<Self> {
        let recipient_values = recipients
            .as_slice()
            .iter()
            .map(MailRecipient::as_str)
            .collect::<Vec<_>>();
        let recipients_json =
            serde_json::to_string(&recipient_values).map_err(|_| CacheFailure::InvalidData)?;
        Ok(Self {
            recipient: None,
            recipients_json: Some(recipients_json),
            subject: subject.map(str::to_owned),
            source_folder_id: Some(source.folder().folder_id().as_str().to_owned()),
            source_message_id: Some(source.message_id().as_str().to_owned()),
        })
    }

    fn into_domain(
        self,
        target_kind: &str,
        account_id: AccountId,
        operation_id: MailSendOperationId,
        created_at: SystemTime,
    ) -> CacheResult<PendingMailSend> {
        match target_kind {
            "new_message" => self.into_new_message(account_id, operation_id, created_at),
            "reply" => self.into_reply(account_id, operation_id, created_at),
            "reply_all" => self.into_reply_all(account_id, operation_id, created_at),
            "forward" => self.into_forward(account_id, operation_id, created_at),
            _ => Err(CacheFailure::InvalidData),
        }
    }

    fn into_new_message(
        self,
        account_id: AccountId,
        operation_id: MailSendOperationId,
        created_at: SystemTime,
    ) -> CacheResult<PendingMailSend> {
        let (recipient, subject) = self.new_message_values()?;
        Ok(PendingMailSend::for_new_message(
            account_id,
            operation_id,
            recipient,
            subject,
            created_at,
        ))
    }

    fn new_message_values(self) -> CacheResult<(MailRecipient, MailSubject)> {
        if self.recipients_json.is_some()
            || self.source_folder_id.is_some()
            || self.source_message_id.is_some()
        {
            return Err(CacheFailure::InvalidData);
        }
        let recipient = self
            .recipient
            .ok_or(CacheFailure::InvalidData)?
            .parse::<MailRecipient>()
            .map_err(|_| CacheFailure::InvalidData)?;
        let subject = self
            .subject
            .ok_or(CacheFailure::InvalidData)?
            .parse::<MailSubject>()
            .map_err(|_| CacheFailure::InvalidData)?;
        Ok((recipient, subject))
    }

    fn into_reply(
        self,
        account_id: AccountId,
        operation_id: MailSendOperationId,
        created_at: SystemTime,
    ) -> CacheResult<PendingMailSend> {
        if self.recipients_json.is_some() {
            return Err(CacheFailure::InvalidData);
        }
        let (source, subject) = self.reply_values_from_source(account_id)?;
        Ok(PendingMailSend::for_reply(
            source,
            operation_id,
            subject,
            created_at,
        ))
    }

    fn into_reply_all(
        self,
        account_id: AccountId,
        operation_id: MailSendOperationId,
        created_at: SystemTime,
    ) -> CacheResult<PendingMailSend> {
        if self.recipients_json.is_some() {
            return Err(CacheFailure::InvalidData);
        }
        let (source, subject) = self.reply_values_from_source(account_id)?;
        Ok(PendingMailSend::for_reply_all(
            source,
            operation_id,
            subject,
            created_at,
        ))
    }

    fn into_forward(
        self,
        account_id: AccountId,
        operation_id: MailSendOperationId,
        created_at: SystemTime,
    ) -> CacheResult<PendingMailSend> {
        let recipients = self.forward_recipients()?;
        let (source, subject) = self.reply_values_from_source(account_id)?;
        Ok(PendingMailSend::for_forward(
            source,
            recipients,
            operation_id,
            subject,
            created_at,
        ))
    }

    fn forward_recipients(&self) -> CacheResult<MailRecipients> {
        if self.recipient.is_some() {
            return Err(CacheFailure::InvalidData);
        }
        let recipients_json = self
            .recipients_json
            .as_deref()
            .ok_or(CacheFailure::InvalidData)?;
        let recipients = serde_json::from_str::<Vec<String>>(recipients_json)
            .map_err(|_| CacheFailure::InvalidData)?
            .into_iter()
            .map(|recipient| recipient.parse::<MailRecipient>())
            .collect::<Result<Vec<_>, _>>()
            .map_err(|_| CacheFailure::InvalidData)?;
        let recipients =
            MailRecipients::try_new(recipients).map_err(|_| CacheFailure::InvalidData)?;
        Ok(recipients)
    }

    fn reply_values_from_source(
        self,
        account_id: AccountId,
    ) -> CacheResult<(MailReplySource, Option<Box<str>>)> {
        if self.recipient.is_some() {
            return Err(CacheFailure::InvalidData);
        }
        let folder_id = FolderId::try_from(self.source_folder_id.ok_or(CacheFailure::InvalidData)?)
            .map_err(|_| CacheFailure::InvalidData)?;
        let message_id =
            MessageId::try_from(self.source_message_id.ok_or(CacheFailure::InvalidData)?)
                .map_err(|_| CacheFailure::InvalidData)?;
        let source = MailReplySource::new(FolderReference::new(account_id, folder_id), message_id);
        Ok((source, self.subject.map(String::into_boxed_str)))
    }
}

fn phase_values(phase: &MailSendPhase) -> CacheResult<(&'static str, Option<&str>)> {
    match phase {
        MailSendPhase::SingleRequestMayHaveDispatched => {
            Ok(("single_request_may_have_dispatched", None))
        }
        MailSendPhase::CreateMayHaveDispatched => Ok(("create_may_have_dispatched", None)),
        MailSendPhase::DraftReady { draft_id } => Ok(("draft_ready", Some(draft_id.as_str()))),
        MailSendPhase::SendMayHaveDispatched { draft_id } => {
            Ok(("send_may_have_dispatched", Some(draft_id.as_str())))
        }
        _ => Err(CacheFailure::InvalidData),
    }
}

fn decode_phase(phase: &str, draft_id: Option<String>) -> CacheResult<MailSendPhase> {
    match (phase, draft_id) {
        ("single_request_may_have_dispatched", None) => {
            Ok(MailSendPhase::SingleRequestMayHaveDispatched)
        }
        ("create_may_have_dispatched", None) => Ok(MailSendPhase::CreateMayHaveDispatched),
        ("draft_ready", Some(draft_id)) => Ok(MailSendPhase::DraftReady {
            draft_id: MessageId::try_from(draft_id).map_err(|_| CacheFailure::InvalidData)?,
        }),
        ("send_may_have_dispatched", Some(draft_id)) => Ok(MailSendPhase::SendMayHaveDispatched {
            draft_id: MessageId::try_from(draft_id).map_err(|_| CacheFailure::InvalidData)?,
        }),
        _ => Err(CacheFailure::InvalidData),
    }
}

pub(super) fn insert_pending_send(
    connection: &Connection,
    pending: &PendingMailSend,
    created_seconds: i64,
    created_nanoseconds: i64,
) -> CacheResult<usize> {
    let stored = StoredPendingSend::from_domain(pending, created_seconds, created_nanoseconds)?;
    connection
        .execute(
            "INSERT OR IGNORE INTO mail_pending_send (
                account_id, operation_id, target_kind, recipient, recipients_json, subject,
                source_folder_id, source_message_id, phase, draft_id,
                created_seconds, created_nanoseconds
             ) VALUES (?1, ?2, ?3, ?4, ?5, ?6, ?7, ?8, ?9, ?10, ?11, ?12)",
            params![
                stored.account_id,
                stored.operation_id,
                stored.target_kind,
                stored.target.recipient,
                stored.target.recipients_json,
                stored.target.subject,
                stored.target.source_folder_id,
                stored.target.source_message_id,
                stored.phase,
                stored.draft_id,
                stored.created_seconds,
                stored.created_nanoseconds
            ],
        )
        .map_err(Into::into)
}

pub(super) fn update_pending_send(
    connection: &Connection,
    expected: &PendingMailSend,
    next: &PendingMailSend,
) -> CacheResult<usize> {
    let (previous_phase, previous_draft_id, next_phase, next_draft_id) =
        phase_update_values(expected, next)?;
    connection
        .execute(
            "UPDATE mail_pending_send SET phase = ?1, draft_id = ?2
             WHERE account_id = ?3 AND operation_id = ?4 AND phase = ?5 AND draft_id IS ?6",
            params![
                next_phase,
                next_draft_id,
                expected.account_id().as_str(),
                expected.operation_id().as_uuid().to_string(),
                previous_phase,
                previous_draft_id,
            ],
        )
        .map_err(Into::into)
}

fn phase_update_values<'a>(
    expected: &'a PendingMailSend,
    next: &'a PendingMailSend,
) -> CacheResult<(&'static str, Option<&'a str>, &'static str, Option<&'a str>)> {
    if expected.account_id() != next.account_id()
        || expected.operation_id() != next.operation_id()
        || expected.target() != next.target()
        || expected.created_at() != next.created_at()
        || !has_valid_phase_transition(expected.phase(), next.phase())
    {
        return Err(CacheFailure::InvalidData);
    }
    let (expected_phase, expected_draft_id) = phase_values(expected.phase())?;
    let (next_phase, next_draft_id) = phase_values(next.phase())?;
    Ok((expected_phase, expected_draft_id, next_phase, next_draft_id))
}

fn has_valid_phase_transition(previous: &MailSendPhase, next: &MailSendPhase) -> bool {
    match (previous, next) {
        (MailSendPhase::CreateMayHaveDispatched, MailSendPhase::DraftReady { .. }) => true,
        (
            MailSendPhase::DraftReady { draft_id: previous },
            MailSendPhase::SendMayHaveDispatched { draft_id: next },
        )
        | (
            MailSendPhase::SendMayHaveDispatched { draft_id: previous },
            MailSendPhase::DraftReady { draft_id: next },
        ) => previous == next,
        _ => false,
    }
}

pub(super) fn read_pending_send(
    connection: &Connection,
    account_id: &str,
) -> CacheResult<Option<PendingMailSend>> {
    StoredPendingSend::read(connection, account_id)?
        .map(StoredPendingSend::into_domain)
        .transpose()
}
