//go:build !linux || android

package realcard

import "errors"

// UseMarker does nothing here, because only Linux marks sockets.
func UseMarker(Marker) {}

// Marking is false here, because only Linux marks sockets.
func Marking() bool { return false }

// ShareMarker fails here, because only Linux marks sockets.
func ShareMarker(int) (Marker, error) {
	return Marker{}, errors.New("only Linux marks sockets")
}
