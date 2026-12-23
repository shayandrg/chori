package ipcountry

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// Encode packs a Tor GeoIP file: sorted lines of "first,last,CC", where the
// addresses are numbers.
func Encode(geoip io.Reader) ([]byte, error) {
	var t table
	add := func(start uint64, code string) {
		if len(code) != 2 || code == "??" {
			code = "\x00\x00"
		}
		if n := len(t.codes); n > 0 && string(t.codes[n-2:]) == code {
			return
		}
		t.starts = append(t.starts, uint32(start))
		t.codes = append(t.codes, code...)
	}
	next := uint64(0)
	lines := bufio.NewScanner(geoip)
	for lines.Scan() {
		line := lines.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ",")
		if len(f) != 3 {
			return nil, fmt.Errorf("unexpected line %q", line)
		}
		first, err1 := strconv.ParseUint(f[0], 10, 32)
		last, err2 := strconv.ParseUint(f[1], 10, 32)
		if err1 != nil || err2 != nil || first < next || last < first {
			return nil, fmt.Errorf("unexpected range %q", line)
		}
		if first > next {
			add(next, "")
		}
		add(first, f[2])
		next = last + 1
	}
	if err := lines.Err(); err != nil {
		return nil, err
	}
	if next < 1<<32 {
		add(next, "")
	}

	raw := binary.AppendUvarint(nil, uint64(len(t.starts)))
	before := uint32(0)
	for _, start := range t.starts {
		raw = binary.AppendUvarint(raw, uint64(start-before))
		before = start
	}
	raw = append(raw, t.codes...)
	var out bytes.Buffer
	zw, err := gzip.NewWriterLevel(&out, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
