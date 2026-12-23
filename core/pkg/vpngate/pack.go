package vpngate

import (
	"encoding/binary"
	"errors"
)

// pack is SoftEther's key-value message. Each name holds one value here; the
// format allows several.
type pack []packValue

type packValue struct {
	name string
	val  any // uint32, uint64, []byte or string
}

const (
	packInt   = 0
	packData  = 1
	packStr   = 2
	packUni   = 3
	packInt64 = 4
)

var errPack = errors.New("malformed SoftEther message")

func (p *pack) add(name string, val any) {
	switch v := val.(type) {
	case int:
		val = uint32(v)
	case bool:
		val = uint32(0)
		if v {
			val = uint32(1)
		}
	}
	*p = append(*p, packValue{name, val})
}

func (p pack) get(name string) any {
	for _, v := range p {
		if v.name == name {
			return v.val
		}
	}
	return nil
}

func (p pack) int(name string) uint32  { v, _ := p.get(name).(uint32); return v }
func (p pack) data(name string) []byte { v, _ := p.get(name).([]byte); return v }

func (p pack) marshal() []byte {
	be := binary.BigEndian
	b := be.AppendUint32(nil, uint32(len(p)))
	for _, v := range p {
		// Names count the terminator that is not sent.
		b = be.AppendUint32(b, uint32(len(v.name)+1))
		b = append(b, v.name...)
		switch val := v.val.(type) {
		case uint32:
			b = be.AppendUint32(b, packInt)
			b = be.AppendUint32(b, 1)
			b = be.AppendUint32(b, val)
		case uint64:
			b = be.AppendUint32(b, packInt64)
			b = be.AppendUint32(b, 1)
			b = be.AppendUint64(b, val)
		case []byte:
			b = be.AppendUint32(b, packData)
			b = be.AppendUint32(b, 1)
			b = be.AppendUint32(b, uint32(len(val)))
			b = append(b, val...)
		case string:
			b = be.AppendUint32(b, packStr)
			b = be.AppendUint32(b, 1)
			b = be.AppendUint32(b, uint32(len(val)))
			b = append(b, val...)
		}
	}
	return b
}

func parsePack(b []byte) (pack, error) {
	r := reader{b: b}
	var p pack
	for n := r.u32(); n > 0 && !r.bad; n-- {
		size := r.u32()
		if size == 0 {
			return nil, errPack
		}
		name := string(r.take(int(size - 1)))
		kind, count := r.u32(), r.u32()
		for i := uint32(0); i < count && !r.bad; i++ {
			var val any
			switch kind {
			case packInt:
				val = r.u32()
			case packInt64:
				val = r.u64()
			case packData:
				val = r.take(int(r.u32()))
			case packStr, packUni:
				val = string(r.take(int(r.u32())))
			default:
				return nil, errPack
			}
			if i == 0 {
				p = append(p, packValue{name, val})
			}
		}
	}
	if r.bad {
		return nil, errPack
	}
	return p, nil
}

// reader takes big-endian fields off a buffer. After running out it returns
// zeros and sets bad.
type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if n < 0 || n > len(r.b) {
		r.bad, r.b = true, nil
		return nil
	}
	out := r.b[:n:n]
	r.b = r.b[n:]
	return out
}

func (r *reader) u8() byte {
	if b := r.take(1); b != nil {
		return b[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if b := r.take(2); b != nil {
		return binary.BigEndian.Uint16(b)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if b := r.take(4); b != nil {
		return binary.BigEndian.Uint32(b)
	}
	return 0
}

func (r *reader) u64() uint64 {
	if b := r.take(8); b != nil {
		return binary.BigEndian.Uint64(b)
	}
	return 0
}
