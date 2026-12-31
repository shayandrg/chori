//go:build linux && !android

package xraywrap

import (
	"github.com/choriconnect/chori-core/pkg/realcard"
	"github.com/xtls/xray-core/transport/internet"
)

func init() {
	if err := internet.RegisterDialerController(realcard.Control); err != nil {
		panic(err)
	}
}
