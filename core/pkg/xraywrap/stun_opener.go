package xraywrap

import (
	"crypto/rand"
	"encoding/hex"

	"github.com/choriconnect/chori-core/pkg/model"
)

// stunMask is the finalmask entry that sends two STUN binding requests before the
// first packet of a UDP flow. The requests go to the proxy server itself, which
// ignores them. They are repeated every ten seconds while the flow sends,
// because the network forgets how a flow started once it was quiet.
func stunMask() map[string]interface{} {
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
		"type":     "noise",
		"settings": map[string]interface{}{"reset": "10-10", "noise": packets},
	}
}

// pinCertificate accepts only the certificate the link names, also a
// self-signed one, and even if the link would accept any.
func pinCertificate(tlsCfg map[string]interface{}, node model.ConfigNode) {
	if node.CertSHA256 != "" {
		tlsCfg["pinnedPeerCertSha256"] = node.CertSHA256
		delete(tlsCfg, "allowInsecure")
	}
}
