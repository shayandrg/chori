package vpngate

import (
	"context"
	"time"
)

// hedge makes up to count attempts and returns the first success and its number.
// An attempt starts when the one before has failed or has taken longer than
// stagger, with at most limit running at once. drop gets the successes that come
// too late. The error is that of the last failure.
func hedge[T any](ctx context.Context, count, limit int, stagger time.Duration,
	try func(ctx context.Context, i int) (T, error), drop func(T)) (T, int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		val T
		i   int
		err error
	}
	var none T
	var last error
	var started, running int
	results := make(chan result)
	next := time.NewTimer(0)
	defer next.Stop()
	for started < count || running > 0 {
		var start <-chan time.Time
		if started < count && running < limit {
			start = next.C
		}
		select {
		case <-ctx.Done():
			go discard(results, running, func(r result) (T, bool) { return r.val, r.err == nil }, drop)
			return none, 0, ctx.Err()
		case <-start:
			i := started
			started++
			running++
			go func() {
				val, err := try(ctx, i)
				results <- result{val, i, err}
			}()
			next.Reset(stagger)
		case r := <-results:
			running--
			if r.err == nil {
				go discard(results, running, func(r result) (T, bool) { return r.val, r.err == nil }, drop)
				return r.val, r.i, nil
			}
			last = r.err
			next.Reset(0)
		}
	}
	return none, 0, last
}

func discard[R, T any](results <-chan R, count int, value func(R) (T, bool), drop func(T)) {
	for range count {
		if val, ok := value(<-results); ok {
			drop(val)
		}
	}
}
