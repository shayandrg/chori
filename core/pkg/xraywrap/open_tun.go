//go:build (linux && !android) || darwin

package xraywrap

import (
	"slices"

	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/tun"
)

// newCore creates the TUN inbound last. Xray would otherwise keep the device
// open when a later part of the config fails, and block every next session.
func newCore(cfg *core.Config) (*core.Instance, error) {
	var tuns []*core.InboundHandlerConfig
	rest := slices.DeleteFunc(slices.Clone(cfg.Inbound), func(in *core.InboundHandlerConfig) bool {
		settings, err := in.ProxySettings.GetInstance()
		if _, isTun := settings.(*tun.Config); err != nil || !isTun {
			return false
		}
		tuns = append(tuns, in)
		return true
	})
	if len(tuns) == 0 {
		return core.New(cfg)
	}
	inst, err := core.New(&core.Config{
		Inbound: rest, Outbound: cfg.Outbound, App: cfg.App, Extension: cfg.Extension,
	})
	if err != nil {
		return nil, err
	}
	for _, in := range tuns {
		if err := openTun(inst, in); err != nil {
			_ = CloseInstance(inst)
			return nil, err
		}
	}
	return inst, nil
}
