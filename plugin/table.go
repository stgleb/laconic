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

// A Name is an identifier that a minified file shows in a shorter form.
type Name struct{ Short, Long string }

// EncodeTable packs splices, which must be in order and not overlap, and
// after them the names the minified text shortens, if any.
func EncodeTable(splices []Splice, names []Name) []byte {
	buf := binary.AppendUvarint(nil, uint64(len(splices)))
	pos := 0
	for _, s := range splices {
		buf = binary.AppendUvarint(buf, uint64(s.Off-pos))
		buf = binary.AppendUvarint(buf, uint64(s.Del))
		buf = binary.AppendUvarint(buf, uint64(len(s.Ins)))
		buf = append(buf, s.Ins...)
		pos = s.Off + s.Del
	}
	if len(names) > 0 {
		buf = binary.AppendUvarint(buf, uint64(len(names)))
		for _, n := range names {
			for _, s := range []string{n.Short, n.Long} {
				buf = binary.AppendUvarint(buf, uint64(len(s)))
				buf = append(buf, s...)
			}
		}
	}
	return buf
}

var errTable = errors.New("restore table is damaged or does not fit the minified text")

// reader takes a table apart from the front.
type reader struct{ b []byte }

func (r *reader) int() (int, bool) {
	v, n := binary.Uvarint(r.b)
	if n <= 0 || v > 1<<40 {
		return 0, false
	}
	r.b = r.b[n:]
	return int(v), true
}

// take returns the next bytes, their length given by the number before them.
func (r *reader) take() ([]byte, bool) {
	n, ok := r.int()
	if !ok || n > len(r.b) {
		return nil, false
	}
	b := r.b[:n]
	r.b = r.b[n:]
	return b, true
}

// names reads the names section, which is the rest of the table.
func (r *reader) names() ([]Name, error) {
	if len(r.b) == 0 {
		return nil, nil
	}
	count, ok := r.int()
	if !ok || count > len(r.b) {
		return nil, errTable
	}
	names := make([]Name, 0, count)
	for ; count > 0; count-- {
		short, ok1 := r.take()
		long, ok2 := r.take()
		if !ok1 || !ok2 {
			return nil, errTable
		}
		names = append(names, Name{string(short), string(long)})
	}
	if len(r.b) != 0 {
		return nil, errTable
	}
	return names, nil
}

// ApplyTable rebuilds the original from minified text and its table.
func ApplyTable(min, table []byte) ([]byte, error) {
	r := reader{table}
	count, ok := r.int()
	if !ok {
		return nil, errTable
	}
	out := make([]byte, 0, len(min)+len(table))
	pos := 0
	for ; count > 0; count-- {
		skip, ok1 := r.int()
		del, ok2 := r.int()
		ins, ok3 := r.take()
		if !ok1 || !ok2 || !ok3 || pos+skip+del > len(min) {
			return nil, errTable
		}
		out = append(out, min[pos:pos+skip]...)
		out = append(out, ins...)
		pos += skip + del
	}
	if _, err := r.names(); err != nil {
		return nil, err
	}
	return append(out, min[pos:]...), nil
}

// TableSplices returns the splices of a table, in order. Of no table at
// all it returns none.
func TableSplices(table []byte) ([]Splice, error) {
	if len(table) == 0 {
		return nil, nil
	}
	r := reader{table}
	count, ok := r.int()
	if !ok || count > len(table) {
		return nil, errTable
	}
	splices := make([]Splice, 0, count)
	pos := 0
	for ; count > 0; count-- {
		skip, ok1 := r.int()
		del, ok2 := r.int()
		ins, ok3 := r.take()
		if !ok1 || !ok2 || !ok3 {
			return nil, errTable
		}
		splices = append(splices, Splice{Off: pos + skip, Del: del, Ins: ins})
		pos += skip + del
	}
	if _, err := r.names(); err != nil {
		return nil, err
	}
	return splices, nil
}

// TableNames returns the names a table records, oldest first. A nil table
// has none.
func TableNames(table []byte) ([]Name, error) {
	if len(table) == 0 {
		return nil, nil
	}
	r := reader{table}
	count, ok := r.int()
	for ; ok && count > 0; count-- {
		_, ok1 := r.int()
		_, ok2 := r.int()
		_, ok3 := r.take()
		ok = ok1 && ok2 && ok3
	}
	if !ok {
		return nil, errTable
	}
	return r.names()
}
