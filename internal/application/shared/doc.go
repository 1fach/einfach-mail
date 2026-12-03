// Package shared holds application state shared by the account, mail, and
// calendar workflows of one process: operation reservations, in-memory
// recovery state, synchronization budgets, and the error categories that
// provider and cache ports report.
//
// It depends only on the domain packages and the Go standard library.
package shared
