package plugin

import (
	"encoding/binary"
	"errors"
)

// A Splice says how one place in a minified file differs from the original:
// at offset Off of the minified text, Del bytes are dropped and Ins is put
// in their place.
type Splice struct {
	Off, Del int
	Ins      []byte
}

// EncodeTable packs splices, which must be in order and not overlap.
func EncodeTable(splices []Splice) []byte {
	buf := binary.AppendUvarint(nil, uint64(len(splices)))
	pos := 0
	for _, s := range splices {
		buf = binary.AppendUvarint(buf, uint64(s.Off-pos))
		buf = binary.AppendUvarint(buf, uint64(s.Del))
		buf = binary.AppendUvarint(buf, uint64(len(s.Ins)))
		buf = append(buf, s.Ins...)
		pos = s.Off + s.Del
	}
	return buf
}

var errTable = errors.New("restore table does not fit the minified text")

// ApplyTable rebuilds the original from minified text and its table.
func ApplyTable(min, table []byte) ([]byte, error) {
	next := func() (int, bool) {
		v, n := binary.Uvarint(table)
		if n <= 0 || v > 1<<40 {
			return 0, false
		}
		table = table[n:]
		return int(v), true
	}
	count, ok := next()
	if !ok {
		return nil, errTable
	}
	out := make([]byte, 0, len(min)+len(table))
	pos := 0
	for ; count > 0; count-- {
		skip, ok1 := next()
		del, ok2 := next()
		ins, ok3 := next()
		if !ok1 || !ok2 || !ok3 || pos+skip+del > len(min) || ins > len(table) {
			return nil, errTable
		}
		out = append(out, min[pos:pos+skip]...)
		out = append(out, table[:ins]...)
		table = table[ins:]
		pos += skip + del
	}
	if len(table) != 0 {
		return nil, errTable
	}
	return append(out, min[pos:]...), nil
}
