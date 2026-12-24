package server

import "github.com/choriconnect/chori-core/pkg/xraywrap"

type countriesReply struct {
	Countries  map[string]string `json:"countries"`  // two letters by address, where known
	Cloudflare []string          `json:"cloudflare"` // the addresses that are Cloudflare's
}

func newCountriesReply(places map[string]xraywrap.Place) countriesReply {
	reply := countriesReply{Countries: map[string]string{}, Cloudflare: []string{}}
	for address, place := range places {
		if place.Country != "" {
			reply.Countries[address] = place.Country
		}
		if place.Cloudflare {
			reply.Cloudflare = append(reply.Cloudflare, address)
		}
	}
	return reply
}
