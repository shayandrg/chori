//go:build linux && !android

package xraywrap

import (
	"context"
	"fmt"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"unsafe"

	"github.com/choriconnect/chori-core/pkg/assist"
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/choriconnect/chori-core/pkg/portproc"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/session"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/features/routing"
	"github.com/xtls/xray-core/proxy"
	"github.com/xtls/xray-core/proxy/tun"
	"github.com/xtls/xray-core/transport"
)

// programDispatcher tells the routing rules which program a connection is from.
type programDispatcher struct {
	routing.Dispatcher
	program func(network string, from, to netip.AddrPort) (portproc.Socket, error)
	strict  bool // only some apps use the VPN, and those must never go direct
}

func (d *programDispatcher) DispatchLink(ctx context.Context, to xnet.Destination, link *transport.Link) error {
	in, content := session.InboundFromContext(ctx), session.ContentFromContext(ctx)
	// Name lookups all come from the system's resolver.
	if in != nil && content != nil && to.Port != 53 {
		s, err := d.program(to.Network.SystemString(), endpoint(in.Source), endpoint(to))
		if err != nil && d.strict {
			return fmt.Errorf("blocked a connection to %v: %w", to, err)
		}
		content.SetAttribute(programAttribute, s.Path)
		content.SetAttribute(startersAttr, strings.Join(append([]string{s.Path}, s.StartedBy...), "\n"))
	}
	return d.Dispatcher.DispatchLink(ctx, to, link)
}

func endpoint(d xnet.Destination) netip.AddrPort {
	addr, _ := netip.AddrFromSlice(d.Address.IP())
	return netip.AddrPortFrom(addr.Unmap(), uint16(d.Port))
}

// IdentifyPrograms makes the rules for apps work in inst. It must run before
// the VPN gets its routes.
func IdentifyPrograms(inst *core.Instance, cfg *model.RoutingConfig) {
	if cfg == nil {
		return
	}
	forApps := func(r model.RoutingRule) bool { return r.Enabled && len(r.Processes) > 0 }
	inbounds, ok := inst.GetFeature(inbound.ManagerType()).(inbound.Manager)
	if !ok || !slices.ContainsFunc(cfg.Rules, forApps) {
		return
	}
	strict := slices.ContainsFunc(cfg.Rules, func(r model.RoutingRule) bool {
		return forApps(r) && r.ID == SelectedAppsRule
	})
	for _, handler := range inbounds.ListHandlers(context.Background()) {
		holder, ok := handler.(proxy.GetInbound)
		if !ok {
			continue
		}
		in, ok := holder.GetInbound().(*tun.Handler)
		if !ok {
			continue
		}
		field := reflect.ValueOf(in).Elem().FieldByName("dispatcher")
		dispatcher := (*routing.Dispatcher)(unsafe.Pointer(field.UnsafeAddr()))
		*dispatcher = &programDispatcher{Dispatcher: *dispatcher, program: assist.Program, strict: strict}
	}
}
