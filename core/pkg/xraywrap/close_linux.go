//go:build linux && !android

package xraywrap

import (
	"context"
	"reflect"
	"unsafe"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/features/inbound"
	"github.com/xtls/xray-core/proxy"
	"github.com/xtls/xray-core/proxy/tun"
	"gvisor.dev/gvisor/pkg/tcpip/stack"
)

func releaseTun(inst *core.Instance) {
	inbounds, ok := inst.GetFeature(inbound.ManagerType()).(inbound.Manager)
	if !ok {
		return
	}
	for _, handler := range inbounds.ListHandlers(context.Background()) {
		holder, ok := handler.(proxy.GetInbound)
		if !ok {
			continue
		}
		in, ok := holder.GetInbound().(*tun.Handler)
		if !ok {
			continue
		}
		netStack, _ := hidden(in, "stack").(tun.Stack)
		if netStack == nil {
			continue
		}
		ipStack, _ := hidden(netStack, "stack").(*stack.Stack)
		_ = netStack.Close()
		if ipStack != nil {
			// Late replies would still be written to the closed descriptor.
			_ = ipStack.RemoveNIC(1)
		}
		if device, ok := hidden(netStack, "tun").(tun.Tun); ok {
			_ = device.Close()
		}
	}
}

// hidden reads an unexported field, as Xray offers no way to reach its device.
func hidden(ptr any, name string) any {
	field := reflect.ValueOf(ptr).Elem().FieldByName(name)
	return reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Interface()
}
