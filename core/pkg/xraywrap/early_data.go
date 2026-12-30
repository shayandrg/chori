package xraywrap

import (
	"strings"

	"github.com/choriconnect/chori-core/pkg/model"
)

// earlyDataMax fits a VLESS header and a browser's TLS hello.
const earlyDataMax = "2560"

// ExitNode is the server that traffic leaves from. With req.EarlyData the first
// bytes travel inside the WebSocket request, which saves a round trip for every
// connection. A server that does not know this loses them, so the app asks for
// it only for its own exits. Without TLS the network would see them.
func ExitNode(req model.ConnectRequest, mainNode model.ConfigNode) model.ConfigNode {
	exit := mainNode
	if req.Direct {
		exit = req.Hop
	}
	if !req.EarlyData || !strings.EqualFold(strings.TrimSpace(exit.TLS), "tls") {
		return exit
	}
	switch strings.ToLower(strings.TrimSpace(exit.Network)) {
	case "ws", "websocket":
	default:
		return exit
	}
	path, query, _ := strings.Cut(defaultStr(exit.Path, "/"), "?")
	for _, param := range strings.Split(query, "&") {
		if strings.HasPrefix(param, "ed=") {
			return exit
		}
	}
	if query != "" {
		query += "&"
	}
	exit.Path = path + "?" + query + "ed=" + earlyDataMax
	return exit
}
