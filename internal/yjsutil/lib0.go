package yjsutil

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
)

var (
	errUnexpectedEOF = errors.New("yjsutil: unexpected end of binary input")
	errInvalidFormat = errors.New("yjsutil: invalid lib0/yjs binary encoding")
)

// Undefined represents JavaScript's `undefined` value in lib0 Any encoding (tag 127).
type Undefined struct{}

// Encoder implements the lib0 binary encoding primitives used by Yjs UpdateEncoderV1.
type Encoder struct {
	buf []byte
}

// NewEncoder creates an empty lib0 Encoder.
func NewEncoder() *Encoder {
	return &Encoder{buf: make([]byte, 0, 128)}
}

// Bytes returns the encoded byte slice.
func (e *Encoder) Bytes() []byte {
	out := make([]byte, len(e.buf))
	copy(out, e.buf)
	return out
}

// WriteUint8 appends a single byte.
func (e *Encoder) WriteUint8(b byte) {
	e.buf = append(e.buf, b)
}

// WriteBytes appends raw bytes without a length prefix.
func (e *Encoder) WriteBytes(b []byte) {
	e.buf = append(e.buf, b...)
}

// WriteVarUint encodes an unsigned integer using lib0 variable-length encoding (7 bits per byte).
func (e *Encoder) WriteVarUint(v uint64) {
	for v > 0x7f {
		e.buf = append(e.buf, 0x80|byte(v&0x7f))
		v >>= 7
	}
	e.buf = append(e.buf, byte(v&0x7f))
}

// WriteVarInt encodes a signed integer using lib0 variable-length encoding
// (first byte: bit 7 = continue, bit 6 = sign, bits 0..5 = magnitude low 6 bits).
func (e *Encoder) WriteVarInt(v int64) {
	isNeg := v < 0
	var u uint64
	if isNeg {
		u = uint64(-v)
	} else {
		u = uint64(v)
	}
	first := byte(u & 0x3f)
	if isNeg {
		first |= 0x40
	}
	u >>= 6
	if u > 0 {
		first |= 0x80
	}
	e.buf = append(e.buf, first)
	for u > 0 {
		b := byte(u & 0x7f)
		u >>= 7
		if u > 0 {
			b |= 0x80
		}
		e.buf = append(e.buf, b)
	}
}

// WriteVarBytes writes a varUint length prefix followed by raw bytes.
func (e *Encoder) WriteVarBytes(b []byte) {
	e.WriteVarUint(uint64(len(b)))
	e.buf = append(e.buf, b...)
}

// WriteVarString writes a UTF-8 string with a varUint byte-length prefix.
func (e *Encoder) WriteVarString(s string) {
	e.WriteVarUint(uint64(len(s)))
	e.buf = append(e.buf, s...)
}

// WriteFloat32 writes a big-endian IEEE 754 float32.
func (e *Encoder) WriteFloat32(v float32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], math.Float32bits(v))
	e.buf = append(e.buf, b[:]...)
}

// WriteFloat64 writes a big-endian IEEE 754 float64.
func (e *Encoder) WriteFloat64(v float64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], math.Float64bits(v))
	e.buf = append(e.buf, b[:]...)
}

// WriteBigInt64 writes a big-endian signed 64-bit integer.
func (e *Encoder) WriteBigInt64(v int64) {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(v))
	e.buf = append(e.buf, b[:]...)
}

// WriteAny encodes an arbitrary JSON/JS-compatible value using lib0's Any format.
func (e *Encoder) WriteAny(v any) {
	switch val := v.(type) {
	case Undefined:
		e.WriteUint8(127)
	case nil:
		e.WriteUint8(126)
	case bool:
		if val {
			e.WriteUint8(120)
		} else {
			e.WriteUint8(121)
		}
	case int:
		e.writeAnyInt(int64(val))
	case int32:
		e.writeAnyInt(int64(val))
	case int64:
		e.writeAnyInt(val)
	case uint:
		e.writeAnyInt(int64(val))
	case uint32:
		e.writeAnyInt(int64(val))
	case float32:
		e.WriteUint8(124)
		e.WriteFloat32(val)
	case float64:
		if !math.IsNaN(val) && !math.IsInf(val, 0) && math.Trunc(val) == val && math.Abs(val) <= 0x7fffffff {
			e.WriteUint8(125)
			e.WriteVarInt(int64(val))
		} else {
			e.WriteUint8(123)
			e.WriteFloat64(val)
		}
	case string:
		e.WriteUint8(119)
		e.WriteVarString(val)
	case []byte:
		e.WriteUint8(116)
		e.WriteVarBytes(val)
	case []any:
		e.WriteUint8(117)
		e.WriteVarUint(uint64(len(val)))
		for _, item := range val {
			e.WriteAny(item)
		}
	case map[string]any:
		e.WriteUint8(118)
		keys := make([]string, 0, len(val))
		for k := range val {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		e.WriteVarUint(uint64(len(keys)))
		for _, k := range keys {
			e.WriteVarString(k)
			e.WriteAny(val[k])
		}
	default:
		e.WriteUint8(127)
	}
}

func (e *Encoder) writeAnyInt(v int64) {
	if v >= -0x7fffffff && v <= 0x7fffffff {
		e.WriteUint8(125)
		e.WriteVarInt(v)
		return
	}
	e.WriteUint8(122)
	e.WriteBigInt64(v)
}

// Decoder implements the lib0 binary decoding primitives used by Yjs UpdateDecoderV1.
type Decoder struct {
	data []byte
	pos  int
}

// NewDecoder constructs a lib0 Decoder over data.
func NewDecoder(data []byte) *Decoder {
	return &Decoder{data: data}
}

// Remaining returns the number of unread bytes.
func (d *Decoder) Remaining() int {
	return len(d.data) - d.pos
}

// ReadUint8 reads a single byte.
func (d *Decoder) ReadUint8() (byte, error) {
	if d.pos >= len(d.data) {
		return 0, errUnexpectedEOF
	}
	b := d.data[d.pos]
	d.pos++
	return b, nil
}

// ReadBytes reads exactly n raw bytes.
func (d *Decoder) ReadBytes(n int) ([]byte, error) {
	if n < 0 || d.pos+n > len(d.data) {
		return nil, errUnexpectedEOF
	}
	out := make([]byte, n)
	copy(out, d.data[d.pos:d.pos+n])
	d.pos += n
	return out, nil
}

// ReadVarUint reads a lib0 unsigned variable-length integer.
func (d *Decoder) ReadVarUint() (uint64, error) {
	var (
		num   uint64
		shift uint
	)
	for {
		if d.pos >= len(d.data) {
			return 0, errUnexpectedEOF
		}
		b := d.data[d.pos]
		d.pos++
		if shift > 63 {
			return 0, fmt.Errorf("%w: varuint overflow", errInvalidFormat)
		}
		num |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return num, nil
		}
		shift += 7
	}
}

// ReadVarInt reads a lib0 signed variable-length integer.
func (d *Decoder) ReadVarInt() (int64, error) {
	if d.pos >= len(d.data) {
		return 0, errUnexpectedEOF
	}
	r := d.data[d.pos]
	d.pos++
	num := uint64(r & 0x3f)
	isNeg := (r & 0x40) != 0
	if (r & 0x80) == 0 {
		if isNeg {
			return -int64(num), nil
		}
		return int64(num), nil
	}
	shift := uint(6)
	for {
		if d.pos >= len(d.data) {
			return 0, errUnexpectedEOF
		}
		r = d.data[d.pos]
		d.pos++
		if shift > 63 {
			return 0, fmt.Errorf("%w: varint overflow", errInvalidFormat)
		}
		num |= uint64(r&0x7f) << shift
		if (r & 0x80) == 0 {
			if isNeg {
				return -int64(num), nil
			}
			return int64(num), nil
		}
		shift += 7
	}
}

// ReadVarBytes reads a varUint length prefix followed by that many bytes.
func (d *Decoder) ReadVarBytes() ([]byte, error) {
	n, err := d.ReadVarUint()
	if err != nil {
		return nil, err
	}
	if n > uint64(d.Remaining()) {
		return nil, errUnexpectedEOF
	}
	return d.ReadBytes(int(n))
}

// ReadVarString reads a UTF-8 string prefixed by its varUint byte length.
func (d *Decoder) ReadVarString() (string, error) {
	b, err := d.ReadVarBytes()
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// ReadFloat32 reads a big-endian IEEE 754 float32.
func (d *Decoder) ReadFloat32() (float32, error) {
	b, err := d.ReadBytes(4)
	if err != nil {
		return 0, err
	}
	return math.Float32frombits(binary.BigEndian.Uint32(b)), nil
}

// ReadFloat64 reads a big-endian IEEE 754 float64.
func (d *Decoder) ReadFloat64() (float64, error) {
	b, err := d.ReadBytes(8)
	if err != nil {
		return 0, err
	}
	return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
}

// ReadBigInt64 reads a big-endian signed 64-bit integer.
func (d *Decoder) ReadBigInt64() (int64, error) {
	b, err := d.ReadBytes(8)
	if err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b)), nil
}

// ReadAny decodes a lib0 Any-encoded value.
func (d *Decoder) ReadAny() (any, error) {
	tag, err := d.ReadUint8()
	if err != nil {
		return nil, err
	}
	switch tag {
	case 127:
		return Undefined{}, nil
	case 126:
		return nil, nil
	case 125:
		return d.ReadVarInt()
	case 124:
		return d.ReadFloat32()
	case 123:
		return d.ReadFloat64()
	case 122:
		return d.ReadBigInt64()
	case 121:
		return false, nil
	case 120:
		return true, nil
	case 119:
		return d.ReadVarString()
	case 118:
		n, err := d.ReadVarUint()
		if err != nil {
			return nil, err
		}
		if n > uint64(d.Remaining()) {
			return nil, errUnexpectedEOF
		}
		obj := make(map[string]any, n)
		for i := uint64(0); i < n; i++ {
			k, err := d.ReadVarString()
			if err != nil {
				return nil, err
			}
			v, err := d.ReadAny()
			if err != nil {
				return nil, err
			}
			obj[k] = v
		}
		return obj, nil
	case 117:
		n, err := d.ReadVarUint()
		if err != nil {
			return nil, err
		}
		if n > uint64(d.Remaining()) {
			return nil, errUnexpectedEOF
		}
		arr := make([]any, n)
		for i := uint64(0); i < n; i++ {
			v, err := d.ReadAny()
			if err != nil {
				return nil, err
			}
			arr[i] = v
		}
		return arr, nil
	case 116:
		return d.ReadVarBytes()
	default:
		return nil, fmt.Errorf("%w: unknown lib0 any tag %d", errInvalidFormat, tag)
	}
}
