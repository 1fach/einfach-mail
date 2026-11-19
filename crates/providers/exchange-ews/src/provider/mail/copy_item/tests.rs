use einfach_mail_domain::MessageId;
use ews::response::ResponseCode;

use super::{CopyConfirmationError, confirm_copy, parse_copy_item_response};

mod sequence;

const COPY_SUCCESS: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:CopyItemResponse>
      <m:ResponseMessages>
        <m:CopyItemResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
          <m:Items>
            <t:Message>
              <t:ItemId Id="synthetic-copied-message-id" ChangeKey="synthetic-copy-change-key" />
            </t:Message>
          </m:Items>
        </m:CopyItemResponseMessage>
      </m:ResponseMessages>
    </m:CopyItemResponse>
  </soap:Body>
</soap:Envelope>"#;

const COPY_REJECTED: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:CopyItemResponse>
      <m:ResponseMessages>
        <m:CopyItemResponseMessage ResponseClass="Error">
          <m:MessageText>Synthetic item not found</m:MessageText>
          <m:ResponseCode>ErrorItemNotFound</m:ResponseCode>
          <m:DescriptiveLinkKey>0</m:DescriptiveLinkKey>
          <m:Items />
        </m:CopyItemResponseMessage>
      </m:ResponseMessages>
    </m:CopyItemResponse>
  </soap:Body>
</soap:Envelope>"#;

const SOURCE_ID: &str = "synthetic-message-id";
const COPIED_ID: &str = "synthetic-copied-message-id";

fn source_message_id() -> MessageId {
    MessageId::try_from(SOURCE_ID.to_owned()).expect("synthetic source ID is valid")
}

fn copied_message_id() -> MessageId {
    MessageId::try_from(COPIED_ID.to_owned()).expect("synthetic copied ID is valid")
}

fn expected_copy_request() -> String {
    [
        r#"<?xml version="1.0" encoding="utf-8"?>"#,
        r#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/" "#,
        r#"xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">"#,
        r#"<soap:Header><t:RequestServerVersion Version="Exchange2013_SP1"/></soap:Header>"#,
        r#"<soap:Body><CopyItem xmlns="http://schemas.microsoft.com/exchange/services/2006/messages">"#,
        r#"<ToFolderId><t:FolderId Id="synthetic-destination-folder"/></ToFolderId>"#,
        r#"<ItemIds><t:ItemId Id="synthetic-message-id"/></ItemIds>"#,
        r#"<ReturnNewItemIds>true</ReturnNewItemIds></CopyItem></soap:Body></soap:Envelope>"#,
    ]
    .concat()
}

fn classify(document: &[u8]) -> Result<MessageId, CopyConfirmationError> {
    let parsed = match parse_copy_item_response(document) {
        Ok(parsed) => parsed,
        Err(_) => return Err(CopyConfirmationError::Unknown),
    };
    confirm_copy(parsed, &source_message_id())
}

fn mutated(document: &[u8], needle: &str, replacement: &str) -> Vec<u8> {
    let document = String::from_utf8(document.to_vec()).expect("synthetic SOAP fixture is UTF-8");
    assert!(
        document.contains(needle),
        "synthetic SOAP fixture contains {needle}"
    );
    document.replace(needle, replacement).into_bytes()
}

#[test]
fn ews_copy_item_confirms_exactly_one_new_message_id() {
    assert_eq!(classify(COPY_SUCCESS), Ok(copied_message_id()));

    let without_change_key = mutated(COPY_SUCCESS, " ChangeKey=\"synthetic-copy-change-key\"", "");
    assert_eq!(classify(&without_change_key), Ok(copied_message_id()));

    let warning = mutated(
        COPY_SUCCESS,
        "ResponseClass=\"Success\"",
        "ResponseClass=\"Warning\"",
    );
    let empty_id = mutated(COPY_SUCCESS, COPIED_ID, "");
    let same_id = mutated(COPY_SUCCESS, COPIED_ID, SOURCE_ID);
    let extra_item = mutated(
        COPY_SUCCESS,
        "</m:Items>",
        "<t:Message><t:ItemId Id=\"synthetic-extra-message-id\" /></t:Message></m:Items>",
    );
    let extra_response = mutated(
        COPY_SUCCESS,
        "</m:ResponseMessages>",
        "<m:CopyItemResponseMessage ResponseClass=\"Success\"><m:ResponseCode>NoError</m:ResponseCode></m:CopyItemResponseMessage></m:ResponseMessages>",
    );
    for (case, document) in [
        ("warning", warning),
        ("empty ID", empty_id),
        ("source ID", same_id),
        ("extra item", extra_item),
        ("extra response", extra_response),
    ] {
        assert_eq!(
            classify(&document),
            Err(CopyConfirmationError::Unknown),
            "{case}"
        );
    }

    let mut mismatched =
        parse_copy_item_response(COPY_SUCCESS).expect("synthetic success response parses");
    mismatched.response_messages.clear();
    assert_eq!(
        confirm_copy(mismatched, &source_message_id()),
        Err(CopyConfirmationError::Unknown),
        "typed and raw response counts must agree",
    );
}

#[test]
fn ews_copy_item_maps_one_matching_error_as_failure() {
    assert_eq!(
        classify(COPY_REJECTED),
        Err(CopyConfirmationError::Rejected(
            ResponseCode::ErrorItemNotFound
        )),
    );

    let error_with_item = mutated(
        COPY_REJECTED,
        "<m:Items />",
        "<m:Items><t:Message><t:ItemId Id=\"synthetic-copied-message-id\" /></t:Message></m:Items>",
    );
    let error_with_no_error = mutated(COPY_REJECTED, "ErrorItemNotFound", "NoError");
    let malformed_error = b"<not-xml";
    for (case, document) in [
        ("error carries an item", error_with_item.as_slice()),
        ("error carries NoError", error_with_no_error.as_slice()),
        ("malformed error", malformed_error.as_slice()),
    ] {
        assert_eq!(
            classify(document),
            Err(CopyConfirmationError::Unknown),
            "{case}"
        );
    }

    let mut mismatched_error =
        parse_copy_item_response(COPY_REJECTED).expect("synthetic rejected response parses");
    mismatched_error.response_messages[0].response_code = Some(ResponseCode::ErrorFolderNotFound);
    assert_eq!(
        confirm_copy(mismatched_error, &source_message_id()),
        Err(CopyConfirmationError::Unknown),
        "typed and raw error codes must agree",
    );

    let mut error_count_mismatch =
        parse_copy_item_response(COPY_REJECTED).expect("synthetic rejected response parses");
    error_count_mismatch.response_messages.clear();
    assert_eq!(
        confirm_copy(error_count_mismatch, &source_message_id()),
        Err(CopyConfirmationError::Unknown),
        "typed and raw error counts must agree",
    );
}

#[test]
fn copy_write_error_maps_unknown_outcome() {
    use crate::transport::{EwsStateWriteError, EwsWriteError, Throttle};

    for error in [
        EwsWriteError::OutcomeUnknown,
        EwsWriteError::from(EwsStateWriteError::OutcomeUnknown),
        EwsWriteError::from(EwsStateWriteError::Throttled(Throttle::unadvised())),
    ] {
        assert_eq!(
            super::map_unconfirmed_ews_copy(error),
            einfach_mail_application::MailOperationError::CopyOutcomeUnknown,
        );
    }
}
