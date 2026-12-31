package engine

import "sync/atomic"

// helper is a client that carries a connection to the exit server.
type helper interface {
	comparable
	Stop()
}

// helperRoute holds the client that the connection runs over. The caller holds
// connectMu for everything except inUse.
type helperRoute[C helper] struct {
	client C
	active atomic.Value // client, readable without connectMu
}

// inUse is the client of the current connection, or its zero value.
func (r *helperRoute[C]) inUse() C {
	c, _ := r.active.Load().(C)
	return c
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
