package xraywrap

import (
	"os"

	"github.com/xtls/xray-core/common/platform"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/tun"
)

// CardVariable tells Xray which descriptor its network card has. Only root can
// create one, so chori's helper does that.
const CardVariable = platform.TunFdKey

func openTun(inst *core.Instance, in *core.InboundHandlerConfig) error {
	if err := core.AddInboundHandler(inst, in); err != nil {
		return err
	}
	_ = os.Unsetenv(CardVariable)
	for _, handler := range tunHandlers(inst) {
		nameTunPrograms(handler)
	}
	return nil
}

// closeDevice closes the descriptor itself, as Xray leaves one that it did not
// open to its owner.
func closeDevice(device tun.Tun) {
	if file, ok := hidden(device, "tunFile").(*os.File); ok && file != nil {
		_ = file.Close()
	}
}
