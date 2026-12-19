package transport

import (
	"context"
	"encoding/json"
)

// Context-aware widening for the RPC (unix socket) transport.
//
// tui.RPCClient has no ctx-aware socket API — its calls are bounded by
// conn.SetDeadline from the client timeout — so these methods honour
// cancellation at the transport-side wait: the socket call runs detached
// (it always terminates on the deadline) and the caller returns promptly
// with ctx.Err(). The in-flight write/response therefore finishes in the
// background up to the connection deadline; because tui.RPCClient
// serialises calls on callMu, a cancelled call can briefly delay the NEXT
// call on the same client. This is the documented exception in ctx.go;
// socket-level ctx belongs to a future tui.RPCClient change, outside this
// leaf's file ownership.

// CallContext runs Call but returns as soon as ctx is done.
func (a *rpcAdapter) CallContext(ctx context.Context, method string, params any) (json.RawMessage, error) {
	return a.await(ctx, func() (json.RawMessage, error) {
		return a.client.Call(method, params)
	})
}

// ConnectContext runs Connect but returns as soon as ctx is done. The
// underlying unix dial is itself bounded by a 5 s dial timeout in
// tui.RPCClient, so the detached attempt always terminates.
func (a *rpcAdapter) ConnectContext(ctx context.Context) error {
	_, err := a.await(ctx, func() (json.RawMessage, error) {
		return nil, a.client.Connect()
	})
	return err
}

// IsConnectedContext is cheap (atomic flag read, no IO) — the ctx only
// pre-checks cancellation before returning, matching the transport
// contract that a done ctx never yields a stale-truthy answer.
func (a *rpcAdapter) IsConnectedContext(ctx context.Context) bool {
	if err := ctx.Err(); err != nil {
		return false
	}
	return a.client.IsConnected()
}

type rpcResult struct {
	val json.RawMessage
	err error
}

// await runs fn detached and races it against ctx.
func (a *rpcAdapter) await(ctx context.Context, fn func() (json.RawMessage, error)) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Fast path: already-connected check plus a completed call would race
	// the goroutine anyway; always route through the channel so a cancelled
	// caller never blocks on callMu.
	done := make(chan rpcResult, 1)
	go func() {
		v, err := fn()
		done <- rpcResult{val: v, err: err}
	}()
	select {
	case r := <-done:
		return r.val, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
