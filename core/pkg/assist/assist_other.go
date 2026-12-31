//go:build !linux || android

// Package assist helps the Linux VPN service. Other systems do not need it.
package assist

import "github.com/choriconnect/chori-core/pkg/model"

func Serve(func(*model.RoutingConfig) *model.RoutingConfig) error { return nil }

func Rules(cfg *model.RoutingConfig, local func(*model.RoutingConfig) *model.RoutingConfig) (*model.RoutingConfig, error) {
	return local(cfg), nil
}
