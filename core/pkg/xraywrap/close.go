package xraywrap

import "github.com/xtls/xray-core/core"

// CloseInstance stops a tunnel's Xray and gives back its TUN device. Xray keeps
// the device open by itself, and then no later session can create it.
func CloseInstance(inst *core.Instance) error {
	err := inst.Close()
	releaseTun(inst)
	return err
}
