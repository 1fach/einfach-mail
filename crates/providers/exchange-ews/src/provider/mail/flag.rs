use einfach_mail_application::MailOperationError;
use einfach_mail_domain::{FollowUpFlagStatus, MessageId};
use ews::{FlagStatus, Message};
use quick_xml::{
    NsReader, Writer,
    events::{BytesEnd, BytesStart, Event},
    name::ResolveResult,
};

use super::{
    fresh_message_for_write, read_fresh_message,
    read_state::{CurrentEwsItemVersion, state_update_request},
    send_state_update,
};
use crate::{error::EwsError, provider::session::EwsSession, transport::serialize_soap_request};

const EWS_TYPES_NAMESPACE: &[u8] = b"http://schemas.microsoft.com/exchange/services/2006/types";
const FLAG_FIELD_URI: &str = "item:Flag";
const FLAG_PROPERTIES: &[&str] = &[FLAG_FIELD_URI];

/// Maps the `Flag` of a message. A message without a `FlagStatus` is not flagged.
pub(super) fn follow_up_flag_status(message: &Message) -> FollowUpFlagStatus {
    match message
        .flag
        .as_ref()
        .and_then(|flag| flag.flag_status.as_ref())
    {
        Some(FlagStatus::Flagged) => FollowUpFlagStatus::Flagged,
        Some(FlagStatus::Complete) => FollowUpFlagStatus::Complete,
        Some(FlagStatus::NotFlagged) | None => FollowUpFlagStatus::NotFlagged,
    }
}

/// A follow-up flag status that the write can set.
///
/// `Complete` is not one of them, because it needs a `CompleteDate` and the request sends
/// no dates.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(super) enum FlagWrite {
    Flagged,
    NotFlagged,
}

impl FlagWrite {
    /// Returns the write for `status`, or `UnsupportedOperation` for `Complete`.
    pub(super) fn from_status(status: FollowUpFlagStatus) -> Result<Self, MailOperationError> {
        match status {
            FollowUpFlagStatus::Flagged => Ok(Self::Flagged),
            FollowUpFlagStatus::NotFlagged => Ok(Self::NotFlagged),
            FollowUpFlagStatus::Complete => Err(MailOperationError::UnsupportedOperation),
        }
    }

    fn status(self) -> FollowUpFlagStatus {
        match self {
            Self::Flagged => FollowUpFlagStatus::Flagged,
            Self::NotFlagged => FollowUpFlagStatus::NotFlagged,
        }
    }

    fn ews_status(self) -> FlagStatus {
        match self {
            Self::Flagged => FlagStatus::Flagged,
            Self::NotFlagged => FlagStatus::NotFlagged,
        }
    }
}

/// Sets the follow-up flag of one message and returns the status that a read confirmed.
///
/// The read, the update, and the read-back share one request sequence. An item that
/// already has the requested status receives no update, which keeps the dates of a flag
/// that another client set. After an update, only a read-back that shows the requested
/// status confirms it, because an `UpdateItem` response does not return the flag.
pub(super) async fn update_message_follow_up_flag(
    session: &EwsSession,
    message_id: &MessageId,
    requested: FlagWrite,
) -> Result<FollowUpFlagStatus, MailOperationError> {
    let sequence = session.transport.sequence().await;
    let (current, message) =
        fresh_message_for_write(&sequence, message_id, FLAG_PROPERTIES).await?;
    if follow_up_flag_status(&message) == requested.status() {
        return Ok(requested.status());
    }
    let request =
        serialize_flag_update_request(&current, requested).map_err(MailOperationError::from)?;
    send_state_update(&sequence, &request, message_id).await?;

    // The update was dispatched, so any failure of the read-back leaves the outcome unknown.
    let (_, _, message) = read_fresh_message(&sequence, message_id, FLAG_PROPERTIES)
        .await
        .map_err(|_| MailOperationError::MessageUpdateOutcomeUnknown)?;
    let confirmed = follow_up_flag_status(&message);
    if confirmed == requested.status() {
        Ok(confirmed)
    } else {
        Err(MailOperationError::MessageUpdateOutcomeUnknown)
    }
}

/// Serializes the `UpdateItem` that sets only the `FlagStatus` of the flag.
///
/// The request has no dates and no extended property.
fn serialize_flag_update_request(
    current: &CurrentEwsItemVersion,
    requested: FlagWrite,
) -> Result<Vec<u8>, EwsError> {
    let request = state_update_request(
        current,
        FLAG_FIELD_URI,
        Message {
            flag: Some(ews::Flag {
                flag_status: Some(requested.ews_status()),
                start_date: None,
                due_date: None,
                complete_date: None,
            }),
            ..Message::default()
        },
    );
    qualify_flag_status(&serialize_soap_request(request)?)
}

/// Where the scan is in the serialized document.
enum FlagScan {
    /// Outside the `Flag` element. `seen` is set once a `Flag` has closed.
    Outside { seen: bool },
    /// Directly inside the `Flag` element, which uses `prefix`.
    InFlag { prefix: String, status_seen: bool },
    /// Inside the `FlagStatus` element. `renamed` is set when its tags get `prefix`.
    InStatus { prefix: String, renamed: bool },
}

/// Qualifies the `FlagStatus` child of the one `Flag` element with the prefix of `Flag`.
///
/// The pinned `ews` crate serializes `FlagStatus` without a prefix, which puts it in the
/// namespace of the enclosing `UpdateItem` instead of the types namespace of `Flag`. Only
/// the start and end tag names of that element change. A child that is already in the
/// types namespace passes unchanged.
///
/// Fails unless the document has exactly one `Flag` element in the types namespace with a
/// prefix and exactly one `FlagStatus` child with no element children. The child may be
/// empty. It must have no attributes when it is renamed; an already-qualified child keeps
/// its attributes.
fn qualify_flag_status(document: &[u8]) -> Result<Vec<u8>, EwsError> {
    let mut reader = NsReader::from_reader(document);
    let mut writer = Writer::new(Vec::with_capacity(document.len() + 16));
    let mut scan = FlagScan::Outside { seen: false };

    loop {
        let (namespace, event) = reader
            .read_resolved_event()
            .map_err(|_| EwsError::InvalidResponse)?;
        let (next, event) = match event {
            Event::Eof => break,
            Event::Start(element) => scan.start(&namespace, element)?,
            Event::Empty(element) => scan.empty(&namespace, element)?,
            Event::End(element) => scan.end(element),
            event => (scan, event),
        };
        scan = next;
        writer
            .write_event(event.into_owned())
            .map_err(|_| EwsError::InvalidResponse)?;
    }

    match scan {
        FlagScan::Outside { seen: true } => Ok(writer.into_inner()),
        _ => Err(EwsError::InvalidResponse),
    }
}

impl FlagScan {
    /// Moves past a start tag and returns the event to write for it.
    fn start<'a>(
        self,
        namespace: &ResolveResult<'_>,
        element: BytesStart<'a>,
    ) -> Result<(Self, Event<'a>), EwsError> {
        match self {
            Self::Outside { seen } if is_types_element(namespace, &element, b"Flag") => {
                if seen {
                    return Err(EwsError::InvalidResponse);
                }
                let scan = Self::InFlag {
                    prefix: element_prefix(&element)?,
                    status_seen: false,
                };
                Ok((scan, Event::Start(element)))
            }
            Self::Outside { .. } => Ok((self, Event::Start(element))),
            Self::InFlag {
                prefix,
                status_seen: false,
            } if element.local_name().as_ref() == b"FlagStatus" => {
                Self::open_status(prefix, namespace, element)
            }
            Self::InFlag { .. } | Self::InStatus { .. } => Err(EwsError::InvalidResponse),
        }
    }

    fn open_status<'a>(
        prefix: String,
        namespace: &ResolveResult<'_>,
        element: BytesStart<'a>,
    ) -> Result<(Self, Event<'a>), EwsError> {
        if is_types_element(namespace, &element, b"FlagStatus") {
            let scan = Self::InStatus {
                prefix,
                renamed: false,
            };
            return Ok((scan, Event::Start(element)));
        }
        if element.attributes().next().is_some() {
            return Err(EwsError::InvalidResponse);
        }
        let renamed = BytesStart::new(format!("{prefix}:FlagStatus"));
        let scan = Self::InStatus {
            prefix,
            renamed: true,
        };
        Ok((scan, Event::Start(renamed)))
    }

    /// Passes an empty element outside `Flag`. An empty element in `Flag` has no status.
    fn empty<'a>(
        self,
        namespace: &ResolveResult<'_>,
        element: BytesStart<'a>,
    ) -> Result<(Self, Event<'a>), EwsError> {
        match self {
            Self::Outside { .. } if !is_types_element(namespace, &element, b"Flag") => {
                Ok((self, Event::Empty(element)))
            }
            Self::Outside { .. } | Self::InFlag { .. } | Self::InStatus { .. } => {
                Err(EwsError::InvalidResponse)
            }
        }
    }

    /// Moves past an end tag and returns the event to write for it.
    fn end(self, element: BytesEnd<'_>) -> (Self, Event<'_>) {
        match self {
            Self::InStatus { prefix, renamed } => {
                let event = if renamed {
                    Event::End(BytesEnd::new(format!("{prefix}:FlagStatus")))
                } else {
                    Event::End(element)
                };
                let scan = Self::InFlag {
                    prefix,
                    status_seen: true,
                };
                (scan, event)
            }
            Self::InFlag {
                status_seen: true, ..
            } => (Self::Outside { seen: true }, Event::End(element)),
            Self::InFlag { .. } | Self::Outside { .. } => (self, Event::End(element)),
        }
    }
}

fn is_types_element(
    namespace: &ResolveResult<'_>,
    element: &BytesStart<'_>,
    local_name: &[u8],
) -> bool {
    element.local_name().as_ref() == local_name
        && matches!(namespace, ResolveResult::Bound(uri) if uri.as_ref() == EWS_TYPES_NAMESPACE)
}

fn element_prefix(element: &BytesStart<'_>) -> Result<String, EwsError> {
    let prefix = element
        .name()
        .prefix()
        .ok_or(EwsError::InvalidResponse)?
        .into_inner();
    String::from_utf8(prefix.to_vec()).map_err(|_| EwsError::InvalidResponse)
}

#[cfg(test)]
mod tests;
