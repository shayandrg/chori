package xraywrap

import (
	"testing"

	"github.com/choriconnect/chori-core/pkg/model"
)

func TestReplaceChangesOnlyThatRoute(t *testing.T) {
	route := func(id string, speed int64) model.ProxyChainItem {
		return model.ProxyChainItem{Hop: model.ConfigNode{ID: id}, SpeedBytesPerSec: speed}
	}
	s := NewScanner()
	s.chains = []model.ProxyChainItem{route("a", 30), route("b", 20), route("c", 10)}
	before := s.Chains()

	newer := route("b", 5)
	s.Replace("b", &newer)
	s.Replace("unknown", &newer)
	s.Replace("a", nil)

	got := s.Chains()
	if len(got) != 2 || got[0].Hop.ID != "b" || got[0].SpeedBytesPerSec != 5 || got[1].Hop.ID != "c" {
		t.Fatalf("got %+v", got)
	}
	if before[1].SpeedBytesPerSec != 20 {
		t.Fatal("an earlier snapshot changed")
	}
}
