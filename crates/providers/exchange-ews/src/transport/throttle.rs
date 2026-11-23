//! Throttling signals from Exchange and the bounded back-off for safe reads.

use std::{str, time::Duration};

use quick_xml::{
    NsReader, Reader,
    events::{BytesStart, Event},
    name::ResolveResult,
};
use reqwest::StatusCode;

const EWS_MESSAGES_NAMESPACE: &[u8] =
    b"http://schemas.microsoft.com/exchange/services/2006/messages";
const EWS_RESPONSE_MESSAGE_SUFFIX: &[u8] = b"ResponseMessage";

/// The longest advised interval kept from a server hint.
///
/// `BackOffMilliseconds` is server-controlled and can be as large as `u32::MAX`
/// or more. The cap keeps the hint shown to the user plausible.
const MAX_ADVISED_BACK_OFF: Duration = Duration::from_secs(5 * 60);

/// Sends a safe read may make, including the first one.
///
/// This matches the Graph provider's one attempt plus two retries.
const MAX_ATTEMPTS: u32 = 3;

/// Total time one read may spend waiting between attempts.
///
/// Microsoft documents no ceiling. The worker serves one request at a time, so
/// a longer wait would hold every queued request behind a busy server.
const MAX_TOTAL_WAIT: Duration = Duration::from_secs(30);

/// Wait before the first retry when the server gave no usable interval.
///
/// Later retries double it.
const UNADVISED_FIRST_WAIT: Duration = Duration::from_secs(2);

const BACK_OFF_VALUE_NAME: &[u8] = b"BackOffMilliseconds";
const SERVER_BUSY: &[u8] = b"ErrorServerBusy";
const INTERNAL_SERVER_ERROR: &[u8] = b"ErrorInternalServerError";
const MAX_BACK_OFF_TEXT_BYTES: usize = 32;

/// A request from the server to wait before sending more requests.
#[derive(Clone, Copy, Debug, Eq, PartialEq)]
pub(crate) struct Throttle {
    advised: Option<Duration>,
}

impl Throttle {
    pub(crate) fn advised(back_off: Duration) -> Self {
        Self {
            advised: Some(back_off.min(MAX_ADVISED_BACK_OFF)),
        }
    }

    pub(crate) fn unadvised() -> Self {
        Self { advised: None }
    }

    /// Returns the capped interval that the server advised.
    ///
    /// `None` means that the server sent no `BackOffMilliseconds` value or one
    /// that is not a non-negative integer.
    pub(crate) fn retry_after(self) -> Option<Duration> {
        self.advised
    }

    /// Reads a throttling signal from one HTTP response.
    ///
    /// Microsoft documents three shapes. HTTP 503 means requests are queuing
    /// with IIS. HTTP 500 carries an `ErrorServerBusy` fault. HTTP 200 carries
    /// an EWS response message with class `Error` and code
    /// `ErrorInternalServerError`; an inner `ErrorServerBusy` may be present.
    /// Any other response is not a signal.
    ///
    /// The class, namespace, and direct-child checks identify the outer EWS
    /// schema response code so a warning or nested value cannot trigger retry.
    pub(super) fn from_response(status: StatusCode, body: &[u8]) -> Option<Self> {
        match status {
            StatusCode::SERVICE_UNAVAILABLE => Some(Self::unadvised()),
            StatusCode::INTERNAL_SERVER_ERROR => scan_body(body, &[SERVER_BUSY]),
            StatusCode::OK => scan_http_200_response(body),
            _ => None,
        }
    }
}

fn scan_http_200_response(body: &[u8]) -> Option<Throttle> {
    has_http_200_error_response_code(body)
        .then(|| scan_body(body, &[INTERNAL_SERVER_ERROR]))
        .flatten()
}

fn has_http_200_error_response_code(body: &[u8]) -> bool {
    let mut reader = NsReader::from_reader(body);
    reader.config_mut().trim_text(true);
    let mut scan = Http200ResponseScan::default();

    loop {
        let Ok((namespace, event)) = reader.read_resolved_event() else {
            return false;
        };
        if let Some(found) = scan.visit_event(namespace, event) {
            return found;
        }
    }
}

#[derive(Default)]
struct Http200ResponseScan {
    elements: Vec<Http200ElementContext>,
    error_code_found: bool,
}

impl Http200ResponseScan {
    fn visit_event(&mut self, namespace: ResolveResult<'_>, event: Event<'_>) -> Option<bool> {
        match event {
            Event::Eof => Some(self.error_code_found && self.elements.is_empty()),
            Event::Start(element) => self.push_element(namespace, &element),
            Event::Empty(_) if self.elements.len() >= super::MAX_SOAP_DEPTH => Some(false),
            Event::Text(text) => {
                let text: &[u8] = text.as_ref();
                self.error_code_found |= self.elements.last().is_some_and(|element| {
                    element.is_error_response_code && text == INTERNAL_SERVER_ERROR
                });
                None
            }
            Event::End(_) if self.elements.pop().is_none() => Some(false),
            _ => None,
        }
    }

    fn push_element(
        &mut self,
        namespace: ResolveResult<'_>,
        element: &BytesStart<'_>,
    ) -> Option<bool> {
        if self.elements.len() >= super::MAX_SOAP_DEPTH {
            return Some(false);
        }
        let parent = self.elements.last();
        self.elements.push(Http200ElementContext::from_start(
            &namespace, element, parent,
        ));
        None
    }
}

struct Http200ElementContext {
    is_response_messages: bool,
    is_error_response_message: bool,
    is_error_response_code: bool,
}

impl Http200ElementContext {
    fn from_start(
        namespace: &ResolveResult<'_>,
        element: &BytesStart<'_>,
        parent: Option<&Self>,
    ) -> Self {
        let local_name = element.local_name();
        let is_messages_namespace = is_ews_messages_element(namespace);
        let is_response_message = parent.is_some_and(|parent| parent.is_response_messages)
            && is_messages_namespace
            && local_name.as_ref().ends_with(EWS_RESPONSE_MESSAGE_SUFFIX);
        Self {
            is_response_messages: is_messages_namespace
                && local_name.as_ref() == b"ResponseMessages",
            is_error_response_message: is_response_message && has_error_response_class(element),
            is_error_response_code: is_messages_namespace
                && local_name.as_ref() == b"ResponseCode"
                && parent.is_some_and(|parent| parent.is_error_response_message),
        }
    }
}

fn is_ews_messages_element(namespace: &ResolveResult<'_>) -> bool {
    matches!(namespace, ResolveResult::Bound(uri) if uri.as_ref() == EWS_MESSAGES_NAMESPACE)
}

fn has_error_response_class(element: &BytesStart<'_>) -> bool {
    let mut response_class_seen = false;
    for attribute in element.attributes().with_checks(true) {
        let Ok(attribute) = attribute else {
            return false;
        };
        if attribute.key.as_ref() == b"ResponseClass" {
            if response_class_seen || attribute.value.as_ref() != b"Error" {
                return false;
            }
            response_class_seen = true;
        }
    }
    response_class_seen
}

/// Tracks the attempts and waiting time that one read has used.
#[derive(Debug, Default)]
pub(super) struct RetryBudget {
    sends: u32,
    waited: Duration,
}

impl RetryBudget {
    /// Records one throttled send and returns how long to wait before the next.
    ///
    /// Returns the throttle back as the error once another send would exceed
    /// the attempt limit or the total wait limit. The wait is the advised
    /// interval, or a doubling fallback when the server gave none.
    pub(super) fn next_wait(&mut self, throttle: Throttle) -> Result<Duration, Throttle> {
        self.sends = self.sends.saturating_add(1);
        if self.sends >= MAX_ATTEMPTS {
            return Err(throttle);
        }
        let wait = throttle.advised.unwrap_or_else(|| self.fallback_wait());
        let waited = self.waited.checked_add(wait).ok_or(throttle)?;
        if waited > MAX_TOTAL_WAIT {
            return Err(throttle);
        }
        self.waited = waited;
        Ok(wait)
    }

    fn fallback_wait(&self) -> Duration {
        UNADVISED_FIRST_WAIT.saturating_mul(2_u32.saturating_pow(self.sends.saturating_sub(1)))
    }
}

fn scan_body(body: &[u8], codes: &[&[u8]]) -> Option<Throttle> {
    if !codes.iter().any(|code| contains(body, code)) {
        return None;
    }
    let mut reader = Reader::from_reader(body);
    reader.config_mut().trim_text(true);
    let mut scan = BodyScan::new(codes);
    loop {
        match reader.read_event() {
            Ok(Event::Eof) | Err(_) => break,
            Ok(event) => scan.visit(event),
        }
    }
    scan.finish()
}

/// Collects the throttle evidence from the events of one response body.
struct BodyScan<'a> {
    codes: &'a [&'a [u8]],
    inside: Inside,
    throttled: bool,
    back_off_text: Option<String>,
}

#[derive(Clone, Copy)]
enum Inside {
    Nothing,
    ResponseCode,
    BackOffValue,
}

impl<'a> BodyScan<'a> {
    fn new(codes: &'a [&'a [u8]]) -> Self {
        Self {
            codes,
            inside: Inside::Nothing,
            throttled: false,
            back_off_text: None,
        }
    }

    fn visit(&mut self, event: Event<'_>) {
        match event {
            Event::Start(start) => self.inside = classify_start(&start),
            Event::Empty(start) => {
                if matches!(classify_start(&start), Inside::BackOffValue) {
                    self.back_off_text.get_or_insert_with(String::new);
                }
            }
            Event::Text(text) => self.visit_text(&text),
            Event::End(_) => self.inside = Inside::Nothing,
            _ => {}
        }
    }

    fn visit_text(&mut self, text: &[u8]) {
        match self.inside {
            Inside::ResponseCode => self.throttled |= self.codes.contains(&text),
            Inside::BackOffValue if self.back_off_text.is_none() => {
                self.back_off_text = Some(bounded_text(text));
            }
            Inside::BackOffValue | Inside::Nothing => {}
        }
    }

    fn finish(self) -> Option<Throttle> {
        self.throttled.then(|| {
            self.back_off_text
                .map_or_else(Throttle::unadvised, |text| from_back_off(&text))
        })
    }
}

fn classify_start(start: &BytesStart<'_>) -> Inside {
    match start.local_name().as_ref() {
        b"ResponseCode" => Inside::ResponseCode,
        b"Value" if names_back_off(start) => Inside::BackOffValue,
        _ => Inside::Nothing,
    }
}

fn names_back_off(start: &BytesStart<'_>) -> bool {
    start.attributes().flatten().any(|attribute| {
        attribute.key.as_ref() == b"Name" && attribute.value.as_ref() == BACK_OFF_VALUE_NAME
    })
}

fn bounded_text(text: &[u8]) -> String {
    let end = text.len().min(MAX_BACK_OFF_TEXT_BYTES);
    String::from_utf8_lossy(&text[..end]).trim().to_owned()
}

/// Reads a `BackOffMilliseconds` text as a capped interval.
///
/// Only a non-empty run of ASCII digits is an interval. A value too large for
/// `u64` is still an interval and takes the cap. Anything else gives no hint.
fn from_back_off(text: &str) -> Throttle {
    if text.is_empty() || !text.bytes().all(|byte| byte.is_ascii_digit()) {
        return Throttle::unadvised();
    }
    let milliseconds = text.parse::<u64>().unwrap_or(u64::MAX);
    Throttle::advised(Duration::from_millis(milliseconds))
}

fn contains(haystack: &[u8], needle: &[u8]) -> bool {
    haystack
        .windows(needle.len())
        .any(|window| window == needle)
}

#[cfg(test)]
mod tests;
