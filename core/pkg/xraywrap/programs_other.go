//go:build !linux || android

package xraywrap

import (
	"github.com/choriconnect/chori-core/pkg/model"
	"github.com/xtls/xray-core/core"
)

func IdentifyPrograms(*core.Instance, *model.RoutingConfig) {}
