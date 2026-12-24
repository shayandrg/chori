package xraywrap

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/choriconnect/chori-core/pkg/model"
)

// stunOpener is the finalmask that sends two STUN binding requests before the
// first packet of a UDP flow. The requests go to the proxy server itself, which
// ignores them. They are repeated every ten seconds while the flow sends,
// because the network forgets how a flow started once it was quiet.
func stunOpener() map[string]interface{} {
	var packets []interface{}
	for range 2 {
		// Type "binding request", no attributes, magic cookie, transaction ID.
		p := append(make([]byte, 0, 20), 0, 1, 0, 0, 0x21, 0x12, 0xa4, 0x42)
		p = p[:20]
		_, _ = rand.Read(p[8:])
		packets = append(packets, map[string]interface{}{
			"type":   "hex",
			"packet": hex.EncodeToString(p),
			"delay":  "5-10",
		})
	}
	return map[string]interface{}{
		"udp": []interface{}{map[string]interface{}{
			"type":     "noise",
			"settings": map[string]interface{}{"reset": "10-10", "noise": packets},
		}},
	}
}

// pinCertificate accepts only the certificate the link names. Xray no longer
// has allowInsecure, so this is the way to use a self-signed one.
func pinCertificate(tlsCfg map[string]interface{}, node model.ConfigNode) {
	if node.Protocol == "hysteria" {
		delete(tlsCfg, "allowInsecure")
	}
	if node.CertSHA256 != "" {
		tlsCfg["pinnedPeerCertSha256"] = node.CertSHA256
		delete(tlsCfg, "allowInsecure")
	}
}
