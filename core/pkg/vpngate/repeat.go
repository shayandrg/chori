package vpngate

import (
	"sync"
	"time"
)

const repeatEvery = 1500 * time.Millisecond

// repeater sends requests and repeats them until they are answered.
type repeater struct {
	write func([]byte) error

	mu      sync.Mutex
	pending [][]byte
	stop    chan struct{}
}

func newRepeater(write func([]byte) error) *repeater {
	r := &repeater{write: write, stop: make(chan struct{})}
	go func() {
		t := time.NewTicker(repeatEvery)
		defer t.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-t.C:
				r.mu.Lock()
				pending := r.pending
				r.mu.Unlock()
				for _, b := range pending {
					_ = r.write(b)
				}
			}
		}
	}()
	return r
}

// ask sends new requests in place of the previous ones.
func (r *repeater) ask(requests ...[]byte) error {
	r.mu.Lock()
	r.pending = requests
	r.mu.Unlock()
	for _, b := range requests {
		if err := r.write(b); err != nil {
			return err
		}
	}
	return nil
}

func (r *repeater) answered() { _ = r.ask() }

// close may be called once.
func (r *repeater) close() { close(r.stop) }
