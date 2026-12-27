package xraywrap

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/parser"
	"github.com/xtls/xray-core/infra/conf"
)

// The pinned Xray caches Hysteria clients by destination for the lifetime
// of the process. Resolve these internal names only in our shared dialer.
// Exported profiles use the original address.
var hysteriaTargets sync.Map

func hysteriaAlias(target string, n model.ConfigNode, mark int32, iface string) string {
	key, _ := json.Marshal([]any{target, n.Address, n.Port, n.Password, n.SNI, n.CertSHA256, n.ALPN, n.Opener, mark, iface})
	sum := sha256.Sum256(key)
	alias := fmt.Sprintf("%x.hy2.invalid", sum[:20])
	hysteriaTargets.Store(alias, target)
	return alias
}

type hyStats struct {
	retries, successes, legacy, failed, cert, route, timeout atomic.Int64
	explicit                                                 map[string]bool
	mark                                                     int32
}

type hyFailureKey struct{}

// Xray closes the HTTP probe pipe on handshake failure. Capture the reason
// before it becomes EOF, without recording addresses or credentials.
func recordHyFailure(ctx context.Context, err error) {
	reason, ok := ctx.Value(hyFailureKey{}).(*atomic.Value)
	if !ok {
		return
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "certificate"), strings.Contains(msg, "x509"):
		reason.Store("certificate")
	case strings.Contains(msg, "unreachable network"), strings.Contains(msg, "network is unreachable"), strings.Contains(msg, "no route"):
		reason.Store("route")
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline"):
		reason.Store("timeout")
	}
}

func (s *hyStats) summary() string {
	msg := ""
	if n := s.retries.Load(); n > 0 {
		msg += fmt.Sprintf(". STUN retries passed %d/%d delay checks", s.successes.Load(), n)
	}
	if n := s.failed.Load(); n > 0 {
		msg += fmt.Sprintf(". %d Hysteria 2 delay checks failed", n)
	}
	if n := s.cert.Load(); n > 0 {
		msg += fmt.Sprintf(". Certificate errors %d", n)
	}
	if n := s.route.Load(); n > 0 {
		msg += fmt.Sprintf(". Unreachable destinations %d", n)
	}
	if n := s.timeout.Load(); n > 0 {
		msg += fmt.Sprintf(". Timeouts %d", n)
	}
	if n := s.legacy.Load(); n > 0 {
		msg += fmt.Sprintf(". Ignored insecure=1 on %d Hysteria 2 links. Self-signed servers require a trusted pinSHA256", n)
	}
	if msg != "" {
		LogInfo("Hysteria 2 scan" + msg)
	}
	return msg
}

// Only promote a fallback after the delay check succeeds. All subsequent
// chain, speed, save and share operations must use that same transport.
func (s *hyStats) probe(ctx context.Context, p *Prober, n *model.ConfigNode, ip string, timeout time.Duration) (int, *conf.OutboundDetourConfig, error) {
	ob, err := BuildOutboundDetour(*n, "hop", "", ip, s.mark, "")
	if err != nil {
		return 0, nil, err
	}
	if n.Protocol != "hysteria" {
		delay, err := p.MeasureRealDelay(ctx, ob, timeout)
		return delay, ob, err
	}
	failure := new(atomic.Value)
	ctx = context.WithValue(ctx, hyFailureKey{}, failure)
	delay, err := p.MeasureRealDelay(ctx, ob, timeout)
	if n.Insecure && n.CertSHA256 == "" {
		s.legacy.Add(1)
	}
	if ctx.Err() != nil || (err == nil && delay > 0) {
		return delay, ob, err
	}
	if n.Opener == "" {
		retry := *n
		retry.Opener = model.OpenerSTUN
		retry.Insecure = false
		uri, buildErr := BuildShareURI(retry)
		if buildErr != nil {
			return 0, nil, buildErr
		}
		parsed, reason, ok := parser.ParseURI(uri)
		if !ok {
			return 0, nil, fmt.Errorf("invalid STUN retry (%s)", reason)
		}
		if s.explicit[parsed.ID] {
			return delay, ob, err
		}
		retry.ID, retry.RawURI = parsed.ID, uri
		failure = new(atomic.Value)
		ctx = context.WithValue(ctx, hyFailureKey{}, failure)
		ob, err = BuildOutboundDetour(retry, "hop", "", ip, s.mark, "")
		if err != nil {
			return 0, nil, err
		}
		s.retries.Add(1)
		delay, err = p.MeasureRealDelay(ctx, ob, timeout)
		if err == nil && delay > 0 {
			*n = retry
			s.successes.Add(1)
			return delay, ob, nil
		}
	}
	switch failure.Load() {
	case "certificate":
		s.cert.Add(1)
	case "route":
		s.route.Add(1)
	case "timeout":
		s.timeout.Add(1)
	}
	s.failed.Add(1)
	return delay, ob, err
}
