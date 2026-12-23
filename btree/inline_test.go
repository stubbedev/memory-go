package btree_test

import (
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/btree"
	"github.com/stubbedev/memory-go/internal/testkit"
	"github.com/stubbedev/memory-go/memtest"
)

type inlineTree struct {
	*btree.Inline[uint64, uint64, btree.Ordered[uint64]]
	a memory.Allocator
}

func (t inlineTree) Set(k, v uint64) error { return t.Inline.Set(t.a, k, v) }

func FuzzInlineMatchesModel(f *testing.F) {
	f.Add(testkit.Seed(11, 1<<16))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		a := memtest.Local(t)
		var tr btree.Inline[uint64, uint64, btree.Ordered[uint64]]
		defer tr.Free(a)
		matchesModel(t, inlineTree{Inline: &tr, a: a}, data)
	})
}

func TestInlineMatchesModelOnGuarded(t *testing.T) {
	t.Parallel()

	a := memtest.Guarded(t)
	var tr btree.Inline[uint64, uint64, btree.Ordered[uint64]]
	defer tr.Free(a)
	matchesModel(t, inlineTree{Inline: &tr, a: a}, testkit.Seed(11, 1<<16))
}

type descending struct{}

func (descending) Compare(a, b int32) int { return int(b) - int(a) }

type series struct {
	ID     uint32
	Points btree.Inline[int32, float32, descending]
}

func TestInlineTreesLiveInsideOffHeapValues(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	all, err := memory.MakeSlice[series](a, 3)
	if err != nil {
		t.Fatal(err)
	}
	for i := range all.Elems() {
		s := &all.Elems()[i]
		s.ID = uint32(i)
		for k := range int32(500 * (i + 1)) {
			if err := s.Points.Set(a, k, float32(k)/2); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i := range all.Elems() {
		s := &all.Elems()[i]
		n := 500 * (i + 1)
		if s.Points.Len() != n {
			t.Fatalf("series %d: Len = %d, want %d", i, s.Points.Len(), n)
		}
		if k, _, _ := s.Points.Min(); k != int32(n-1) {
			t.Fatalf("series %d: Min = %d, want %d under descending order", i, k, n-1)
		}
		if v, ok := s.Points.Get(42); !ok || v != 21 {
			t.Fatalf("series %d: Get(42) = %v, %v", i, v, ok)
		}
		if err := s.Points.Free(a); err != nil {
			t.Fatal(err)
		}
	}
	if err := memory.FreeSlice(a, all); err != nil {
		t.Fatal(err)
	}
}

func TestInlineIsReusableAfterFree(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	var tr btree.Inline[uint64, uint64, btree.Ordered[uint64]]
	if _, ok := tr.Get(1); ok || tr.Len() != 0 {
		t.Fatal("zero Inline is not empty")
	}
	for round := range 2 {
		for i := range uint64(1000) {
			if err := tr.Set(a, i, i+uint64(round)); err != nil {
				t.Fatal(err)
			}
		}
		if v, ok := tr.Get(999); !ok || v != 999+uint64(round) {
			t.Fatalf("round %d: Get(999) = %d, %v", round, v, ok)
		}
		if err := tr.Free(a); err != nil {
			t.Fatal(err)
		}
		if tr.Len() != 0 {
			t.Fatalf("round %d: Len after Free = %d", round, tr.Len())
		}
	}
}

func BenchmarkInlineSetGetDelete(b *testing.B) {
	a := &memory.Local{}
	defer a.Close()
	var tr btree.Inline[uint64, uint64, btree.Ordered[uint64]]
	defer tr.Free(a)
	var i uint64
	for b.Loop() {
		key := (i * 0x9e3779b97f4a7c15) >> 44
		if err := tr.Set(a, key, i); err != nil {
			b.Fatal(err)
		}
		tr.Get(key)
		if i&1 == 0 {
			tr.Delete(key)
		}
		i++
	}
}
