use super::{
    InvalidMailRecipients, MailDraft, MailForwardDraft, MailForwardHeaders, MailForwardSourceText,
    MailRecipient, MailRecipients, MailReplyAllDraft, MailReplyDraft, MailReplySource,
    MailSendOperationId, MailSendPhase, MailSubject, PlainTextBody,
};
use crate::{AccountId, FolderId, FolderReference, MessageId};

#[test]
fn parses_a_single_bare_address_and_trims_outer_whitespace() {
    let recipient: MailRecipient = "  ada+project@example.test  "
        .parse()
        .expect("synthetic recipient is a valid bare address");

    assert_eq!(recipient.as_str(), "ada+project@example.test");
}

#[test]
fn rejects_display_names_and_multiple_recipients() {
    assert!(
        "Ada Example <ada@example.test>"
            .parse::<MailRecipient>()
            .is_err()
    );
    assert!(
        "ada@example.test, grace@example.test"
            .parse::<MailRecipient>()
            .is_err()
    );
    assert!("not an address".parse::<MailRecipient>().is_err());
}

#[test]
fn rejects_empty_and_multiline_subjects() {
    assert_eq!(
        " \t ".parse::<MailSubject>(),
        Err(super::InvalidMailSubject::Empty)
    );
    assert_eq!(
        "Synthetic\nsubject".parse::<MailSubject>(),
        Err(super::InvalidMailSubject::Multiline)
    );
}

#[test]
fn message_debug_output_redacts_recipient_subject_and_body() {
    let recipient = "ada@example.test"
        .parse::<MailRecipient>()
        .expect("synthetic recipient is a valid bare address");
    let subject = "Synthetic subject"
        .parse::<MailSubject>()
        .expect("synthetic subject is a single line");
    let draft = MailDraft::new(recipient, subject, "Synthetic body".to_owned());
    let pending = draft.pending_send(
        AccountId::try_from("pending-account-id-marker".to_owned())
            .expect("synthetic account ID is non-empty"),
        MailSendOperationId::new(),
        std::time::UNIX_EPOCH,
    );

    let draft_debug = format!("{draft:?}");
    let pending_debug = format!("{pending:?}");
    for value in [
        "ada@example.test",
        "Synthetic subject",
        "Synthetic body",
        "pending-account-id-marker",
    ] {
        assert!(!draft_debug.contains(value));
        assert!(!pending_debug.contains(value));
    }
}

#[test]
fn reply_debug_output_redacts_source_and_body() {
    let account = AccountId::try_from("synthetic-account".to_owned())
        .expect("synthetic account ID is non-empty");
    let folder = FolderReference::new(
        account,
        FolderId::try_from("private-folder-id".to_owned())
            .expect("synthetic folder ID is non-empty"),
    );
    let source = MailReplySource::new(
        folder,
        MessageId::try_from("private-message-id".to_owned())
            .expect("synthetic message ID is non-empty"),
    );
    let draft = MailReplyDraft::new(source, "Synthetic private reply".to_owned());
    let pending = draft.pending_send(
        MailSendOperationId::new(),
        Some("Synthetic source subject"),
        std::time::UNIX_EPOCH,
    );
    let draft_debug = format!("{draft:?}");
    let pending_debug = format!("{pending:?}");

    for value in [
        "private-folder-id",
        "private-message-id",
        "Synthetic private reply",
        "Synthetic source subject",
    ] {
        assert!(!draft_debug.contains(value));
        assert!(!pending_debug.contains(value));
    }
}

#[test]
fn reply_all_forward_target_and_draft_debug_redacts_private_values() {
    let account = AccountId::try_from("private-account-id".to_owned())
        .expect("synthetic account ID is non-empty");
    let source = MailReplySource::new(
        FolderReference::new(
            account,
            FolderId::try_from("private-folder-id".to_owned())
                .expect("synthetic folder ID is non-empty"),
        ),
        MessageId::try_from("private-message-id".to_owned())
            .expect("synthetic message ID is non-empty"),
    );
    let recipient: MailRecipient = "forward-recipient@example.test"
        .parse()
        .expect("synthetic recipient is valid");
    let recipients =
        MailRecipients::try_new(vec![recipient]).expect("forward recipient list is non-empty");
    let private_body = "Synthetic private forward text";
    let reply_all =
        MailReplyAllDraft::new(source.clone(), PlainTextBody::new(private_body.to_owned()));
    let forward = MailForwardDraft::new(
        source.clone(),
        recipients,
        PlainTextBody::new(private_body.to_owned()),
    );
    let pending = forward.pending_send(
        MailSendOperationId::new(),
        Some("Synthetic private source subject"),
        std::time::UNIX_EPOCH,
    );
    let draft_id = MessageId::try_from("private-draft-id".to_owned())
        .expect("synthetic draft ID is non-empty");
    let ready = pending
        .with_created_draft(draft_id)
        .expect("forward creation phase accepts its draft ID");
    let sending = ready
        .before_draft_send()
        .expect("draft-ready phase advances before sending");
    let debug_outputs = [
        format!("{reply_all:?}"),
        format!("{forward:?}"),
        format!(
            "{:?}",
            forward.compose(&MailForwardSourceText::new(
                MailForwardHeaders::default()
                    .with_from(Some("private-source@example.test".to_owned())),
                PlainTextBody::new("private forwarded body".to_owned()),
            ))
        ),
        format!("{:?}", pending.target()),
        format!("{:?}", pending.phase()),
        format!("{pending:?}"),
        format!("{:?}", ready.phase()),
        format!("{:?}", sending.phase()),
    ];

    for debug_output in debug_outputs {
        for private_value in [
            "forward-recipient@example.test",
            "private-folder-id",
            "private-message-id",
            "private-draft-id",
            "Synthetic private source subject",
            private_body,
            "private-source@example.test",
            "private forwarded body",
        ] {
            assert!(
                !debug_output.contains(private_value),
                "debug output leaked {private_value:?}: {debug_output}"
            );
        }
    }
}

#[test]
fn forward_source_header_fields_cannot_inject_extra_lines() {
    let account = AccountId::try_from("synthetic-account".to_owned())
        .expect("synthetic account ID is non-empty");
    let source = MailReplySource::new(
        FolderReference::new(
            account,
            FolderId::try_from("synthetic-folder-id".to_owned())
                .expect("synthetic folder ID is non-empty"),
        ),
        MessageId::try_from("synthetic-message-id".to_owned())
            .expect("synthetic message ID is non-empty"),
    );
    let recipients = MailRecipients::try_new(vec![
        "forward-recipient@example.test"
            .parse()
            .expect("synthetic recipient is valid"),
    ])
    .expect("forward recipient list is non-empty");
    let draft = MailForwardDraft::new(
        source,
        recipients,
        PlainTextBody::new("Synthetic note\nSubject: note content".to_owned()),
    );
    let headers = MailForwardHeaders::default()
        .with_from(Some(
            "source@example.test\r\nBcc: injected@example.test".to_owned(),
        ))
        .with_date(Some("Mon, 23 Nov\u{0007}\nX-Date: injected".to_owned()))
        .with_to(Some("original@example.test\rX-To: injected".to_owned()))
        .with_cc(Some("copy@example.test\nBcc: injected".to_owned()))
        .with_subject(Some("Synthetic\r\nSubject: injected".to_owned()));
    let source_text = MailForwardSourceText::new(
        headers,
        PlainTextBody::new("Source body\nSubject: body content".to_owned()),
    );
    let composed = draft.compose(&source_text);
    let body = composed.body().as_str();

    assert!(body.contains(
        "---------- Forwarded message ----------\nFrom: source@example.test Bcc: injected@example.test\nDate: Mon, 23 Nov X-Date: injected\nTo: original@example.test X-To: injected\nCc: copy@example.test Bcc: injected\nSubject: Synthetic Subject: injected\n\nSource body\nSubject: body content"
    ));
    let forwarded_headers = body
        .split("---------- Forwarded message ----------\n")
        .nth(1)
        .and_then(|section| section.split("\n\n").next())
        .expect("forwarded header block exists");
    assert_eq!(forwarded_headers.lines().count(), 5);
    assert!(body.ends_with("Source body\nSubject: body content"));
}

#[test]
fn forward_recipients_must_be_nonempty() {
    assert_eq!(
        MailRecipients::try_new(Vec::new()),
        Err(InvalidMailRecipients::Empty)
    );
}

#[test]
fn draft_send_phases_only_advance_after_create_and_before_send() {
    let account = AccountId::try_from("synthetic-account".to_owned())
        .expect("synthetic account ID is non-empty");
    let source = MailReplySource::new(
        FolderReference::new(
            account,
            FolderId::try_from("synthetic-folder-id".to_owned())
                .expect("synthetic folder ID is non-empty"),
        ),
        MessageId::try_from("synthetic-message-id".to_owned())
            .expect("synthetic message ID is non-empty"),
    );
    let reply_all = MailReplyAllDraft::new(
        source,
        PlainTextBody::new("Synthetic reply-all body".to_owned()),
    );
    let marker = reply_all.pending_send(MailSendOperationId::new(), None, std::time::UNIX_EPOCH);
    let draft_id = MessageId::try_from("synthetic-draft-id".to_owned())
        .expect("synthetic draft ID is non-empty");

    assert!(matches!(
        marker.phase(),
        MailSendPhase::CreateMayHaveDispatched
    ));
    assert!(marker.before_draft_send().is_err());
    let ready = marker
        .with_created_draft(draft_id.clone())
        .expect("create phase accepts a returned draft ID");
    assert!(matches!(ready.phase(), MailSendPhase::DraftReady { .. }));
    let sending = ready
        .before_draft_send()
        .expect("draft-ready phase permits one send request");
    assert!(matches!(
        sending.phase(),
        MailSendPhase::SendMayHaveDispatched { draft_id: saved_id }
            if saved_id == &draft_id
    ));
    assert!(sending.with_created_draft(draft_id).is_err());
}
