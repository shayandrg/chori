package xraywrap

import "github.com/choriconnect/chori-core/pkg/model"

// replaceItem puts newer in the place of the route with that ID.
// Without newer the route is dropped.
func replaceItem(items []model.ProxyChainItem, id string, newer *model.ProxyChainItem) []model.ProxyChainItem {
	var out []model.ProxyChainItem
	for _, it := range items {
		if it.Hop.ID != id {
			out = append(out, it)
		} else if newer != nil {
			out = append(out, *newer)
		}
	}
	return out
}

// putItem adds item, or in a re-test puts it in the place of its old result.
func putItem(items []model.ProxyChainItem, item model.ProxyChainItem, retest bool) []model.ProxyChainItem {
	if retest {
		items = replaceItem(items, item.Hop.ID, &item)
	} else {
		items = append(items, item)
	}
	sortChainsBestFirst(items)
	return items
}

func (s *Scanner) Replace(id string, newer *model.ProxyChainItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chains = replaceItem(s.chains, id, newer)
}

func (s *CdnScanner) Replace(id string, newer *model.ProxyChainItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = replaceItem(s.items, id, newer)
}

func (s *FragmentScanner) Replace(id string, newer *model.ProxyChainItem) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = replaceItem(s.items, id, newer)
}
