package ndisvpn

import (
	"testing"
	"time"
)

func TestCaptureProof(t *testing.T) {
	now := time.Unix(1000, 0)
	p := newCaptureProof(&theftLog{}, now)
	// round sends one probe. The queue is then read, by chori or by a thief.
	round := func(stolen bool) {
		probe := p.next(now)
		if !stolen && !p.read(probe) {
			t.Fatal("own probe not recognized")
		}
		now = now.Add(50 * time.Millisecond)
		p.emptied(now)
	}
	for i := range probesToTrust {
		if p.holds(false) {
			t.Fatalf("trusted after only %d probes", i)
		}
		round(false)
	}
	if !p.holds(false) {
		t.Fatal("not trusted although every probe came back")
	}

	for range 20 {
		round(false)
	}
	if !p.holds(true) {
		t.Fatal("trust ended although no probe was lost")
	}

	began := now
	for p.holds(true) {
		round(true)
		if now.Sub(began) > 150*time.Millisecond {
			t.Fatal("a thief went unnoticed")
		}
	}
	for range 40 {
		round(true)
		if p.holds(false) {
			t.Fatal("trusted while every probe is stolen")
		}
	}
}

func TestCaptureProofNoticesOneStolenProbe(t *testing.T) {
	now := time.Unix(1000, 0)
	p := newCaptureProof(&theftLog{}, now)
	for range probesToTrust {
		p.read(p.next(now))
	}
	p.next(now) // stolen
	if !p.read(p.next(now)) || p.holds(true) {
		t.Fatal("a gap in the order went unnoticed")
	}
	for range probesToTrust - 2 {
		p.read(p.next(now))
	}
	if p.holds(false) {
		t.Fatal("trusted again too early")
	}
	p.read(p.next(now))
	if !p.holds(false) {
		t.Fatal("not trusted again although the probes come back")
	}
}

func TestCaptureProofRejectsHalfTheProbes(t *testing.T) {
	now := time.Unix(1000, 0)
	p := newCaptureProof(&theftLog{}, now)
	for i := range 200 {
		probe := p.next(now)
		if i%2 == 0 {
			p.read(probe)
		}
		now = now.Add(50 * time.Millisecond)
		p.emptied(now)
		if p.holds(false) {
			t.Fatalf("trusted at probe %d although another program takes every second one", i)
		}
	}
}

func TestCaptureProofWaitsForALateReader(t *testing.T) {
	now := time.Unix(1000, 0)
	p := newCaptureProof(&theftLog{}, now)
	var queue [][]byte
	for range 60 {
		queue = append(queue, p.next(now))
		now = now.Add(50 * time.Millisecond)
	}
	for _, probe := range queue {
		p.read(probe)
	}
	p.emptied(now)
	if !p.holds(true) || !p.holds(false) {
		t.Fatal("probes that waited in the queue counted as lost")
	}
}

func TestCaptureProofIgnoresOtherPackets(t *testing.T) {
	now := time.Unix(1000, 0)
	p, other := newCaptureProof(&theftLog{}, now), newCaptureProof(&theftLog{}, now)
	for _, payload := range [][]byte{nil, make([]byte, probeSize), other.next(now)} {
		if p.read(payload) {
			t.Fatalf("took %x for a probe", payload)
		}
	}
	p.next(now)
	p.cancel()
	p.emptied(now.Add(time.Minute))
	if p.doubt {
		t.Fatal("a probe that was never sent counted as lost")
	}
	for range probesToTrust {
		p.read(p.next(now))
	}
	p.restart()
	if p.holds(false) {
		t.Fatal("still trusted after a restart")
	}
}

func TestRepeatedTheftNeedsMoreProof(t *testing.T) {
	now := time.Unix(1000, 0)
	log := &theftLog{}
	needed := func(p *captureProof) int {
		p.restart()
		n := 0
		for ; !p.holds(false); n++ {
			p.read(p.next(now))
		}
		return n
	}
	p := newCaptureProof(log, now)
	p.stolen(now)
	if n := needed(p); n != probesToTrust {
		t.Fatalf("%d probes after one theft, want %d", n, probesToTrust)
	}
	now = now.Add(20 * time.Second)
	p.stolen(now)
	if n := needed(p); n != probesToTrustAgain {
		t.Fatalf("%d probes after two thefts, want %d", n, probesToTrustAgain)
	}
	if n := needed(newCaptureProof(log, now.Add(10*time.Second))); n != probesToTrustAgain {
		t.Fatalf("a reconnect needs only %d probes, want %d", n, probesToTrustAgain)
	}
	if n := needed(newCaptureProof(log, now.Add(time.Hour))); n != probesToTrust {
		t.Fatalf("%d probes an hour later, want %d", n, probesToTrust)
	}
}
