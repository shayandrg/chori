// Package ipcountry tells which country an IPv4 address is in, offline. Its
// table comes from the IPFire Location database, see NOTICE.txt.
package ipcountry

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"io"
	"net/netip"
	"sort"
	"sync"
)

//go:generate go run ../../cmd/build-ipcountry ../../build/tor/geoip table.bin.gz

//go:embed table.bin.gz
var packed []byte

// table splits all addresses into ranges. Each has its first address in starts
// and two letters in codes, which are zero where no country is known.
type table struct {
	starts []uint32
	codes  []byte
}

var load = sync.OnceValue(func() table {
	t, err := decode(packed)
	if err != nil {
		panic("ipcountry: " + err.Error())
	}
	return t
})

// Of returns two letters, or nothing for IPv6, a host name or an address in no
// country.
func Of(ip string) string {
	addr, err := netip.ParseAddr(ip)
	if err != nil || !addr.Unmap().Is4() {
		return ""
	}
	return load().find(addr.Unmap())
}

func (t table) find(addr netip.Addr) string {
	b := addr.As4()
	n := binary.BigEndian.Uint32(b[:])
	i := sort.Search(len(t.starts), func(i int) bool { return t.starts[i] > n }) - 1
	if i < 0 || t.codes[2*i] == 0 {
		return ""
	}
	return string(t.codes[2*i : 2*i+2])
}

// decode reads what Encode wrote.
func decode(packed []byte) (table, error) {
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		return table{}, err
	}
	raw, err := io.ReadAll(zr)
	if err != nil {
		return table{}, err
	}
	r := bytes.NewReader(raw)
	count, err := binary.ReadUvarint(r)
	if err != nil || count > uint64(len(raw)) {
		return table{}, io.ErrUnexpectedEOF
	}
	t := table{starts: make([]uint32, count), codes: make([]byte, 2*count)}
	start := uint64(0)
	for i := range t.starts {
		gap, err := binary.ReadUvarint(r)
		if err != nil {
			return table{}, err
		}
		start += gap
		t.starts[i] = uint32(start)
	}
	_, err = io.ReadFull(r, t.codes)
	return t, err
}
