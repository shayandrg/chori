package machelper

import (
	"net"
	"net/netip"
	"time"

	"github.com/choriconnect/chori-core/pkg/realcard"
)

// scopedRoute is the default route for sockets that are tied to one card.
// Without it macOS calls every address unreachable while the tunnel is up.
type scopedRoute struct {
	card    string
	gateway netip.Addr // invalid when the card needs none
}

func (r scopedRoute) args(action string) []string {
	args := []string{"-q", "-n", action, "-inet", "default"}
	if r.gateway.IsValid() {
		args = append(args, r.gateway.String())
	} else {
		args = append(args, "-interface", r.card)
	}
	return append(args, "-ifscope", r.card)
}

// wantedScope returns the route that has to exist, and the one that macOS has
// for the same card.
func wantedScope(defaults []realcard.Default, tunnel string) (want, have scopedRoute) {
	for _, d := range defaults {
		if !d.Scoped && d.Card != tunnel {
			want = scopedRoute{d.Card, d.Gateway}
			break
		}
	}
	for _, d := range defaults {
		if d.Scoped && d.Card == want.card {
			have = scopedRoute{d.Card, d.Gateway}
			break
		}
	}
	return want, have
}

// syncScope brings the route in line with the network that the Mac uses now.
func (s *session) syncScope() error {
	defaults, err := realcard.Defaults()
	if err != nil {
		return err
	}
	want, have := wantedScope(defaults, s.tunnel)
	if want == have {
		return nil
	}
	if have.card != "" {
		_ = run("/sbin/route", have.args("delete")...)
	}
	if err := run("/sbin/route", want.args("add")...); err != nil {
		return err
	}
	s.scope = want
	return nil
}

// followNetwork keeps the route right when the Mac changes to another network.
func (s *session) followNetwork() {
	stop, stopped := make(chan struct{}), make(chan struct{})
	s.stopFollowing = func() {
		close(stop)
		<-stopped
	}
	go func() {
		defer close(stopped)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				_ = s.syncScope()
			}
		}
	}()
}

func (s *session) dropScope() {
	if s.stopFollowing != nil {
		s.stopFollowing()
		s.stopFollowing = nil
	}
	ours := s.scope
	s.scope = scopedRoute{}
	if ours.card == "" {
		return
	}
	if _, err := net.InterfaceByName(ours.card); err != nil {
		return
	}
	defaults, err := realcard.Defaults()
	if err != nil {
		return
	}
	// Once another card is the main one, macOS needs this route itself.
	if want, have := wantedScope(defaults, s.tunnel); want == ours && have == ours {
		_ = run("/sbin/route", ours.args("delete")...)
	}
}
