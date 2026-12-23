package memory_test

import (
	"slices"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/memtest"
)

type constHolder struct {
	One  memory.ConstRef[point]
	Many memory.ConstView[int]
}

func TestConstHandlesStoredOffHeap(t *testing.T) {
	t.Parallel()

	if err := memory.CheckType[constHolder](); err != nil {
		t.Fatal(err)
	}
}

func TestConstViewReadsElements(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	s, err := memory.SliceFrom(a, []int{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { memory.FreeSlice(a, s) })
	v := s.Const()
	if v.Len() != 4 || v.At(2) != 3 || v.Ref(3).Load() != 4 {
		t.Fatalf("view = len %d, [2] %d, [3] %d", v.Len(), v.At(2), v.Ref(3).Load())
	}
	if got := slices.Collect(v.View(1, 3).Values()); !slices.Equal(got, []int{2, 3}) {
		t.Errorf("View(1, 3) = %v, want [2 3]", got)
	}
	dst := make([]int, 2)
	if n := v.CopyTo(dst); n != 2 || !slices.Equal(dst, []int{1, 2}) {
		t.Errorf("CopyTo = %d %v, want 2 [1 2]", n, dst)
	}
	for i, e := range v.All() {
		if e != s.Elems()[i] {
			t.Errorf("All [%d] = %d, want %d", i, e, s.Elems()[i])
		}
	}
	s.Elems()[0] = 9
	if v.At(0) != 9 {
		t.Errorf("At(0) = %d after write through owner, want 9", v.At(0))
	}
}

func TestConstConversions(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	p, err := memory.NewFrom(a, point{X: 1, Y: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { memory.Free(a, p) })
	if got := p.Const().Load(); got.X != 1 || got.Y != 2 {
		t.Errorf("Ptr.Const().Load() = %+v", got)
	}
	if got := p.Ref().Const().Load(); got.X != 1 {
		t.Errorf("Ref.Const().Load() = %+v", got)
	}
	if !(memory.ConstRef[point]{}).IsNil() {
		t.Error("zero ConstRef is not nil")
	}
	str, err := memory.NewString(a, "hello")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { memory.FreeString(a, str) })
	if got := memory.ConstString(str.Const()); got != "hello" {
		t.Errorf("ConstString = %q, want hello", got)
	}
	if got := memory.ConstString(memory.ConstView[byte]{}); got != "" {
		t.Errorf("ConstString(zero) = %q, want empty", got)
	}
	s, err := memory.SliceFrom(a, []int{5, 6, 7})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { memory.FreeSlice(a, s) })
	if got := s.View(1, 3).Const().At(0); got != 6 {
		t.Errorf("View.Const().At(0) = %d, want 6", got)
	}
}

func TestConstViewBounds(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	s, err := memory.SliceFrom(a, []int{1, 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { memory.FreeSlice(a, s) })
	v := s.Const()
	mustPanic(t, "view [1:3] out of range with length 2", func() { v.View(1, 3) })
	mustPanic(t, "view [2:1] out of range with length 2", func() { v.View(2, 1) })
	if v.View(2, 2).Len() != 0 {
		t.Error("empty View is not empty")
	}
}

func TestConstOfFreedSlicePanics(t *testing.T) {
	t.Parallel()

	if !memory.Checked {
		t.Skip("liveness checks are compiled out")
	}
	a := memtest.Local(t)
	s, err := memory.MakeSlice[int](a, 4)
	if err != nil {
		t.Fatal(err)
	}
	if err := memory.FreeSlice(a, s); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "after it was freed", func() { s.Const() })
}

func TestRegionConst(t *testing.T) {
	t.Parallel()

	r, err := memory.NewRegion[int](16)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if r.Const().Len() != 0 {
		t.Fatal("empty region has elements")
	}
	at, err := r.Grow(3)
	if err != nil {
		t.Fatal(err)
	}
	*r.Ptr(at) = 7
	if got := r.Const().At(0); got != 7 {
		t.Errorf("Const().At(0) = %d, want 7", got)
	}
}
