//! The EWS operations that the transport may send again after a throttled response.

use ews::{
    Operation, find_item::FindItem, get_folder::GetFolder, get_item::GetItem,
    sync_folder_hierarchy::SyncFolderHierarchy, sync_folder_items::SyncFolderItems,
};

use super::soap::serialize_soap_request;
use crate::error::EwsError;

mod sealed {
    pub trait Sealed {}
}

/// An EWS operation that changes nothing on the server.
///
/// The read entry points of the transport accept only these operations, and the
/// transport sends a read again after a throttled response (ADR 0068 point 4).
/// A write is never a `ReadOperation`. It goes through the write entry points,
/// which send once. The trait is sealed so that only this module can add a type.
pub(crate) trait ReadOperation: Operation + sealed::Sealed {}

impl sealed::Sealed for FindItem {}
impl ReadOperation for FindItem {}
impl sealed::Sealed for GetFolder {}
impl ReadOperation for GetFolder {}
impl sealed::Sealed for GetItem {}
impl ReadOperation for GetItem {}
impl sealed::Sealed for SyncFolderHierarchy {}
impl ReadOperation for SyncFolderHierarchy {}
impl sealed::Sealed for SyncFolderItems {}
impl ReadOperation for SyncFolderItems {}

/// A serialized SOAP request for a [`ReadOperation`].
///
/// The read entry point that takes a document accepts only this type, so bytes
/// serialized from a write cannot reach the retry loop.
#[derive(Debug)]
pub(crate) struct ReadRequest(Vec<u8>);

impl ReadRequest {
    pub(crate) fn new<O: ReadOperation>(operation: O) -> Result<Self, EwsError> {
        serialize_soap_request(operation).map(Self)
    }

    /// Rewrites the serialized document and keeps it a read request.
    pub(crate) fn rewrite(
        self,
        rewrite: impl FnOnce(&[u8]) -> Result<Vec<u8>, EwsError>,
    ) -> Result<Self, EwsError> {
        rewrite(&self.0).map(Self)
    }

    pub(crate) fn as_bytes(&self) -> &[u8] {
        &self.0
    }
}

#[cfg(test)]
mod tests {
    use ews::{
        copy_item::CopyItem, create_item::CreateItem, delete_item::DeleteItem, move_item::MoveItem,
        update_item::UpdateItem,
    };

    use super::ReadOperation;

    /// Compiles for a type only while it does not implement [`ReadOperation`].
    ///
    /// With the impl, two blanket impls match and the call is ambiguous.
    trait NotReadOperation<Marker> {
        fn assert_not_read_operation() {}
    }
    impl<T: ?Sized> NotReadOperation<()> for T {}
    impl<T: ?Sized + ReadOperation> NotReadOperation<u8> for T {}

    #[test]
    fn write_operations_are_not_read_operations() {
        <CopyItem as NotReadOperation<_>>::assert_not_read_operation();
        <CreateItem as NotReadOperation<_>>::assert_not_read_operation();
        <DeleteItem as NotReadOperation<_>>::assert_not_read_operation();
        <MoveItem as NotReadOperation<_>>::assert_not_read_operation();
        <UpdateItem as NotReadOperation<_>>::assert_not_read_operation();
    }
}
