use std::fmt;

use thiserror::Error;

/// A folder name that contains no control characters and is not empty.
#[derive(Clone, Eq, Hash, PartialEq)]
pub struct FolderDisplayName(Box<str>);

impl FolderDisplayName {
    /// Creates a folder name without trimming or rewriting its text.
    ///
    /// # Errors
    ///
    /// Returns [`InvalidFolderDisplayName::Empty`] for an empty string or
    /// [`InvalidFolderDisplayName::ControlCharacter`] when the name contains a control
    /// character.
    pub fn new(value: String) -> Result<Self, InvalidFolderDisplayName> {
        if value.is_empty() {
            return Err(InvalidFolderDisplayName::Empty);
        }
        if value.chars().any(char::is_control) {
            return Err(InvalidFolderDisplayName::ControlCharacter);
        }
        Ok(Self(value.into_boxed_str()))
    }

    /// Returns the folder name exactly as supplied to [`Self::new`].
    #[must_use]
    pub fn as_str(&self) -> &str {
        &self.0
    }
}

impl fmt::Debug for FolderDisplayName {
    fn fmt(&self, formatter: &mut fmt::Formatter<'_>) -> fmt::Result {
        formatter.write_str("FolderDisplayName(<redacted>)")
    }
}

/// A folder display name that cannot be sent to a provider.
#[derive(Clone, Copy, Debug, Error, Eq, PartialEq)]
#[must_use]
pub enum InvalidFolderDisplayName {
    /// The folder name is empty.
    #[error("the folder name is empty")]
    Empty,
    /// The folder name contains a control character.
    #[error("the folder name contains a control character")]
    ControlCharacter,
}

#[cfg(test)]
mod tests;
