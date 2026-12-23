package auditlog

import "context"

// EmitContext maps the record through the store's Append under the caller's
// ctx and returns the error. Kept in the auditlog package so employee never
// depends on concrete Store construction details. This is the ctx-threaded
// form (#270): new call sites with a live request ctx should use it.
func (s *Store) EmitContext(ctx context.Context, rec Record) error {
	_, err := s.Append(ctx, rec)
	return err
}

// Emit implements employee.ChainEmitter (internal/employee/enforcement.go
// ChainEmitter interface, "receives one auditlog.Record after every
// successful finding"). Deprecated: use EmitContext when a caller ctx
// exists. The ctx-less form is deliberately fire-and-forget by contract:
// emission is best-effort and must never be cancelled by a request ctx —
// the durable outcome already happened when the record is emitted, a
// failed/cancelled append is logged and never mutates the caller's answer
// (same posture as daemon/toolgate.go G2 "emission is best-effort: a
// failed append logs, never blocks"). It therefore detaches onto
// context.Background(), which contextcheck flags; that is the cited
// contract, not an oversight.
func (s *Store) Emit(rec Record) error {
	_, err := s.Append(context.Background(), rec)
	return err
}
