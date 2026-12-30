package xraywrap

import (
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

func TestOwnTrafficGoesOutBeforeTheDNSRule(t *testing.T) {
	for _, cfg := range []*model.RoutingConfig{nil, {FinalAction: model.RouteProxy}} {
		rules := BuildXrayRouting(cfg, model.ModeTun, nil)["rules"].([]interface{})
		first := rules[0].(map[string]interface{})
		attrs, _ := first["attrs"].(map[string]string)
		tags, _ := first["inboundTag"].([]string)
		if attrs[ownAttribute] != "1" || first["outboundTag"] != "direct" || len(tags) != 1 || tags[0] != "tun-in" {
			t.Errorf("the first rule is %v", first)
		}
	}
}
