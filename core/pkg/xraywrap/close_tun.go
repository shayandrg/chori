//go:build (linux && !android) || darwin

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

func tunHandlers(inst *core.Instance) []*tun.Handler {
	inbounds, ok := inst.GetFeature(inbound.ManagerType()).(inbound.Manager)
	if !ok {
		return nil
	}
	var tuns []*tun.Handler
	for _, handler := range inbounds.ListHandlers(context.Background()) {
		if holder, ok := handler.(proxy.GetInbound); ok {
			if in, ok := holder.GetInbound().(*tun.Handler); ok {
				tuns = append(tuns, in)
			}
		}
	}
	return tuns
}

func releaseTun(inst *core.Instance) {
	for _, in := range tunHandlers(inst) {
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
			closeDevice(device)
		}
	}
}

// hidden reads an unexported field, as Xray offers no way to reach its device.
func hidden(ptr any, name string) any {
	return hiddenField(ptr, name).Interface()
}

func hiddenField(ptr any, name string) reflect.Value {
	field := reflect.ValueOf(ptr).Elem().FieldByName(name)
	return reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem()
}
