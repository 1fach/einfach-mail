//! Provider-independent mail and calendar concepts.
//!
//! Keep Graph payloads, database rows, UI framework types, and operating-system APIs out of this crate.

mod account;
mod calendar;
mod mail;
mod shared;

use calendar::creation as calendar_creation;
use calendar::edit as calendar_edit;
use mail::mailbox;
use shared::identifiers;

pub use account::{
    AccountCapabilities, AccountProfile, CalendarAction, CalendarCapabilities, MailAction,
    MailCapabilities, MissingAccountLabel,
};
pub use calendar::{
    CalendarDeltaChange, CalendarDeltaLink, CalendarDeltaPage, CalendarDeltaProgress,
    CalendarOccurrence, CalendarOccurrencePatch, CalendarOccurrenceTime,
    CalendarOccurrenceTimePatch, CalendarViewRange, CalendarViewReference,
    InvalidCalendarOccurrenceTime, InvalidCalendarViewRange, NewCalendarOccurrenceError,
};
pub use calendar_creation::{
    CalendarEventCreation, CalendarEventCreationId, CalendarEventDraft, CalendarTimeZoneId,
    InvalidCalendarEventCreation, InvalidCalendarEventCreationId, InvalidCalendarEventDraft,
    InvalidCalendarEventTimeZone, PendingCalendarEventCreation,
};
pub use calendar_edit::{
    CalendarEventUpdate, CalendarEventUpdateDraft, CalendarEventVersion,
    InvalidCalendarEventUpdateDraft, InvalidCalendarEventVersion, InvalidVersionedCalendarEvent,
    NoCalendarEventChanges, VersionedCalendarEvent,
};
pub use identifiers::{AccountId, EmptyIdentifier, EventId, FolderId, MessageId};
pub use mail::{
    FolderDisplayName, FolderParentError, FolderReference, FollowUpFlagStatus,
    InvalidFolderDisplayName, InvalidMailRecipient, InvalidMailRecipients, InvalidMailSubject,
    JunkStatus, MailDraft, MailFolder, MailFolderKind, MailFolderKindResolution,
    MailFolderKindStatus, MailForwardDraft, MailForwardHeaders, MailForwardSourceText,
    MailForwardSubmission, MailMessage, MailRecipient, MailRecipients, MailReplyAllDraft,
    MailReplyDraft, MailReplySource, MailSendOperationId, MailSendPhase,
    MailSendPhaseTransitionError, MailSendTarget, MailSubject, MessageBody, MessageBodyType,
    MessageDeltaChange, MessageDeltaLink, MessageDeltaPage, MessageDeltaProgress, MessageMetadata,
    MessageMetadataPatch, MessageOrigin, MessagePreview, PendingMailSend, PlainTextBody, ReadState,
    UnreadCount,
};
pub use mailbox::{EmptyMailboxAddress, Mailbox};
