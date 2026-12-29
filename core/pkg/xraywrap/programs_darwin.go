package xraywrap

import (
	"context"
	"net/netip"
	"os"
	"reflect"
	"strings"

	"github.com/choriconnect/chori-core/pkg/childproc"
	"github.com/choriconnect/chori-core/pkg/portproc"
	"github.com/choriconnect/chori-core/pkg/torclient"
	"github.com/choriconnect/chori-core/pkg/warpclient"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/proxy/tun"
	"github.com/xtls/xray-core/transport"
)

// programDispatcher tells Xray's router which program opened a connection. Xray
// cannot look that up on macOS, so its own process rules match nothing.
type programDispatcher struct{ routing.Dispatcher }

func nameTunPrograms(handler *tun.Handler) {
	field := hiddenField(handler, "dispatcher")
	next := field.Interface().(routing.Dispatcher)
	field.Set(reflect.ValueOf(programDispatcher{next}))
}

func (d programDispatcher) DispatchLink(ctx context.Context, dest xnet.Destination, link *transport.Link) error {
	content, inbound := session.ContentFromContext(ctx), session.InboundFromContext(ctx)
	if content != nil && inbound != nil {
		nameProgram(content, inbound.Source, dest)
	}
	return d.Dispatcher.DispatchLink(ctx, dest, link)
}

func nameProgram(content *session.Content, src, dest xnet.Destination) {
	var programs []string
	from, ok := netip.AddrFromSlice(src.Address.IP())
	to, known := netip.AddrFromSlice(dest.Address.IP())
	if ok && known {
		owner := portproc.OwnerOf(src.Network == xnet.Network_TCP,
			netip.AddrPortFrom(from.Unmap(), uint16(src.Port)), netip.AddrPortFrom(to.Unmap(), uint16(dest.Port)))
		if isOurs(owner.PID) {
			content.SetAttribute(ownAttribute, "1")
			// The helpers name other hosts than they connect to.
			content.SniffingRequest.Enabled = false
		}
		programs = owner.Programs
	}
	content.SetAttribute(programAttribute, strings.Join(programs, "\n"))
}

func isOurs(pid int) bool {
	id := uint32(pid)
	return pid == os.Getpid() || childproc.Owns(id) || warpclient.Owns(id) || torclient.Owns(id)
}
