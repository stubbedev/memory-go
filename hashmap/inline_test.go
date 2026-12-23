package hashmap_test

import (
	"errors"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/hashmap"
	"github.com/stubbedev/memory-go/internal/testkit"
	"github.com/stubbedev/memory-go/memtest"
)

type inlineMap struct {
	*hashmap.Inline[key, uint64]
	a memory.Allocator
}

func (m inlineMap) Set(k key, v uint64) error { return m.Inline.Set(m.a, k, v) }
func (m inlineMap) Clip() error               { return m.Inline.Clip(m.a) }

type inlineStrings struct {
	*hashmap.InlineStrings[uint64]
	a memory.Allocator
}

func (m inlineStrings) Set(k string, v uint64) error { return m.InlineStrings.Set(m.a, k, v) }
func (m inlineStrings) Clip() error                  { return m.InlineStrings.Clip(m.a) }
func (m inlineStrings) Delete(k string) (bool, error) {
	return m.InlineStrings.Delete(m.a, k)
}

func FuzzInlineMatchesMap(f *testing.F) {
	f.Add(testkit.Seed(7, 1<<16))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		a := memtest.Local(t)
		var m hashmap.Inline[key, uint64]
		defer m.Free(a)
		matchesMap(t, inlineMap{Inline: &m, a: a}, data)
	})
}

func TestInlineMatchesMapOnGuarded(t *testing.T) {
	t.Parallel()

	a := memtest.Guarded(t)
	var m hashmap.Inline[key, uint64]
	defer m.Free(a)
	matchesMap(t, inlineMap{Inline: &m, a: a}, testkit.Seed(7, 1<<16))
}

func FuzzInlineStringsMatchesMap(f *testing.F) {
	f.Add(testkit.Seed(9, 1<<16))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		a := memtest.Local(t)
		var m hashmap.InlineStrings[uint64]
		stringsMatchMap(t, inlineStrings{InlineStrings: &m, a: a}, data)
		if err := m.Free(a); err != nil {
			t.Fatal(err)
		}
	})
}

type graphNode struct {
	ID    uint32
	Edges hashmap.Inline[uint32, float32]
	Tags  hashmap.InlineStrings[uint8]
}

func TestInlineMapsLiveInsideOffHeapValues(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	nodes, err := memory.MakeSlice[graphNode](a, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := range nodes.Elems() {
		n := &nodes.Elems()[i]
		n.ID = uint32(i)
		for j := range uint32(100) {
			if err := n.Edges.Set(a, j, float32(i)+float32(j)/100); err != nil {
				t.Fatal(err)
			}
		}
		if err := n.Tags.Set(a, "node", uint8(i)); err != nil {
			t.Fatal(err)
		}
	}
	for i, n := range nodes.Elems() {
		if got, ok := n.Edges.Get(7); !ok || got != float32(i)+0.07 {
			t.Errorf("node %d edge 7 = %v, %v", i, got, ok)
		}
		if got, ok := n.Tags.Get("node"); !ok || got != uint8(i) {
			t.Errorf("node %d tag = %v, %v", i, got, ok)
		}
	}
	for i := range nodes.Elems() {
		n := &nodes.Elems()[i]
		if err := errors.Join(n.Edges.Free(a), n.Tags.Free(a)); err != nil {
			t.Fatal(err)
		}
	}
	if err := memory.FreeSlice(a, nodes); err != nil {
		t.Fatal(err)
	}
}

func TestInlineZeroValue(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	var m hashmap.Inline[uint64, uint64]
	if _, ok := m.Get(1); ok || m.Contains(1) || m.Delete(1) || m.Len() != 0 {
		t.Fatal("zero Inline is not empty")
	}
	for range m.All() {
		t.Fatal("zero Inline yields entries")
	}
	m.Clear()
	if err := m.Clip(a); err != nil {
		t.Fatal(err)
	}
	if v, found, err := m.GetOrSet(a, 1, 10); err != nil || found || v != 10 {
		t.Fatalf("GetOrSet = %d, %v, %v", v, found, err)
	}
	if err := m.Upsert(a, 1, func(old uint64, _ bool) uint64 { return old + 1 }); err != nil {
		t.Fatal(err)
	}
	if p, ok := m.Ptr(1); !ok || *p != 11 {
		t.Fatalf("Ptr(1) = %v, %v", p, ok)
	}
	if err := m.Reserve(a, 1000); err != nil {
		t.Fatal(err)
	}
	if !m.Delete(1) {
		t.Fatal("Delete(1) = false")
	}
	if err := m.Clip(a); err != nil {
		t.Fatal(err)
	}
	if a.Stats().Live != 0 {
		t.Errorf("Clip of an empty Inline kept %d allocations", a.Stats().Live)
	}
	if err := m.Set(a, 2, 2); err != nil {
		t.Fatal(err)
	}
	if err := m.Free(a); err != nil {
		t.Fatal(err)
	}
	if err := m.Set(a, 3, 3); err != nil {
		t.Fatal(err)
	}
	if got, ok := m.Get(3); !ok || got != 3 {
		t.Fatalf("Get(3) after Free and Set = %d, %v", got, ok)
	}
	if err := m.Free(a); err != nil {
		t.Fatal(err)
	}
}

func TestInlineRejectsPointerTypesOnFirstSet(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	var m hashmap.Inline[int, []byte]
	if err := m.Set(a, 1, nil); !errors.Is(err, memory.ErrHoldsPointers) {
		t.Fatalf("err = %v, want ErrHoldsPointers", err)
	}
	if m.Len() != 0 {
		t.Errorf("Len = %d after failed Set", m.Len())
	}
}
