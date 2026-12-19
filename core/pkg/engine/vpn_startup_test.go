package engine

import (
	"bytes"
	"testing"
)

type greetingStream struct {
	*bytes.Reader
	request bytes.Buffer
}

func (s *greetingStream) Write(p []byte) (int, error) { return s.request.Write(p) }

func TestVPNStartupGreeting(t *testing.T) {
	for _, tc := range []struct {
		reply []byte
		ok    bool
	}{
		{[]byte{5, 0}, true}, {[]byte{5, 255}, false}, {[]byte{5}, false}, {[]byte("HTTP"), false},
	} {
		stream := &greetingStream{Reader: bytes.NewReader(tc.reply)}
		err := checkSOCKSGreeting(stream)
		if (err == nil) != tc.ok {
			t.Errorf("reply %x: %v", tc.reply, err)
		}
		if !bytes.Equal(stream.request.Bytes(), []byte{5, 1, 0}) {
			t.Fatalf("unexpected request %x", stream.request.Bytes())
		}
	}
}
