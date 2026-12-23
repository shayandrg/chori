package engine

import (
	"context"
	"sync"
	"sync/atomic"
)

// helper is a client that carries a connection to the exit server.
type helper interface {
	comparable
	Stop()
}

// helperRoute holds the client that the connection runs over. The caller holds
// connectMu for everything except cancel.
type helperRoute[C helper] struct {
	client C
	active atomic.Value // client, readable without connectMu

	mu       sync.Mutex
	starting context.CancelFunc
}

// inUse is the client of the current connection, or its zero value.
func (r *helperRoute[C]) inUse() C {
	c, _ := r.active.Load().(C)
	return c
}

// begin makes a connection attempt cancellable. Call the returned function
// when it is over.
func (r *helperRoute[C]) begin(ctx context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.starting = cancel
	r.mu.Unlock()
	return ctx, func() {
		cancel()
		r.mu.Lock()
		r.starting = nil
		r.mu.Unlock()
	}
}

// cancel ends a connection attempt that is still running.
func (r *helperRoute[C]) cancel() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.starting != nil {
		r.starting()
	}
}

// keep holds on to next if the connection now runs over this route, and stops
// every client that carries nothing.
func (r *helperRoute[C]) keep(next C, carries bool, err error) {
	var none C
	if next != none && next != r.client {
		if err == nil && carries {
			r.stop()
			r.client = next
			r.active.Store(next)
		} else {
			next.Stop()
		}
	}
	if !carries {
		r.stop()
	}
}

func (r *helperRoute[C]) stop() {
	var none C
	if r.client != none {
		r.client.Stop()
		r.client = none
		r.active.Store(none)
	}
}
