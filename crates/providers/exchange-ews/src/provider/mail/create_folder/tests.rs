use einfach_mail_domain::{FolderId, FolderReference};
use ews::response::ResponseCode;

use super::{CreateConfirmationError, confirm_create_folder, parse_create_folder_response};

mod sequence;

const CREATE_SUCCESS: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:CreateFolderResponse>
      <m:ResponseMessages>
        <m:CreateFolderResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
          <m:Folders>
            <t:Folder>
              <t:FolderId Id="synthetic-created-folder-id" />
              <t:ParentFolderId Id="synthetic-parent-folder-id" />
              <t:FolderClass>IPF.Note</t:FolderClass>
            </t:Folder>
          </m:Folders>
        </m:CreateFolderResponseMessage>
      </m:ResponseMessages>
    </m:CreateFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const CREATE_ROOT_SUCCESS: &[u8] = br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:CreateFolderResponse>
      <m:ResponseMessages>
        <m:CreateFolderResponseMessage ResponseClass="Success">
          <m:ResponseCode>NoError</m:ResponseCode>
          <m:Folders><t:Folder><t:FolderId Id="synthetic-created-folder-id" /></t:Folder></m:Folders>
        </m:CreateFolderResponseMessage>
      </m:ResponseMessages>
    </m:CreateFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const CREATE_REJECTED: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages"
             xmlns:t="http://schemas.microsoft.com/exchange/services/2006/types">
    <m:CreateFolderResponse>
      <m:ResponseMessages>
        <m:CreateFolderResponseMessage ResponseClass="Error">
          <m:MessageText>Synthetic folder already exists</m:MessageText>
          <m:ResponseCode>ErrorFolderExists</m:ResponseCode>
          <m:DescriptiveLinkKey>0</m:DescriptiveLinkKey>
          <m:Folders />
        </m:CreateFolderResponseMessage>
      </m:ResponseMessages>
    </m:CreateFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

const CREATE_NO_MESSAGES: &[u8] =
    br#"<soap:Envelope xmlns:soap="http://schemas.xmlsoap.org/soap/envelope/">
  <soap:Header />
  <soap:Body xmlns:m="http://schemas.microsoft.com/exchange/services/2006/messages">
    <m:CreateFolderResponse><m:ResponseMessages /></m:CreateFolderResponse>
  </soap:Body>
</soap:Envelope>"#;

fn folder_id(value: &str) -> FolderId {
    FolderId::try_from(value.to_owned()).expect("synthetic folder ID is non-empty")
}

fn parent_folder() -> FolderReference {
    FolderReference::new(
        einfach_mail_domain::AccountId::try_from("synthetic-account-id".to_owned())
            .expect("synthetic account ID is valid"),
        folder_id("synthetic-parent-folder-id"),
    )
}

fn classify(
    document: &[u8],
    requested_parent: Option<&FolderReference>,
) -> Result<FolderId, CreateConfirmationError> {
    let parsed = match parse_create_folder_response(document) {
        Ok(parsed) => parsed,
        Err(_) => return Err(CreateConfirmationError::Unknown),
    };
    confirm_create_folder(parsed, requested_parent)
}

fn mutated(document: &[u8], needle: &str, replacement: &str) -> Vec<u8> {
    let document = String::from_utf8(document.to_vec()).expect("synthetic SOAP is UTF-8");
    assert!(
        document.contains(needle),
        "synthetic SOAP contains {needle}"
    );
    document.replace(needle, replacement).into_bytes()
}

fn wrong_messages_namespace_response() -> Vec<u8> {
    mutated(
        CREATE_ROOT_SUCCESS,
        "http://schemas.microsoft.com/exchange/services/2006/messages",
        "urn:wrong-messages",
    )
}

fn wrong_types_namespace_response() -> Vec<u8> {
    mutated(
        CREATE_ROOT_SUCCESS,
        "http://schemas.microsoft.com/exchange/services/2006/types",
        "urn:wrong-types",
    )
}

fn wrong_nested_parent_id_namespace_response() -> Vec<u8> {
    mutated(
        CREATE_SUCCESS,
        "<t:ParentFolderId Id=\"synthetic-parent-folder-id\" />",
        "<t:ParentFolderId Id=\"synthetic-parent-folder-id\"><x:FolderId xmlns:x=\"urn:wrong-types\" Id=\"synthetic-parent-folder-id\" /></t:ParentFolderId>",
    )
}

#[test]
fn ews_create_folder_confirms_one_folder_id_and_matching_child_parent() {
    let parsed = parse_create_folder_response(CREATE_SUCCESS)
        .expect("synthetic child response parses in both response decoders");
    assert_eq!(parsed.raw_messages[0].folder_count(), 1);
    assert_eq!(parsed.response.messages.len(), 1);
    assert_eq!(
        confirm_create_folder(parsed, Some(&parent_folder())),
        Ok(folder_id("synthetic-created-folder-id")),
    );
    assert_eq!(
        classify(CREATE_ROOT_SUCCESS, None),
        Ok(folder_id("synthetic-created-folder-id")),
    );
}

#[test]
fn ews_create_folder_rejects_wrong_messages_and_types_namespaces() {
    for (case, response) in [
        (
            "wrong messages namespace",
            wrong_messages_namespace_response(),
        ),
        ("wrong types namespace", wrong_types_namespace_response()),
    ] {
        assert_eq!(
            classify(&response, None),
            Err(CreateConfirmationError::Unknown),
            "{case}",
        );
    }
}

#[test]
fn ews_create_folder_rejects_wrong_nested_parent_id_namespace() {
    assert_eq!(
        classify(
            &wrong_nested_parent_id_namespace_response(),
            Some(&parent_folder())
        ),
        Err(CreateConfirmationError::Unknown),
    );
}

#[test]
fn ews_create_folder_accepts_only_one_matching_explicit_rejection() {
    assert_eq!(
        classify(CREATE_REJECTED, None),
        Err(CreateConfirmationError::Rejected(
            ResponseCode::ErrorFolderExists
        )),
    );

    let error_with_folder = mutated(
        CREATE_REJECTED,
        "<m:Folders />",
        "<m:Folders><t:Folder><t:FolderId Id=\"synthetic-created-folder-id\" /></t:Folder></m:Folders>",
    );
    let error_with_no_error = mutated(CREATE_REJECTED, "ErrorFolderExists", "NoError");
    for (case, response) in [
        ("error includes a folder", error_with_folder),
        ("error reports NoError", error_with_no_error),
    ] {
        assert_eq!(
            classify(&response, None),
            Err(CreateConfirmationError::Unknown),
            "{case}",
        );
    }
}

#[test]
fn ews_create_folder_rejects_warning_and_mismatched_response_class_or_code() {
    let warning = mutated(
        CREATE_SUCCESS,
        "ResponseClass=\"Success\"",
        "ResponseClass=\"Warning\"",
    );
    let class_code_mismatch = mutated(
        CREATE_SUCCESS,
        "<m:ResponseCode>NoError",
        "<m:ResponseCode>ErrorFolderExists",
    );
    let wrong_parent = mutated(
        CREATE_SUCCESS,
        "Id=\"synthetic-parent-folder-id\"",
        "Id=\"synthetic-other-parent-id\"",
    );
    let wrong_class = mutated(
        CREATE_SUCCESS,
        "<t:FolderClass>IPF.Note",
        "<t:FolderClass>IPF.Contact",
    );
    let root_with_unverifiable_parent = mutated(
        CREATE_ROOT_SUCCESS,
        "<t:FolderId Id=\"synthetic-created-folder-id\" />",
        "<t:FolderId Id=\"synthetic-created-folder-id\" /><t:ParentFolderId Id=\"synthetic-root-id\" />",
    );

    for (case, response, parent) in [
        ("warning", warning, Some(parent_folder())),
        (
            "response class/code mismatch",
            class_code_mismatch,
            Some(parent_folder()),
        ),
        ("wrong parent", wrong_parent, Some(parent_folder())),
        ("wrong folder class", wrong_class, Some(parent_folder())),
        (
            "root parent cannot be verified",
            root_with_unverifiable_parent,
            None,
        ),
    ] {
        assert_eq!(
            classify(&response, parent.as_ref()),
            Err(CreateConfirmationError::Unknown),
            "{case}",
        );
    }
}

#[test]
fn ews_create_folder_rejects_missing_empty_extra_or_unexpected_folder_results() {
    let missing_id = mutated(
        CREATE_ROOT_SUCCESS,
        "<t:FolderId Id=\"synthetic-created-folder-id\" />",
        "",
    );
    let empty_id = mutated(CREATE_ROOT_SUCCESS, "synthetic-created-folder-id", "");
    let extra_folder = mutated(
        CREATE_ROOT_SUCCESS,
        "</m:Folders>",
        "<t:Folder><t:FolderId Id=\"synthetic-extra-folder-id\" /></t:Folder></m:Folders>",
    );
    let unexpected_folder = mutated(
        CREATE_ROOT_SUCCESS,
        "<t:Folder><t:FolderId",
        "<t:CalendarFolder><t:FolderId",
    );
    let unexpected_folder = mutated(&unexpected_folder, "</t:Folder>", "</t:CalendarFolder>");
    let empty_folders = mutated(
        CREATE_ROOT_SUCCESS,
        "<t:Folder><t:FolderId Id=\"synthetic-created-folder-id\" /></t:Folder>",
        "",
    );

    for (case, response) in [
        ("missing ID", missing_id),
        ("empty ID", empty_id),
        ("extra folder", extra_folder),
        ("unexpected folder type", unexpected_folder),
        ("no returned folder", empty_folders),
    ] {
        assert_eq!(
            classify(&response, None),
            Err(CreateConfirmationError::Unknown),
            "{case}",
        );
    }
}

#[test]
fn ews_create_folder_requires_exactly_one_response_message() {
    let extra_response = mutated(
        CREATE_ROOT_SUCCESS,
        "</m:ResponseMessages>",
        "<m:CreateFolderResponseMessage ResponseClass=\"Success\"><m:ResponseCode>NoError</m:ResponseCode><m:Folders /></m:CreateFolderResponseMessage></m:ResponseMessages>",
    );
    for (case, response) in [
        ("extra response", extra_response),
        ("missing response", CREATE_NO_MESSAGES.to_vec()),
    ] {
        assert_eq!(
            classify(&response, None),
            Err(CreateConfirmationError::Unknown),
            "{case}",
        );
    }

    let mut parsed = parse_create_folder_response(CREATE_ROOT_SUCCESS)
        .expect("synthetic response parses in both response decoders");
    parsed.raw_messages.clear();
    assert_eq!(
        confirm_create_folder(parsed, None),
        Err(CreateConfirmationError::Unknown),
        "typed and raw response counts must agree",
    );
}
