#!/usr/bin/env python3
"""Run focused, temporary mutations for the Graph folder-create contract."""

from __future__ import annotations

import os
import subprocess
import sys
import tempfile
from pathlib import Path


REPO_ROOT = Path(__file__).resolve().parents[1]
CRATE_ROOT = REPO_ROOT / "crates/providers/microsoft-graph/src"
PACKAGE = "einfach-mail-microsoft-graph"
TARGET_DIR = "/home/frenico/Documents/development/hey-mail/target"


def replace_once(path: str, old: str, new: str) -> tuple[Path, bytes]:
    source = CRATE_ROOT / path
    original = source.read_bytes()
    old_bytes = old.encode()
    new_bytes = new.encode()
    if original.count(old_bytes) != 1:
        raise RuntimeError(f"expected one mutation site in {path}")
    source.write_bytes(original.replace(old_bytes, new_bytes, 1))
    return source, original


MUTATIONS = [
    (
        "capability",
        "wire.rs",
        "pub(crate) const GRAPH_MAIL_ACTIONS: [MailAction; 8] = [\n",
        "pub(crate) const GRAPH_MAIL_ACTIONS: [MailAction; 9] = [\n    MailAction::CreateFolder,\n",
        "wire::tests::graph_profile_advertises_the_expected_mail_and_calendar_actions",
    ),
    (
        "immutable-prefer",
        "transport.rs",
        """            Self::PostJson {
                operation:
                    GraphPostJsonOperation::FolderReadBatch
                    | GraphPostJsonOperation::FolderCreateRoot
                    | GraphPostJsonOperation::FolderCreateChild,
                ..
            } => false,
""",
        """            Self::PostJson {
                operation: GraphPostJsonOperation::FolderReadBatch,
                ..
            } => false,
            Self::PostJson {
                operation:
                    GraphPostJsonOperation::FolderCreateRoot
                    | GraphPostJsonOperation::FolderCreateChild,
                ..
            } => true,
""",
        "wire::tests::graph_root_folder_create_uses_exact_request_and_requires_201",
    ),
    (
        "root-accepts-200",
        "transport/response.rs",
        "GraphPostJsonOperation::FolderCreateRoot => response.status() == StatusCode::CREATED,",
        "GraphPostJsonOperation::FolderCreateRoot => matches!(response.status(), StatusCode::OK | StatusCode::CREATED),",
        "wire::tests::graph_root_folder_create_rejects_non_201_statuses_without_replay",
    ),
    (
        "child-rejects-200",
        "transport/response.rs",
        "matches!(response.status(), StatusCode::OK | StatusCode::CREATED)",
        "response.status() == StatusCode::CREATED",
        "wire::tests::graph_child_folder_create_uses_exact_request_and_accepts_200_or_201",
    ),
    (
        "empty-id-default",
        "wire/folder_create.rs",
        "FolderId::try_from(folder.id).map_err(|_| GraphError::FolderWriteOutcomeUnknown)?",
        "FolderId::try_from(if folder.id.is_empty() { \"synthetic-default-folder-id\".to_owned() } else { folder.id }).map_err(|_| GraphError::FolderWriteOutcomeUnknown)?",
        "wire::tests::graph_folder_create_malformed_response_is_uncertain_without_replay",
    ),
    (
        "skip-name-check",
        "wire/folder_create.rs",
        "folder.display_name != expected_display_name",
        "false",
        "wire::tests::graph_folder_create_malformed_response_is_uncertain_without_replay",
    ),
    (
        "skip-parent-check",
        "wire/folder_create.rs",
        "folder.parent_folder_id.as_deref() != Some(expected_parent_folder_id)",
        "false",
        "wire::tests::graph_folder_create_malformed_response_is_uncertain_without_replay",
    ),
    (
        "generic-auth-mapping",
        "transport/response.rs",
        """return Some(Err(
            GraphError::FolderCreateOutcomeUnknownInvalidateAccessToken,
        ));""",
        """return Some(Err(match response.status() {
            StatusCode::UNAUTHORIZED => GraphError::AccessTokenRejected,
            _ => GraphError::AccessDenied,
        }));""",
        "provider::tests::graph_create_auth_errors_preserve_unknown_outcome_and_invalidate_token",
    ),
    (
        "drop-invalidation-signal",
        "provider/mail.rs",
        "if folder_create.invalidate_access_token {",
        "if folder_create.invalidate_access_token && false {",
        "provider::tests::graph_create_auth_errors_preserve_unknown_outcome_and_invalidate_token",
    ),
    (
        "retry-429-create",
        "transport/worker.rs",
        """                GraphRequestOperation::PostJson {
                    operation:
                        GraphPostJsonOperation::FolderCreateRoot
                        | GraphPostJsonOperation::FolderCreateChild,
                    ..
                } => {
                    return Some(Err(GraphError::FolderWriteOutcomeUnknown));
                }
""",
        """                GraphRequestOperation::PostJson {
                    operation:
                        GraphPostJsonOperation::FolderCreateRoot
                        | GraphPostJsonOperation::FolderCreateChild,
                    ..
                } => match retry_decision(&response, retry_index) {
                    RetryDecision::Retry(delay) => {
                        drop(response);
                        wait_before_retry(reply, delay).await?;
                        retry_index += 1;
                    }
                    RetryDecision::Stop(error) => return Some(Err(error)),
                },
""",
        "wire::tests::graph_root_folder_create_rejects_non_201_statuses_without_replay",
    ),
]


def main() -> int:
    env = os.environ.copy()
    env["CARGO_TARGET_DIR"] = TARGET_DIR
    for name, relative_path, old, new, test_name in MUTATIONS:
        source, original = replace_once(relative_path, old, new)
        log_path = Path(tempfile.gettempdir()) / f"t7-500-graph-create-gc1-mutation-{name}.log"
        try:
            command = [
                "cargo",
                "test",
                "--locked",
                "-p",
                PACKAGE,
                "--lib",
                test_name,
                "--",
                "--exact",
            ]
            with log_path.open("wb") as log_file:
                test_run = subprocess.run(
                    command,
                    cwd=REPO_ROOT,
                    env=env,
                    stdout=log_file,
                    stderr=subprocess.STDOUT,
                    check=False,
                )
        finally:
            source.write_bytes(original)
            if source.read_bytes() != original:
                raise RuntimeError(f"failed to restore {relative_path} byte-for-byte")

        output = log_path.read_text(errors="replace")
        expected_failure = f"test {test_name} ... FAILED"
        if test_run.returncode == 0 or expected_failure not in output:
            print(f"Mutation was not killed: {name}; see {log_path}", file=sys.stderr)
            print(output[-5000:], file=sys.stderr)
            return 1
        print(f"PASS {name}: {test_name} failed as expected; source restored exactly")

    print(f"All {len(MUTATIONS)} folder-create mutations were killed.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
