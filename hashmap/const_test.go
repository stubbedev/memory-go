package hashmap_test

import (
	"testing"

	"github.com/stubbedev/memory-go/hashmap"
	"github.com/stubbedev/memory-go/memtest"
)

func describeMap(m hashmap.Const[uint64, uint64]) (int, uint64, bool) {
	var sum uint64
	for k, v := range m.All() {
		sum += k * v
	}
	return m.Len(), sum, m.Contains(2)
}

func describeStrings(m hashmap.ConstStrings[uint64]) (int, uint64, bool) {
	v, _ := m.GetBytes([]byte("b"))
	return m.Len(), v, m.Contains("a")
}

func TestConstReadsEveryMapKind(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	m, err := hashmap.New[uint64, uint64](a, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Free()
	var inline hashmap.Inline[uint64, uint64]
	defer inline.Free(a)
	for k := range uint64(4) {
		if err := m.Set(k, k+1); err != nil {
			t.Fatal(err)
		}
		if err := inline.Set(a, k, k+1); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]hashmap.Const[uint64, uint64]{"Map": m, "Inline": &inline} {
		if n, sum, has := describeMap(c); n != 4 || sum != 0*1+1*2+2*3+3*4 || !has {
			t.Errorf("%s: Len %d, sum %d, Contains(2) %v", name, n, sum, has)
		}
	}

	s, err := hashmap.NewStrings[uint64](a, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Free()
	var inlineStrings hashmap.InlineStrings[uint64]
	defer inlineStrings.Free(a)
	for i, k := range []string{"a", "b"} {
		if err := s.Set(k, uint64(i)); err != nil {
			t.Fatal(err)
		}
		if err := inlineStrings.Set(a, k, uint64(i)); err != nil {
			t.Fatal(err)
		}
	}
	for name, c := range map[string]hashmap.ConstStrings[uint64]{"Strings": s, "InlineStrings": &inlineStrings} {
		if n, b, has := describeStrings(c); n != 2 || b != 1 || !has {
			t.Errorf("%s: Len %d, b %d, Contains(a) %v", name, n, b, has)
		}
	}
}
