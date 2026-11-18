/// The requested junk-mail state for a message.
#[derive(Clone, Copy, Debug, Eq, Hash, PartialEq)]
pub enum JunkStatus {
    /// Move the message to Junk Email.
    Junk,
    /// Restore the message to Inbox.
    NotJunk,
}
