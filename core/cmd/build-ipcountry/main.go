// build-ipcountry packs the GeoIP file of a Tor release into the table that
// pkg/ipcountry embeds.
package main

import (
	"log"
	"os"

	"github.com/choriconnect/chori-core/pkg/ipcountry"
)

func main() {
	if len(os.Args) != 3 {
		log.Fatal("usage: build-ipcountry <tor geoip file> <table.bin.gz>")
	}
	in, err := os.Open(os.Args[1])
	if err != nil {
		log.Fatal(err)
	}
	defer in.Close()
	packed, err := ipcountry.Encode(in)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(os.Args[2], packed, 0o644); err != nil {
		log.Fatal(err)
	}
}
