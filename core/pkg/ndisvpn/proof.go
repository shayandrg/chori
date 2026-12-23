package ndisvpn

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"net/netip"
	"slices"
	"sync"
	"time"
)

// captureProof tells whether captured packets reach chori. Programs that share
// the driver share its queue too, and one of them can empty it unnoticed.
// The proof is a stream of probes that chori sends and must read back.
type captureProof struct {
	mu      sync.Mutex
	token   [12]byte
	last    uint32
	pending []sentProbe // in the order they were sent
	inARow  int
	need    int // so many in a row win trust
	doubt   bool
	thefts  *theftLog
}

type sentProbe struct {
	id uint32
	at time.Time
}

// theftLog remembers the last two thefts across sessions, because a thief that
// stays would otherwise get a few packets after every reconnect.
type theftLog struct {
	mu           sync.Mutex
	before, last time.Time
}

var thefts theftLog

func (l *theftLog) add(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.before, l.last = l.last, now
}

func (l *theftLog) probesNeeded(now time.Time) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.before) < time.Minute {
		return probesToTrustAgain
	}
	return probesToTrust
}

const (
	probesToTrust      = 8
	probesToTrustAgain = 40
	// probeGrace is how long Windows may take to hand a probe to the driver.
	// It took 13 ms at most on a PC with a full CPU.
	probeGrace = 100 * time.Millisecond
	probeSize  = 16
	probePort  = 9 // discard
)

// probeNowhere belongs to no host. Captured probes stop here anyway.
var probeNowhere = netip.MustParseAddr("192.0.2.1")

func newCaptureProof(log *theftLog, now time.Time) *captureProof {
	p := &captureProof{thefts: log, need: log.probesNeeded(now)}
	_, _ = rand.Read(p.token[:])
	return p
}

// next returns a probe that must come back once it is sent.
func (p *captureProof) next(now time.Time) []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.last++
	p.pending = append(p.pending, sentProbe{p.last, now})
	return binary.BigEndian.AppendUint32(bytes.Clone(p.token[:]), p.last)
}

// cancel forgets the latest probe, for one that could not be sent.
func (p *captureProof) cancel() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := len(p.pending); n > 0 && p.pending[n-1].id == p.last {
		p.pending = p.pending[:n-1]
	}
}

// read reports whether a captured payload is a probe, and counts it.
func (p *captureProof) read(payload []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(payload) != probeSize || !bytes.HasPrefix(payload, p.token[:]) {
		return false
	}
	id := binary.BigEndian.Uint32(payload[len(p.token):])
	at := slices.IndexFunc(p.pending, func(s sentProbe) bool { return s.id == id })
	if at < 0 {
		return true
	}
	// The queue keeps the order, so what was sent before this one is gone.
	p.loseLocked(at)
	p.pending = p.pending[1:]
	if p.inARow++; p.inARow >= p.need {
		p.doubt = false
	}
	return true
}

// loseLocked counts the oldest n probes as taken by another program.
func (p *captureProof) loseLocked(n int) {
	if n > 0 {
		p.pending = p.pending[n:]
		p.inARow, p.doubt = 0, true
	}
}

// probePayload returns the part of a packet where a probe would be.
func probePayload(p ParsedPacket, frame []byte) []byte {
	if p.Proto != ProtoUDP || p.DstPort != probePort || p.EtherType != EtherTypeIPv4 || p.L3Offset >= len(frame) {
		return nil
	}
	ip := frame[p.L3Offset:]
	start := int(ip[0]&0x0f)*4 + 8
	if len(ip) < start+probeSize {
		return nil
	}
	return ip[start : start+probeSize]
}

// emptied tells that a read which began at that time left the queue empty, so
// an older probe that is still missing is gone.
func (p *captureProof) emptied(began time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for n < len(p.pending) && began.Sub(p.pending[n].at) >= probeGrace {
		n++
	}
	p.loseLocked(n)
}

// restart drops what is known, so that trust takes new probes.
func (p *captureProof) restart() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.pending, p.inARow, p.doubt = nil, 0, false
}

// holds gives the verdict. One lost probe ends trust, a run of them wins it.
func (p *captureProof) holds(trusted bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inARow >= p.need || trusted && !p.doubt
}

// stolen notes that another program got packets while apps were let in.
func (p *captureProof) stolen(now time.Time) {
	p.thefts.add(now)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.need = p.thefts.probesNeeded(now)
}
