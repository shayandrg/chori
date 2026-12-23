package ndisvpn

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestAppsNeedProofOfCapture(t *testing.T) {
	var open []uint64
	s := &Session{proof: newCaptureProof(&theftLog{}, time.Now()), usable: []uint64{7}, allow: func(luids []uint64) error {
		open = slices.Clone(luids)
		return nil
	}}
	expect := func(what string, want bool) {
		t.Helper()
		if got := len(open) > 0; got != want {
			t.Fatalf("%s: apps let in = %v, want %v", what, got, want)
		}
	}

	if err := s.grantLocked(); err != nil {
		t.Fatal(err)
	}
	expect("before any proof", false)
	_ = s.setTrusted(true)
	expect("with proof", true)
	_ = s.setTrusted(false)
	expect("after the proof is lost", false)

	s.blocked.Store(true)
	_ = s.setTrusted(true)
	expect("while reconnecting", false)
	s.blocked.Store(false)
	_ = s.grantLocked()
	expect("after reconnecting", true)

	// The mode of an adapter list that Close emptied says nothing.
	_ = s.setTrusted(false)
	s.closed.Store(true)
	s.judge(false)
	expect("after closing", false)
	s.closed.Store(false)
	s.judge(false)
	expect("with no captured adapter", false)
}

func TestFailedKillSwitchIsReported(t *testing.T) {
	s := &Session{proof: newCaptureProof(&theftLog{}, time.Now()), allow: func([]uint64) error { return errors.New("no access") }}
	if err := s.setTrusted(true); err == nil || s.fatalErr.Load() == nil {
		t.Fatalf("err = %v, fatal = %v", err, s.fatalErr.Load())
	}
}

func TestProbeIsRecognizedInItsPacket(t *testing.T) {
	proof := newCaptureProof(&theftLog{}, time.Now())
	probe := proof.next(time.Now())
	frame := append([]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 2, 0, 0, 0, 0, 1, 8, 0},
		buildValidTestIPv4UDP([4]byte{192, 168, 1, 2}, broadcastIPv4.As4(), 50000, probePort, probe)...)
	frame = append(frame, 0, 0) // padding
	parsed, ok := ParseEthernetFrame(frame)
	if !ok || !proof.read(probePayload(parsed, frame)) {
		t.Fatal("the probe was not recognized")
	}
	if proof.inARow != 1 {
		t.Fatal("the probe did not count")
	}
	for cut := range len(frame) {
		if parsed, ok := ParseEthernetFrame(frame[:cut]); ok {
			_ = probePayload(parsed, frame[:cut]) // must not panic
		}
	}
}

func TestInternetSourceIsAnOwnAddress(t *testing.T) {
	from := internetSource()
	if !from.IsValid() {
		t.Skip("no internet route")
	}
	interfaces, err := systemInterfaces()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(interfaces, func(i systemInterface) bool { return i.up && slices.Contains(i.addrs, from) }) {
		t.Fatalf("%v is on no connected interface", from)
	}
}
