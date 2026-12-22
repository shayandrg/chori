package psiphonclient

import (
	"bytes"
	"compress/zlib"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// The public server list, exactly as Psiphon publishes it at serverListURL.
// Psiphon fetches a newer one itself once it is connected.
//
//go:embed server_list_compressed
var bundledList []byte

const (
	serverListURL = "https://s3.amazonaws.com//psiphon/web/mjr4-p23r-puwl/server_list_compressed"
	// Psiphon signs the list with this key.
	serverListKey = "MIICIDANBgkqhkiG9w0BAQEFAAOCAg0AMIICCAKCAgEAt7Ls+/39r+T6zNW7GiVpJfzq/xvL9SBH5rIFnk0RXYEYavax3WS6HOD35eTAqn8AniOwiH+DOkvgSKF2caqk/y1dfq47Pdymtwzp9ikpB1C5OfAysXzBiwVJlCdajBKvBZDerV1cMvRzCKvKwRmvDmHgphQQ7WfXIGbRbmmk6opMBh3roE42KcotLFtqp0RRwLtcBRNtCdsrVsjiI1Lqz/lH+T61sGjSjQ3CHMuZYSQJZo/KrvzgQXpkaCTdbObxHqb6/+i1qaVOfEsvjoiyzTxJADvSytVtcTjijhPEV6XskJVHE1Zgl+7rATr/pDQkw6DPCNBS1+Y6fy7GstZALQXwEDN/qhQI9kWkHijT8ns+i1vGg00Mk/6J75arLhqcodWsdeG/M/moWgqQAnlZAGVtJI1OgeF5fsPpXu4kctOfuZlGjVZXQNW34aOzm8r8S0eVZitPlbhcPiR4gT/aSMz/wd8lZlzZYsje/Jr8u/YtlwjjreZrGRmG8KMOzukV3lLmMppXFMvl4bxv6YFEmIuTsOhbLTwFgh7KYNjodLj/LsqRVfwz31PgWQFTEPICV7GCvgVlPRxnofqKSjgTWI4mxDhBpVcATvaoBl1L/6WLbFvBsoAUBItWwctO2xalKxF5szhGm8lccoc5MZr8kfE0uxMgsxz4er68iCID+rsCAQM="
	// It signs single servers it hands out later with this one.
	serverEntryKey = "sHuUVTWaRyh5pZwy4UguSgkwmBe0EHtJJkoF5WrxmvA="
)

// openList checks Psiphon's signature and returns the server entries, one a line.
func openList(raw []byte) (string, error) {
	z, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return "", err
	}
	plain, err := io.ReadAll(io.LimitReader(z, 32<<20))
	if err != nil {
		return "", err
	}
	var signed struct {
		Data      string `json:"data"`
		Signature []byte `json:"signature"`
	}
	if err := json.Unmarshal(plain, &signed); err != nil {
		return "", err
	}
	der, err := base64.StdEncoding.DecodeString(serverListKey)
	if err != nil {
		return "", err
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return "", err
	}
	key, ok := parsed.(*rsa.PublicKey)
	if !ok {
		return "", errors.New("unexpected key type")
	}
	digest := sha256.Sum256([]byte(signed.Data))
	if err := rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], signed.Signature); err != nil {
		return "", fmt.Errorf("server list signature: %w", err)
	}
	return signed.Data, nil
}

// writeServers saves the bundled entries where Psiphon can read them.
func writeServers(dir string) (path, entries string, err error) {
	if entries, err = openList(bundledList); err != nil {
		return "", "", fmt.Errorf("Psiphon server list: %w", err)
	}
	path = filepath.Join(dir, "servers.txt")
	if old, readErr := os.ReadFile(path); readErr == nil && string(old) == entries {
		return path, entries, nil
	}
	return path, entries, os.WriteFile(path, []byte(entries), 0o600)
}

// fastlyHost returns a hostname that Fastly forwards to a Psiphon server, or
// "" when the list has none.
func fastlyHost(entries string) string {
	for line := range strings.Lines(entries) {
		raw, err := hex.DecodeString(strings.TrimSpace(line))
		if err != nil {
			continue
		}
		// Four legacy fields come before the JSON.
		fields := strings.SplitN(string(raw), " ", 5)
		if len(fields) < 5 {
			continue
		}
		var entry struct {
			Host      string   `json:"meekFrontingHost"`
			Addresses []string `json:"meekFrontingAddresses"`
		}
		if json.Unmarshal([]byte(fields[4]), &entry) != nil || entry.Host == "" {
			continue
		}
		for _, addr := range entry.Addresses {
			if isFastly(addr) {
				return entry.Host
			}
		}
	}
	return ""
}
