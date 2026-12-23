package vector_test

import (
	"slices"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/testkit"
	"github.com/stubbedev/memory-go/memtest"
	"github.com/stubbedev/memory-go/vector"
)

type inlineVector struct {
	*vector.Inline[uint64]
	a memory.Allocator
}

func (v inlineVector) Push(x uint64) error { return v.Inline.Push(v.a, x) }
func (v inlineVector) Clip() error         { return v.Inline.Clip(v.a) }
func (v inlineVector) Reserve(n int) error { return v.Inline.Reserve(v.a, n) }

func FuzzInlineMatchesSlice(f *testing.F) {
	f.Add(testkit.Seed(2, 1<<15))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, data []byte) {
		a := memtest.Local(t)
		var v vector.Inline[uint64]
		defer v.Free(a)
		matchesSlice(t, inlineVector{Inline: &v, a: a}, data)
	})
}

func TestInlineMatchesSliceOnGuarded(t *testing.T) {
	t.Parallel()

	a := memtest.Guarded(t)
	var v vector.Inline[uint64]
	defer v.Free(a)
	matchesSlice(t, inlineVector{Inline: &v, a: a}, testkit.Seed(2, 1<<15))
}

type adjacency struct {
	Node  uint32
	Edges vector.Inline[uint32]
}

func TestInlineVectorsNestOffHeap(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	var graph vector.Inline[adjacency]
	for i := range uint32(50) {
		if err := graph.Push(a, adjacency{Node: i}); err != nil {
			t.Fatal(err)
		}
		edges := &graph.Ptr(int(i)).Edges
		for j := range i {
			if err := edges.Push(a, j); err != nil {
				t.Fatal(err)
			}
		}
	}
	for i, n := range graph.All() {
		if n.Node != uint32(i) || n.Edges.Len() != i {
			t.Fatalf("node %d = %d with %d edges", i, n.Node, n.Edges.Len())
		}
		if i > 0 && n.Edges.At(i-1) != uint32(i-1) {
			t.Fatalf("node %d last edge = %d", i, n.Edges.At(i-1))
		}
	}
	for i := range graph.Len() {
		if err := graph.Ptr(i).Edges.Free(a); err != nil {
			t.Fatal(err)
		}
	}
	if err := graph.Free(a); err != nil {
		t.Fatal(err)
	}
}

func TestInlineZeroValue(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	var v vector.Inline[int]
	if v.Len() != 0 || v.Cap() != 0 || v.Slice() != nil || v.Const().Len() != 0 {
		t.Fatal("zero Inline is not empty")
	}
	if _, ok := v.Pop(); ok {
		t.Fatal("Pop on zero Inline reported an element")
	}
	if err := v.Clip(a); err != nil {
		t.Fatal(err)
	}
	if err := v.Append(a, 1, 2, 3); err != nil {
		t.Fatal(err)
	}
	c := v.Const()
	if got := slices.Collect(c.Values()); !slices.Equal(got, []int{1, 2, 3}) {
		t.Fatalf("Const = %v", got)
	}
	v.Truncate(0)
	if err := v.Clip(a); err != nil {
		t.Fatal(err)
	}
	if a.Stats().Live != 0 {
		t.Errorf("Clip of an empty Inline kept %d allocations", a.Stats().Live)
	}
	if err := v.Free(a); err != nil {
		t.Fatal(err)
	}
}

func TestVectorConst(t *testing.T) {
	t.Parallel()

	v, err := vector.From(memtest.Local(t), []int{4, 5, 6, 7})
	if err != nil {
		t.Fatal(err)
	}
	defer v.Free()
	v.Truncate(3)
	c := v.Const()
	if c.Len() != 3 || c.At(2) != 6 {
		t.Fatalf("Const = len %d, [2] %d", c.Len(), c.At(2))
	}
	s, err := vector.NewStable[int](16)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Free()
	if err := s.Append(1, 2); err != nil {
		t.Fatal(err)
	}
	if got := slices.Collect(s.Const().Values()); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("stable Const = %v", got)
	}
}
