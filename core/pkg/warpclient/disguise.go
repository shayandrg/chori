package warpclient

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// disguise is what the start of a MASQUE connection looks like to a filter.
type disguise struct {
	name       string
	serverName string   // the first one Aether sends
	flags      []string // for Aether
	http3Flags []string // for HTTP/3 alone
	gateway    string   // the only one to try, without a scan
}

var (
	// chrome is a Chrome that opens ChatGPT. Some networks let it through and cut
	// other WARP connections, over HTTP/3 only behind a STUN request.
	chrome = disguise{"chrome", "chatgpt.com", []string{
		"--masque-sni", "chatgpt.com",
		"--tls-ciphers", "ALL:!aPSK:!ECDSA+SHA1:!3DES",
		"--tls-groups", "X25519MLKEM768:X25519:P-256:P-384",
		"--tls-sigalgs", "mldsa44:mldsa65:mldsa87:ecdsa_secp256r1_sha256:rsa_pss_rsae_sha256:" +
			"rsa_pkcs1_sha256:ecdsa_secp384r1_sha384:rsa_pss_rsae_sha384:rsa_pkcs1_sha384:" +
			"rsa_pss_rsae_sha512:rsa_pkcs1_sha512",
		"--enable-grease-sigalgs",
		"--tls-cert-compression", "brotli",
		"--tls-alps", "new",
		"--enable-ech-grease",
		"--tls-trust-anchors", "44947.2.1:44947.2.6:44947.2.13:44947.2.14:44947.2.15:44947.2.18:" +
			"44947.2.19:44947.2.20:52580.200109.1.7:52580.200109.1.8:52580.200109.1.9:" +
			"52580.200109.1.10:52580.200109.1.11:52580.200109.1.12:52580.200109.1.13:" +
			"52580.200109.1.18:52580.200109.1.19:11129.9.1:11129.9.4:11129.9.5:11129.9.6:" +
			"11129.9.7:11129.9.8:11129.9.10:11129.9.11:11129.9.12:11129.9.13:11129.9.15",
	}, []string{"--opener", "stun"}, ""}
	// plain is Aether as it comes. Its first packet is smaller, and its
	// scan also tries other names and other ways to open HTTP/3.
	plain = disguise{"plain", "www.cloudflare.com", nil, nil, ""}
	// direct goes straight to one gateway behind a STUN request. It got through
	// a network where the scans of the other two found nothing.
	direct = disguise{"direct", "www.cloudflare.com", nil, []string{"--opener", "stun"}, "162.159.198.1:500"}
)

func (d disguise) args(t transport) []string {
	if t.carrier == HTTP3 {
		return slices.Concat(d.flags, d.http3Flags)
	}
	return d.flags
}

func disguiseFile(dir string, t transport) string {
	return filepath.Join(dir, "disguise-"+t.id)
}

// disguisesFor returns what to try for t, the one that worked last first.
func disguisesFor(dir string, t transport) []disguise {
	looks := []disguise{chrome, plain}
	if t.id == HTTP3 {
		// First, because it fails much sooner than a scan.
		looks = slices.Insert(looks, 0, direct)
	}
	raw, _ := os.ReadFile(disguiseFile(dir, t))
	last := strings.TrimSpace(string(raw))
	if i := slices.IndexFunc(looks, func(d disguise) bool { return d.name == last }); i > 0 {
		worked := looks[i]
		looks = slices.Insert(slices.Delete(looks, i, i+1), 0, worked)
	}
	return looks
}

func rememberDisguise(dir string, t transport, d disguise) {
	_ = os.WriteFile(disguiseFile(dir, t), []byte(d.name), 0o600)
}
