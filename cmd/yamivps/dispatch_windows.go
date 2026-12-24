package main

import (
	"context"
	"io"
	"time"

	"golang.org/x/crypto/ssh"
)

// The ticket bounds dispatch; it does not shorten the receipt window once a
// request has been handed to SSH. Cancellation of the session affects both.
type dispatchKey struct{}
type dispatchGate struct {
	receipt context.Context
	valid   func() bool
}

func withDispatch(receipt context.Context, until time.Time, valid func() bool) (context.Context, context.CancelFunc) {
	return context.WithDeadline(context.WithValue(receipt, dispatchKey{}, dispatchGate{receipt, valid}), until)
}
func dispatchValid(ctx context.Context) bool {
	gate, ok := ctx.Value(dispatchKey{}).(dispatchGate)
	end, bounded := ctx.Deadline()
	return ok && bounded && ctx.Err() == nil && gate.valid() && time.Now().Before(end) && ctx.Err() == nil
}

// The fixed helper is inert until stdin arrives. Never queue input on the
// session before the server acknowledges the exec request.
func runApproved(ctx context.Context, c *ssh.Client, program string, input io.Reader, out io.Writer) error {
	if !dispatchValid(ctx) {
		return stale
	}
	gate := ctx.Value(dispatchKey{}).(dispatchGate)
	stopOpen := context.AfterFunc(ctx, func() { c.Close() })
	session, err := c.NewSession()
	if !stopOpen() || err != nil {
		if session != nil {
			session.Close()
		}
		return stale
	}
	defer session.Close()
	stopReceipt := context.AfterFunc(gate.receipt, func() { c.Close() })
	defer stopReceipt()
	session.Stdout = out
	stdin, err := session.StdinPipe()
	if err != nil || !dispatchValid(ctx) {
		return stale
	}
	stopStart := context.AfterFunc(ctx, func() { c.Close() })
	err = session.Start(program)
	stopped := stopStart()
	if err != nil {
		return stale
	}
	// Wait for stdout copying to finish before the caller clears its buffer.
	defer func() {
		if err != nil {
			c.Close()
			_ = session.Wait()
		}
	}()
	if !stopped || !dispatchValid(ctx) {
		err = stale
		return stale
	}
	// This is the one-way commit point. Do not replay an interrupted write.
	if _, err = io.Copy(stdin, input); err == io.EOF {
		// The helper ended before it read everything, for example because the
		// disk is full. Its reply says why. The connection itself is fine.
		err = nil
		return session.Wait()
	}
	if err != nil {
		return err
	}
	if err = stdin.Close(); err != nil {
		return err
	}
	return session.Wait()
}
