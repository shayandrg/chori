// Command fetch-relays refreshes the VPN Gate relays that are built into the
// core. Run it in core before a release:
//
//	go run ./cmd/fetch-relays
package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"time"

	"github.com/choriconnect/chori-core/pkg/vpngate"
)

const target = "pkg/vpngate/relays.json.gz"

func main() {
	dir, err := os.MkdirTemp("", "relays")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 10 * time.Second}).DialContext(ctx, network, addr)
	}
	relays, err := vpngate.Relays(context.Background(), dir, dial)
	if err != nil {
		log.Fatal(err)
	}
	raw, err := json.Marshal(relays)
	if err != nil {
		log.Fatal(err)
	}
	var b bytes.Buffer
	z, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	if _, err := z.Write(raw); err != nil {
		log.Fatal(err)
	}
	if err := z.Close(); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(target, b.Bytes(), 0o644); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("%d relays, %d bytes\n", len(relays), b.Len())
}
