package main

import (
	"context"
	"time"

	"aegis/internal/mailbox"
	"aegis/internal/secure"
)

// A relay accepting custody is distinct from a recipient's authenticated ACK.
// On ambiguous failure keep the original ciphertext queued for exact retry.
func (n *node) dispatch(ctx context.Context, env secure.Envelope) (string, error) {
	if via, err := n.deliver(ctx, env); err == nil {
		return via, nil
	}
	if n.wan != nil && mailbox.Put(ctx, n.h, n.server.ID, env) == nil {
		return "mailbox", n.store.Ack(env.ID)
	}
	return "queued", nil
}

type syncStats struct {
	Received  int
	Forwarded int
	Pending   int
}

func (n *node) synchronize(ctx context.Context) (syncStats, error) {
	n.delivery.Lock()
	defer n.delivery.Unlock()
	var result syncStats
	var pullErr error
	if n.wan != nil {
		result.Received, pullErr = mailbox.Pull(ctx, n.h, n.server.ID, n.store.Receive)
	}
	pending, err := n.store.Pending()
	if err != nil {
		return result, err
	}
	result.Pending = len(pending)
	for _, env := range pending {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		via, err := n.dispatch(ctx, env)
		if err != nil {
			return result, err
		}
		if via != "queued" {
			result.Pending--
			result.Forwarded++
		}
	}
	return result, pullErr
}

func (n *node) retry(ctx context.Context, done chan<- struct{}) {
	defer close(done)
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
			n.synchronize(attempt)
			cancel()
		}
	}
}
