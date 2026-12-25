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
