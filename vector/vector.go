// Package vector provides a growable slice whose elements live off the Go heap.
package vector

import (
	"iter"

	memory "github.com/stubbedev/memory-go"
)

// Vector is a growable sequence of off-heap Ts. It is not safe for concurrent
// use. Pointers and slices into it are valid until the next call that may
// grow or shrink it, except on a Vector from NewStable.
type Vector[T any] struct {
	alloc  memory.Allocator
	region *memory.Region[T]
	items  Inline[T]
}

// New returns an empty Vector with room for capacity elements.
func New[T any](a memory.Allocator, capacity int) (*Vector[T], error) {
	v := &Vector[T]{alloc: a}
	if err := v.items.resize(a, capacity); err != nil {
		return nil, err
	}
	return v, nil
}

// From returns a Vector holding a copy of values.
func From[T any](a memory.Allocator, values []T) (*Vector[T], error) {
	v, err := New[T](a, len(values))
	if err != nil {
		return nil, err
	}
	v.items.putAll(values)
	return v, nil
}

// NewStable returns an empty Vector that never moves its elements, so pointers
// into it stay valid as it grows, and growing never copies. It reserves address
// space for maxLen elements, using memory only for those it holds, and growing
// past maxLen returns memory.ErrRegionFull. maxLen may be much larger than the
// Vector is likely to get.
func NewStable[T any](maxLen int) (*Vector[T], error) {
	region, err := memory.NewRegion[T](maxLen)
	if err != nil {
		return nil, err
	}
	return &Vector[T]{region: region}, nil
}

// Len returns the number of elements.
func (v *Vector[T]) Len() int { return v.items.Len() }

// Cap returns the number of elements v can hold without growing.
func (v *Vector[T]) Cap() int { return v.items.Cap() }

// Slice returns the elements as a Go slice.
func (v *Vector[T]) Slice() []T { return v.items.Slice() }

// At returns element i. It panics if i is out of range.
func (v *Vector[T]) At(i int) T { return v.items.At(i) }

// Ptr returns a pointer to element i. It panics if i is out of range.
func (v *Vector[T]) Ptr(i int) *T { return v.items.Ptr(i) }

// Set replaces element i. It panics if i is out of range.
func (v *Vector[T]) Set(i int, value T) { v.items.Set(i, value) }

// Const returns a read-only handle to the elements, valid until the next call
// that may grow or shrink v.
func (v *Vector[T]) Const() memory.ConstView[T] { return v.items.Const() }

// Reserve grows v, if needed, to hold at least n elements. On a Vector from NewStable,
// n past its maxLen returns memory.ErrRegionFull and leaves v as it was.
func (v *Vector[T]) Reserve(n int) error {
	if v.region == nil {
		return v.items.Reserve(v.alloc, n)
	}
	if n <= v.Cap() {
		return nil
	}
	target := grownCap(n, v.Cap())
	if n <= v.region.Cap() {
		target = min(target, v.region.Cap())
	}
	return v.resizeRegion(target)
}

// Clip shrinks the capacity of v to its length.
func (v *Vector[T]) Clip() error {
	if v.region == nil {
		return v.items.Clip(v.alloc)
	}
	return v.resizeRegion(v.Len())
}

func (v *Vector[T]) resizeRegion(n int) error {
	if have := v.region.Len(); n > have {
		if _, err := v.region.Grow(n - have); err != nil {
			return err
		}
	} else if err := v.region.Truncate(n); err != nil {
		return err
	}
	v.items.elems = v.region.View()
	return nil
}

// Push appends value.
func (v *Vector[T]) Push(value T) error {
	if v.items.full() {
		if err := v.Reserve(v.Len() + 1); err != nil {
			return err
		}
	}
	v.items.put(value)
	return nil
}

// Pop removes and returns the last element, or reports false if v is empty.
func (v *Vector[T]) Pop() (T, bool) { return v.items.Pop() }

// Last returns the last element, or reports false if v is empty.
func (v *Vector[T]) Last() (T, bool) { return v.items.Last() }

// RemoveAt removes element i, shifting later elements down, and returns it. It
// panics if i is out of range.
func (v *Vector[T]) RemoveAt(i int) T { return v.items.RemoveAt(i) }

// DeleteFunc removes every element for which del returns true, keeping the
// order of the rest, and returns how many it removed.
func (v *Vector[T]) DeleteFunc(del func(T) bool) int { return v.items.DeleteFunc(del) }

// Truncate shortens v to n elements. It panics if n is out of range.
func (v *Vector[T]) Truncate(n int) { v.items.Truncate(n) }

// All yields each index and element in order.
func (v *Vector[T]) All() iter.Seq2[int, T] { return v.items.All() }

// Values yields each element in order.
func (v *Vector[T]) Values() iter.Seq[T] { return v.items.Values() }

// Free releases the elements and leaves v empty. A Vector from NewStable must
// not be used afterwards.
func (v *Vector[T]) Free() error {
	if v.region != nil {
		v.items = Inline[T]{}
		return v.region.Close()
	}
	return v.items.Free(v.alloc)
}

// Append adds every value with one capacity check and one copy, which beats
// calling Push in a loop by a wide margin on large inputs.
func (v *Vector[T]) Append(values ...T) error {
	if err := v.Reserve(v.Len() + len(values)); err != nil {
		return err
	}
	v.items.putAll(values)
	return nil
}
