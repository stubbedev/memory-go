// Package chunks carves single values and short runs of a type from
// fixed-size off-heap chunks, the storage behind typedarena, pool and intern.
package chunks

import (
	"errors"
	"fmt"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/vector"
)

var (
	// ErrSize reports a chunk size that is not positive.
	ErrSize = errors.New("chunk size must be positive")
	// ErrZeroSize reports a type with no bytes to pool.
	ErrZeroSize = errors.New("pool of a zero-size type")
)

// Chunks hands out zeroed Ts from chunks of a fixed size. Runs longer than a
// chunk get a chunk of their own. It holds no Go pointers, so it may be stored
// off-heap; calls that may allocate or free take the allocator, which must be
// the same on every call.
type Chunks[T any] struct {
	size  int
	full  vector.Inline[memory.Slice[T]]
	big   vector.Inline[memory.Slice[T]]
	chunk memory.Slice[T]
	cur   int
	used  int
}

// Make returns Chunks of size elements each. It allocates nothing until the
// first Take.
func Make[T any](size int) (Chunks[T], error) {
	if size <= 0 {
		return Chunks[T]{}, fmt.Errorf("chunk size %d: %w", size, ErrSize)
	}
	if err := memory.CheckType[T](); err != nil {
		return Chunks[T]{}, err
	}
	return Chunks[T]{size: size, cur: -1, used: size}, nil
}

func (c *Chunks[T]) reserve(a memory.Allocator, n int) error {
	if n <= c.size-c.used && c.cur >= 0 {
		return nil
	}
	if c.cur+1 < c.full.Len() {
		c.cur++
		c.chunk = c.full.At(c.cur)
		clear(c.chunk.Elems())
		c.used = 0
		return nil
	}
	if err := c.full.Reserve(a, c.full.Len()+1); err != nil {
		return err
	}
	next, err := memory.MakeSlice[T](a, c.size)
	if err != nil {
		return err
	}
	if err := c.full.Push(a, next); err != nil {
		return errors.Join(err, memory.FreeSlice(a, next))
	}
	c.chunk, c.cur, c.used = next, c.full.Len()-1, 0
	return nil
}

// Take returns a reference to a new zeroed T.
func (c *Chunks[T]) Take(a memory.Allocator) (memory.Ref[T], error) {
	if c.used == c.size {
		if err := c.reserve(a, 1); err != nil {
			return memory.Ref[T]{}, err
		}
	}
	r := c.chunk.Ref(c.used)
	c.used++
	return r, nil
}

// TakeSlice returns n new zeroed Ts.
func (c *Chunks[T]) TakeSlice(a memory.Allocator, n int) ([]T, error) {
	v, err := c.TakeView(a, n)
	if err != nil {
		return nil, err
	}
	return v.Elems(), nil
}

// TakeView returns n new zeroed Ts as a handle that may be stored off-heap.
func (c *Chunks[T]) TakeView(a memory.Allocator, n int) (memory.View[T], error) {
	if n < 0 || n > c.size {
		return c.takeBig(a, n)
	}
	if err := c.reserve(a, n); err != nil {
		return memory.View[T]{}, err
	}
	v := c.chunk.View(c.used, c.used+n)
	c.used += n
	return v, nil
}

func (c *Chunks[T]) takeBig(a memory.Allocator, n int) (memory.View[T], error) {
	if err := c.big.Reserve(a, c.big.Len()+1); err != nil {
		return memory.View[T]{}, err
	}
	s, err := memory.MakeSlice[T](a, n)
	if err != nil {
		return memory.View[T]{}, err
	}
	if err := c.big.Push(a, s); err != nil {
		return memory.View[T]{}, errors.Join(err, memory.FreeSlice(a, s))
	}
	return s.View(0, n), nil
}

func (c *Chunks[T]) freeBig(a memory.Allocator) error {
	errs := make([]error, 0, c.big.Len()+1)
	for s := range c.big.Values() {
		errs = append(errs, memory.FreeSlice(a, s))
	}
	errs = append(errs, c.big.Free(a))
	return errors.Join(errs...)
}

// Reset makes all chunk memory available again, zeroed, and frees the
// oversized runs.
func (c *Chunks[T]) Reset(a memory.Allocator) error {
	if c.full.Len() > 0 {
		dirty := c.size
		if c.cur == 0 {
			dirty = c.used
		}
		c.chunk = c.full.At(0)
		clear(c.chunk.Elems()[:dirty])
		c.cur, c.used = 0, 0
	}
	return c.freeBig(a)
}

// Free releases every chunk, leaving c empty and ready for reuse.
func (c *Chunks[T]) Free(a memory.Allocator) error {
	errs := make([]error, 0, c.full.Len()+2)
	for s := range c.full.Values() {
		errs = append(errs, memory.FreeSlice(a, s))
	}
	errs = append(errs, c.full.Free(a), c.freeBig(a))
	c.chunk, c.cur, c.used = memory.Slice[T]{}, -1, c.size
	return errors.Join(errs...)
}
