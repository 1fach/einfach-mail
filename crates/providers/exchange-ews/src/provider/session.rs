use std::sync::Arc;

use einfach_mail_application::{
    AccountOperationError, CalendarOperationError, ExchangeEwsAccountSettings,
    ExchangeEwsConnectionInput, MailOperationError,
};
use einfach_mail_domain::{
    AccountCapabilities, AccountId, AccountProfile, MailAction, MailCapabilities,
};
use secrecy::SecretString;
use sha2::{Digest, Sha256};
use tokio::sync::RwLock;

use crate::{
    auth::MAX_CREDENTIAL_BYTES,
    error::EwsError,
    transport::{EwsTransport, parse_endpoint},
    wire::ExchangeProductVersion,
};

/// The EWS mail writes that are implemented and enabled.
///
/// A server at or above the write minimum advertises each of them (ADR 0068, point 2).
const EWS_MAIL_ACTIONS: &[MailAction] = &[
    MailAction::SetReadState,
    MailAction::SetFollowUpFlagStatus,
    MailAction::Move,
    MailAction::Delete,
    MailAction::SetJunkStatus,
    MailAction::Copy,
    MailAction::CreateFolder,
    MailAction::RenameFolder,
    MailAction::MoveFolder,
];

pub(super) struct EwsSession {
    pub(super) profile: AccountProfile,
    pub(super) transport: EwsTransport,
}

pub(super) async fn session_for_mail(
    sessions: &RwLock<Option<Arc<EwsSession>>>,
    account_id: &AccountId,
) -> Result<Arc<EwsSession>, MailOperationError> {
    let session = sessions
        .read()
        .await
        .clone()
        .ok_or(MailOperationError::SignInRequired)?;
    if session.profile.id() != account_id {
        return Err(MailOperationError::AccountMismatch);
    }
    Ok(session)
}

pub(super) async fn session_for_calendar(
    sessions: &RwLock<Option<Arc<EwsSession>>>,
    account_id: &AccountId,
) -> Result<Arc<EwsSession>, CalendarOperationError> {
    let session = sessions
        .read()
        .await
        .clone()
        .ok_or(CalendarOperationError::SignInRequired)?;
    if session.profile.id() != account_id {
        return Err(CalendarOperationError::AccountMismatch);
    }
    Ok(session)
}

impl EwsSession {
    /// Returns `UnsupportedOperation` when the session profile lacks `action`.
    pub(super) fn require_mail_action(&self, action: MailAction) -> Result<(), MailOperationError> {
        if self.profile.capabilities().mail().supports(action) {
            Ok(())
        } else {
            Err(MailOperationError::UnsupportedOperation)
        }
    }

    pub(super) fn new(
        settings: ExchangeEwsAccountSettings,
        password: SecretString,
    ) -> Result<Self, EwsError> {
        let profile =
            profile_for(&settings, None).map_err(|_| EwsError::InvalidConnectionDetails)?;
        let transport = EwsTransport::new(
            settings.endpoint(),
            settings.username().to_owned(),
            password,
        )?;
        Ok(Self { profile, transport })
    }
}

pub(super) fn validate_settings(
    input: &ExchangeEwsConnectionInput,
) -> Result<ExchangeEwsAccountSettings, AccountOperationError> {
    let endpoint = input.endpoint().trim();
    let mailbox = input.mailbox_address().trim();
    let username = input.username().trim();
    let password = input.expose_password();
    if endpoint.is_empty()
        || endpoint.len() > 2 * 1024
        || mailbox.is_empty()
        || mailbox.len() > 512
        || username.is_empty()
        || username.len() > 512
        || password.is_empty()
        || password.len() > MAX_CREDENTIAL_BYTES
        || [endpoint, mailbox, username, password]
            .iter()
            .any(|value| value.chars().any(char::is_control))
    {
        return Err(AccountOperationError::InvalidConnectionDetails);
    }
    let settings = ExchangeEwsAccountSettings::new(
        endpoint.to_owned(),
        mailbox.to_owned(),
        username.to_owned(),
    );
    profile_for(&settings, None).map_err(|_| AccountOperationError::InvalidConnectionDetails)?;
    Ok(settings)
}

pub(super) fn profile_for(
    settings: &ExchangeEwsAccountSettings,
    server_version: Option<ExchangeProductVersion>,
) -> Result<AccountProfile, EwsError> {
    let parsed_endpoint = parse_endpoint(settings.endpoint())?;
    let mailbox_address = settings.mailbox_address().trim();
    let account_key = format!(
        "{}\n{}",
        parsed_endpoint.as_str(),
        mailbox_address.to_ascii_lowercase()
    );
    let id = AccountId::try_from(format!("ews:{}", hex::encode(Sha256::digest(account_key))))
        .map_err(|_| EwsError::InvalidConnectionDetails)?;
    let mail_capabilities =
        if server_version.is_some_and(ExchangeProductVersion::meets_mail_write_minimum) {
            MailCapabilities::from_actions(EWS_MAIL_ACTIONS.iter().copied())
        } else {
            MailCapabilities::read_only()
        };
    AccountProfile::try_new(
        id,
        Some(mailbox_address.to_owned()),
        Some(mailbox_address.to_owned()),
        Some(settings.username().to_owned()),
        AccountCapabilities::new(mail_capabilities, super::calendar_capabilities()),
    )
    .map_err(|_| EwsError::InvalidConnectionDetails)
}
