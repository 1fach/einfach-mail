package components

import "github.com/egoist/mygo/ui"

// Revision tells bindings that plain state changed. A view keeps its state in
// ordinary fields, changes them in one commit function that ends with
// [Revision.Bump], and reads them in bindings that call [Revision.Follow] or go
// through [Derive]. The zero value is ready to use. Do not copy a Revision.
type Revision struct {
	n ui.Signal[uint64]
}

// Bump runs again what follows r. Call it on the main thread, from a handler or
// a posted function, after the state changed.
func (r *Revision) Bump() { r.n.Update(func(n uint64) uint64 { return n + 1 }) }

// Follow makes the binding that calls it run again at each [Revision.Bump].
func (r *Revision) Follow() { r.n.Get() }

// Derive returns a value read from the state r stands for. What reads it runs
// again only when the value differs, not at every bump. Make it once, in a view.
func Derive[T comparable](r *Revision, read func() T) *ui.Memo[T] {
	return ui.NewMemo(func() T {
		r.Follow()
		return read()
	})
}
