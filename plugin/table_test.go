package plugin

import (
	"bytes"
	"reflect"
	"testing"
)

func TestTable(t *testing.T) {
	min := []byte("a=b;c")
	const want = "// x\nalpha = b\nc"
	splices := []Splice{
		{Off: 0, Del: 1, Ins: []byte("// x\nalpha")},
		{Off: 1, Del: 1, Ins: []byte(" = ")},
		{Off: 3, Del: 1, Ins: []byte("\n")},
	}
	names := []Name{{Short: "a", Long: "alpha"}, {Short: "B", Long: "Beta"}}

	plain := EncodeTable(splices, nil)
	named := EncodeTable(splices, names)
	if !bytes.HasPrefix(named, plain) || len(named) == len(plain) {
		t.Fatalf("names are not a section after the splices: %q, %q", plain, named)
	}
	for _, c := range []struct {
		table []byte
		names []Name
	}{{plain, nil}, {named, names}} {
		got, err := ApplyTable(min, c.table)
		if err != nil || string(got) != want {
			t.Errorf("ApplyTable = %q, %v", got, err)
		}
		back, err := TableNames(c.table)
		if err != nil || !reflect.DeepEqual(back, c.names) {
			t.Errorf("TableNames = %v, %v, want %v", back, err, c.names)
		}
	}
	if got, err := TableNames(nil); got != nil || err != nil {
		t.Errorf("TableNames(nil) = %v, %v", got, err)
	}

	// A table cut inside its names, or with something after them, is refused.
	for _, bad := range [][]byte{named[:len(named)-1], named[:len(plain)+2], append(bytes.Clone(named), 0)} {
		if _, err := ApplyTable(min, bad); err == nil {
			t.Errorf("ApplyTable accepted damaged table %q", bad)
		}
		if _, err := TableNames(bad); err == nil {
			t.Errorf("TableNames accepted damaged table %q", bad)
		}
	}
	if _, err := TableNames(plain[:len(plain)-1]); err == nil {
		t.Error("TableNames accepted a table cut inside its splices")
	}
}

func TestTableSplices(t *testing.T) {
	want := []Splice{{Off: 3, Del: 1, Ins: []byte("abc")}, {Off: 4, Del: 0, Ins: []byte("\n")}, {Off: 9, Del: 2}}
	for _, names := range [][]Name{nil, {{Short: "a", Long: "alpha"}}} {
		got, err := TableSplices(EncodeTable(want, names))
		if err != nil || len(got) != len(want) {
			t.Fatalf("TableSplices = %v, %v", got, err)
		}
		for i := range want {
			if got[i].Off != want[i].Off || got[i].Del != want[i].Del || string(got[i].Ins) != string(want[i].Ins) {
				t.Errorf("splice %d = %+v, want %+v", i, got[i], want[i])
			}
		}
	}
	if got, err := TableSplices(nil); got != nil || err != nil {
		t.Errorf("of no table: %v, %v", got, err)
	}
	if _, err := TableSplices([]byte{2, 0}); err == nil {
		t.Error("a damaged table was read")
	}
}
