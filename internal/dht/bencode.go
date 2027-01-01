// Package dht implements a zero-dependency pure-Go BEP-5 BitTorrent Mainline DHT
// iterative client for Master Server announce_peer and Client get_peers fallback discovery.
package dht

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strconv"
)

var ErrBadBencode = errors.New("dht: malformed bencode")

// EncodeBencode serializes int64, int, string, []byte, []any, or map[string]any into BEP-3 Bencode.
func EncodeBencode(v any) ([]byte, error) {
	var buf bytes.Buffer
	if err := encodeValue(&buf, v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func encodeValue(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case int:
		buf.WriteByte('i')
		buf.WriteString(strconv.Itoa(x))
		buf.WriteByte('e')
	case int64:
		buf.WriteByte('i')
		buf.WriteString(strconv.FormatInt(x, 10))
		buf.WriteByte('e')
	case uint16:
		buf.WriteByte('i')
		buf.WriteString(strconv.FormatUint(uint64(x), 10))
		buf.WriteByte('e')
	case string:
		buf.WriteString(strconv.Itoa(len(x)))
		buf.WriteByte(':')
		buf.WriteString(x)
	case []byte:
		buf.WriteString(strconv.Itoa(len(x)))
		buf.WriteByte(':')
		buf.Write(x)
	case []any:
		buf.WriteByte('l')
		for _, item := range x {
			if err := encodeValue(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte('e')
	case map[string]any:
		buf.WriteByte('d')
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			buf.WriteString(strconv.Itoa(len(k)))
			buf.WriteByte(':')
			buf.WriteString(k)
			if err := encodeValue(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('e')
	default:
		return fmt.Errorf("%w: unsupported type %T", ErrBadBencode, v)
	}
	return nil
}

// DecodeBencode decodes a BEP-3 Bencode payload into int64, []byte, []any, or map[string]any.
func DecodeBencode(data []byte) (any, error) {
	val, _, err := decodeAt(data, 0, 0)
	return val, err
}

func decodeAt(data []byte, pos int, depth int) (any, int, error) {
	if depth > 16 || pos >= len(data) {
		return nil, pos, ErrBadBencode
	}
	switch data[pos] {
	case 'i':
		end := bytes.IndexByte(data[pos+1:], 'e')
		if end <= 0 {
			return nil, pos, ErrBadBencode
		}
		n, err := strconv.ParseInt(string(data[pos+1:pos+1+end]), 10, 64)
		if err != nil {
			return nil, pos, ErrBadBencode
		}
		return n, pos + 1 + end + 1, nil
	case 'l':
		pos++
		var out []any
		for pos < len(data) && data[pos] != 'e' {
			item, next, err := decodeAt(data, pos, depth+1)
			if err != nil {
				return nil, pos, err
			}
			out = append(out, item)
			pos = next
		}
		if pos >= len(data) || data[pos] != 'e' {
			return nil, pos, ErrBadBencode
		}
		return out, pos + 1, nil
	case 'd':
		pos++
		out := make(map[string]any)
		for pos < len(data) && data[pos] != 'e' {
			kRaw, next, err := decodeBytes(data, pos)
			if err != nil {
				return nil, pos, err
			}
			val, next2, err := decodeAt(data, next, depth+1)
			if err != nil {
				return nil, next, err
			}
			out[string(kRaw)] = val
			pos = next2
		}
		if pos >= len(data) || data[pos] != 'e' {
			return nil, pos, ErrBadBencode
		}
		return out, pos + 1, nil
	default:
		if data[pos] >= '0' && data[pos] <= '9' {
			return decodeBytes(data, pos)
		}
		return nil, pos, ErrBadBencode
	}
}

func decodeBytes(data []byte, pos int) ([]byte, int, error) {
	colon := bytes.IndexByte(data[pos:], ':')
	if colon <= 0 {
		return nil, pos, ErrBadBencode
	}
	n, err := strconv.Atoi(string(data[pos : pos+colon]))
	if err != nil || n < 0 || n > len(data)-(pos+colon+1) {
		return nil, pos, ErrBadBencode
	}
	start := pos + colon + 1
	end := start + n
	cp := make([]byte, n)
	copy(cp, data[start:end])
	return cp, end, nil
}
