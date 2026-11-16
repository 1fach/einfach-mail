use std::{future::Future, pin::Pin, time::Duration};

/// Waits between attempts of a throttled read.
///
/// The worker owns one value so tests can replace the real timer.
pub(super) trait Pause: Send + Sync + 'static {
    fn pause(&self, delay: Duration) -> Pin<Box<dyn Future<Output = ()> + Send + '_>>;
}

/// Waits on the worker's Tokio timer.
pub(super) struct SystemPause;

impl Pause for SystemPause {
    fn pause(&self, delay: Duration) -> Pin<Box<dyn Future<Output = ()> + Send + '_>> {
        Box::pin(tokio::time::sleep(delay))
    }
}
