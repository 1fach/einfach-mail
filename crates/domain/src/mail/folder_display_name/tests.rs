use super::{FolderDisplayName, InvalidFolderDisplayName};

#[test]
fn folder_display_name_rejects_empty_or_control_characters() {
    assert_eq!(
        FolderDisplayName::new(String::new()),
        Err(InvalidFolderDisplayName::Empty)
    );
    assert_eq!(
        FolderDisplayName::new("Synthetic\nProjects".to_owned()),
        Err(InvalidFolderDisplayName::ControlCharacter)
    );
    assert_eq!(
        FolderDisplayName::new("  Synthetic Projects  ".to_owned())
            .map(|name| name.as_str().to_owned()),
        Ok("  Synthetic Projects  ".to_owned())
    );
}
