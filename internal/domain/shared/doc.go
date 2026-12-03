// Package shared holds provider-independent values used by every domain package:
// opaque provider identifiers, local operation UUIDs, optional values, and the
// formatting helper that keeps private values out of fmt output.
//
// Keep Graph payloads, database rows, UI framework types, and operating-system
// APIs out of the domain packages. They import only the Go standard library.
package shared
