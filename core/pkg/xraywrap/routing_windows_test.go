package xraywrap

import (
	"reflect"
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

// The card names the sender, so the rule must not look the process up again:
// a lookup that fails would send a selected app direct.
func TestSelectedAppsRuleUsesTheCardsAnswer(t *testing.T) {
	cfg := &model.RoutingConfig{
		FinalAction: model.RouteDirect,
		Rules: []model.RoutingRule{
			{ID: "mine", Enabled: true, Action: model.RouteBlock, Processes: []string{"other.exe"}},
			{ID: SelectedAppsRule, Enabled: true, Action: model.RouteProxy, Processes: []string{"app.exe"}},
		},
	}
	find := func(mode model.TunnelMode) (selected, byProcess, dns bool) {
		for _, r := range BuildXrayRouting(cfg, mode, nil)["rules"].([]interface{}) {
			rule := r.(map[string]interface{})
			tags, _ := rule["inboundTag"].([]string)
			if reflect.DeepEqual(tags, []string{tunSelectedTag}) && rule["outboundTag"] == "proxy" {
				selected = true
			}
			if _, ok := rule["process"]; ok && rule["outboundTag"] == "proxy" {
				byProcess = true
			}
			for _, tag := range tags {
				dns = dns || tag == tunSelectedTag && rule["port"] == "53"
			}
		}
		return
	}
	if selected, byProcess, dns := find(model.ModeTun); !selected || byProcess || !dns {
		t.Errorf("VPN mode: selected=%v byProcess=%v dns=%v", selected, byProcess, dns)
	}
	if selected, _, _ := find(model.ModeLocalProxy); selected {
		t.Error("the rule is there without a VPN")
	}
}
