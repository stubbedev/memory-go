package btree_test

import (
	"cmp"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/btree"
	"github.com/stubbedev/memory-go/memtest"
)

func collectKeys(seq func(func(uint64, uint64) bool)) []uint64 {
	var keys []uint64
	for k := range seq {
		keys = append(keys, k)
	}
	return keys
}

func TestFrozenMatchesTree(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	tr, err := btree.New[uint64, uint64](a, cmp.Compare[uint64])
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Free()
	for i := range uint64(1000) {
		k := (i * 7919) % 1000 * 3
		if err := tr.Set(k, k+1); err != nil {
			t.Fatal(err)
		}
	}
	f, err := btree.Freeze(a, tr.All(), cmp.Compare[uint64])
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tree")
	if err := f.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	mapped, err := btree.OpenFrozen[uint64, uint64](path, cmp.Compare[uint64])
	if err != nil {
		t.Fatal(err)
	}
	defer mapped.Close()

	for name, c := range map[string]btree.Const[uint64, uint64]{"Tree": tr, "Frozen": mapped} {
		if got := collectKeys(c.All()); !slices.IsSorted(got) || len(got) != 1000 {
			t.Errorf("%s: All yields %d keys, sorted %v", name, len(got), slices.IsSorted(got))
		}
		if got := collectKeys(c.Backward()); len(got) != 1000 || got[0] != 2997 || got[999] != 0 {
			t.Errorf("%s: Backward = %d keys from %d", name, len(got), got[0])
		}
		if got := collectKeys(c.From(2990)); !slices.Equal(got, []uint64{2991, 2994, 2997}) {
			t.Errorf("%s: From(2990) = %v", name, got)
		}
		if got := collectKeys(c.Range(10, 20)); !slices.Equal(got, []uint64{12, 15, 18}) {
			t.Errorf("%s: Range(10, 20) = %v", name, got)
		}
		if got := collectKeys(c.Range(20, 10)); len(got) != 0 {
			t.Errorf("%s: Range(20, 10) = %v", name, got)
		}
		if v, ok := c.Get(300); !ok || v != 301 {
			t.Errorf("%s: Get(300) = %d, %v", name, v, ok)
		}
		if _, ok := c.Get(301); ok {
			t.Errorf("%s: Get(301) found an absent key", name)
		}
		if k, v, ok := c.Min(); !ok || k != 0 || v != 1 {
			t.Errorf("%s: Min = %d, %d, %v", name, k, v, ok)
		}
		if k, _, ok := c.Max(); !ok || k != 2997 {
			t.Errorf("%s: Max = %d, %v", name, k, ok)
		}
		if c.Len() != 1000 || len(slices.Collect(c.Values())) != 1000 {
			t.Errorf("%s: Len %d", name, c.Len())
		}
	}
}

func TestFrozenEmptyAndRejects(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	empty, err := btree.Freeze(a, maps.All(map[uint32]uint32{}), cmp.Compare[uint32])
	if err != nil {
		t.Fatal(err)
	}
	defer empty.Close()
	if _, _, ok := empty.Min(); ok {
		t.Error("Min of empty Frozen reported a key")
	}
	if _, _, ok := empty.Max(); ok {
		t.Error("Max of empty Frozen reported a key")
	}
	twice := func(yield func(int, int) bool) {
		for _, k := range []int{3, 1, 3} {
			if !yield(k, k) {
				return
			}
		}
	}
	if _, err := btree.Freeze(a, twice, cmp.Compare[int]); !errors.Is(err, btree.ErrDuplicateKey) {
		t.Errorf("duplicate: err = %v, want ErrDuplicateKey", err)
	}
	handles := func(yield func(int, memory.String) bool) { yield(1, memory.String{}) }
	if _, err := btree.Freeze(a, handles, cmp.Compare[int]); !errors.Is(err, memory.ErrHoldsPointers) {
		t.Errorf("handle value: err = %v, want ErrHoldsPointers", err)
	}
}

var _ btree.Const[int, int] = (*btree.Inline[int, int, btree.Ordered[int]])(nil)
