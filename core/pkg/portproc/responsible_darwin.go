//go:build !cgo

package portproc

// Only cross-compiled test builds have no cgo.
func responsibleFor(int) int { return 0 }
