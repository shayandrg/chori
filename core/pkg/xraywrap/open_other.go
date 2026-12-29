//go:build (!linux && !darwin) || android

package xraywrap

import "github.com/xtls/xray-core/core"

func newCore(cfg *core.Config) (*core.Instance, error) { return core.New(cfg) }
