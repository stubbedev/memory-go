package vector

import (
	"iter"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/seq"
)

// Inline is a Vector that holds no Go pointers, so it may be stored off-heap: as
// a field of a value from memory.New, an element of another vector or the value
// of a map. Calls that may allocate or free take the allocator, which must be the
// same on every call. The zero Inline is empty, holds no memory and is ready for
// use. An Inline is a handle: a copy refers to the same elements, and only one
// copy may be used afterwards. It is not safe for concurrent use. Pointers and
// slices into it are valid until the next call that may grow or shrink it.
type Inline[T any] struct {
	buf   memory.Slice[T]
	elems memory.View[T]
	n     int
}

// Len returns the number of elements.
func (v *Inline[T]) Len() int { return v.n }

// Cap returns the number of elements v can hold without growing.
func (v *Inline[T]) Cap() int { return v.elems.Len() }

// Slice returns the elements as a Go slice.
func (v *Inline[T]) Slice() []T { return v.elems.Elems()[:v.n] }

// At returns element i. It panics if i is out of range.
func (v *Inline[T]) At(i int) T { return v.Slice()[i] }

// Ptr returns a pointer to element i. It panics if i is out of range.
func (v *Inline[T]) Ptr(i int) *T { return &v.Slice()[i] }

// Set replaces element i. It panics if i is out of range.
func (v *Inline[T]) Set(i int, value T) { v.Slice()[i] = value }

// Const returns a read-only handle to the elements, valid until the next call
// that may grow or shrink v.
func (v *Inline[T]) Const() memory.ConstView[T] { return v.elems.Const().View(0, v.n) }

// Reserve grows v, if needed, to hold at least n elements.
func (v *Inline[T]) Reserve(a memory.Allocator, n int) error {
	if n <= v.Cap() {
		return nil
	}
	return v.resize(a, grownCap(n, v.Cap()))
}

func grownCap(n, have int) int { return max(n, 2*have, 4) }

// Clip shrinks the capacity of v to its length, releasing its memory when v is
// empty.
func (v *Inline[T]) Clip(a memory.Allocator) error { return v.resize(a, v.n) }

func (v *Inline[T]) resize(a memory.Allocator, n int) error {
	buf, err := memory.ResizeSlice(a, v.buf, n)
	v.buf, v.elems = buf, buf.View(0, buf.Len())
	return err
}

// Push appends value.
func (v *Inline[T]) Push(a memory.Allocator, value T) error {
	if v.full() {
		if err := v.Reserve(a, v.n+1); err != nil {
			return err
		}
	}
	v.put(value)
	return nil
}

func (v *Inline[T]) full() bool { return v.n == v.Cap() }

func (v *Inline[T]) put(value T) {
	v.elems.Elems()[v.n] = value
	v.n++
}

// Append adds every value with one capacity check and one copy.
func (v *Inline[T]) Append(a memory.Allocator, values ...T) error {
	if err := v.Reserve(a, v.n+len(values)); err != nil {
		return err
	}
	v.putAll(values)
	return nil
}

func (v *Inline[T]) putAll(values []T) {
	copy(v.elems.Elems()[v.n:], values)
	v.n += len(values)
}

// Pop removes and returns the last element, or reports false if v is empty.
func (v *Inline[T]) Pop() (T, bool) {
	value, ok := v.Last()
	if ok {
		v.Truncate(v.n - 1)
	}
	return value, ok
}

// Last returns the last element, or reports false if v is empty.
func (v *Inline[T]) Last() (T, bool) {
	if v.n == 0 {
		var zero T
		return zero, false
	}
	return v.At(v.n - 1), true
}

// RemoveAt removes element i, shifting later elements down, and returns it. It
// panics if i is out of range.
func (v *Inline[T]) RemoveAt(i int) T {
	s := v.Slice()
	value := s[i]
	copy(s[i:], s[i+1:])
	v.Truncate(v.n - 1)
	return value
}

// DeleteFunc removes every element for which del returns true, keeping the
// order of the rest, and returns how many it removed.
func (v *Inline[T]) DeleteFunc(del func(T) bool) int {
	s := v.Slice()
	kept := 0
	for _, value := range s {
		if !del(value) {
			s[kept] = value
			kept++
		}
	}
	removed := v.n - kept
	v.Truncate(kept)
	return removed
}

// Truncate shortens v to n elements. It panics if n is out of range.
func (v *Inline[T]) Truncate(n int) {
	clear(v.elems.Elems()[n:v.n])
	v.n = n
}

// All yields each index and element in order.
func (v *Inline[T]) All() iter.Seq2[int, T] {
	return func(yield func(int, T) bool) {
		for i := range v.n {
			if !yield(i, v.At(i)) {
				return
			}
		}
	}
}

// Values yields each element in order.
func (v *Inline[T]) Values() iter.Seq[T] { return seq.Values(v.All()) }

// Free releases the elements, leaving v empty and ready for reuse.
func (v *Inline[T]) Free(a memory.Allocator) error {
	err := memory.FreeSlice(a, v.buf)
	*v = Inline[T]{}
	return err
}
