// Package pool provides a free-list allocator for a single type whose values
// live off the Go heap and are recycled individually.
//
// Get and Put never call the underlying allocator once a chunk has room, so
// they are the fastest way to allocate and free individual values in this
// module, and faster than new. The free list runs through the unused values
// themselves, so a pool adds no per-value overhead beyond rounding small types
// up to eight bytes. With the guards compiled in, each value also carries an
// 8-byte tag, and putting an Item twice, putting it into another pool, or reading
// it after Put panics.
package pool

import (
	"fmt"
	"reflect"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/chunks"
	"github.com/stubbedev/memory-go/internal/slot"
)

var (
	// ErrChunkSize reports a chunk size that is not positive.
	ErrChunkSize = chunks.ErrSize
	// ErrZeroSize reports a type with no bytes to pool.
	ErrZeroSize = chunks.ErrZeroSize
)

// Item is a T owned by a Pool. It may be stored off-heap. The zero Item is
// nil.
type Item[T any] struct {
	r memory.Ref[slot.Slot[T]]
}

// Value returns a Go pointer to the T, valid until the Item is put back.
func (it Item[T]) Value() *T {
	s := it.r.Value()
	if !s.Live() {
		slot.UseAfterPut("pool", s)
	}
	return &s.Value
}

// IsNil reports whether it refers to nothing.
func (it Item[T]) IsNil() bool { return it.r.IsNil() }

// Inline is a Pool that holds no Go pointers, so it may be stored off-heap: as
// a field of a value from memory.New or inside another container. Calls that
// may allocate or free take the allocator, which must be the same on every
// call. It allocates nothing until the first Get. It is not safe for
// concurrent use.
type Inline[T any] struct {
	c    chunks.Chunks[slot.Slot[T]]
	free memory.Ref[slot.Slot[T]]
	id   uint64
	n    int
}

// MakeInline returns an Inline that grows by chunkSize values at a time.
func MakeInline[T any](chunkSize int) (Inline[T], error) {
	var zero T
	if unsafe.Sizeof(zero) == 0 {
		return Inline[T]{}, fmt.Errorf("pool: %s: %w", reflect.TypeFor[T](), ErrZeroSize)
	}
	c, err := chunks.Make[slot.Slot[T]](chunkSize)
	if err != nil {
		return Inline[T]{}, err
	}
	return Inline[T]{c: c, id: slot.NewID()}, nil
}

// Len returns the number of Items handed out and not yet put back.
func (p *Inline[T]) Len() int { return p.n }

func nextOf[T any](s *slot.Slot[T]) *memory.Ref[slot.Slot[T]] {
	return (*memory.Ref[slot.Slot[T]])(unsafe.Pointer(&s.Value))
}

// Get returns a zeroed T.
func (p *Inline[T]) Get(a memory.Allocator) (Item[T], error) {
	r, ok := p.pop()
	if !ok {
		return p.fresh(a)
	}
	*r.Value() = slot.Slot[T]{}
	return p.lend(r), nil
}

// GetUninit is Get without zeroing a recycled value, which then holds what it
// held when it was put back, with its first eight bytes overwritten. Use it only
// for a value that is written in full before it is read.
func (p *Inline[T]) GetUninit(a memory.Allocator) (Item[T], error) {
	r, ok := p.pop()
	if !ok {
		return p.fresh(a)
	}
	return p.lend(r), nil
}

func (p *Inline[T]) pop() (memory.Ref[slot.Slot[T]], bool) {
	r := p.free
	if r.IsNil() {
		return r, false
	}
	p.free = *nextOf(r.Value())
	return r, true
}

func (p *Inline[T]) fresh(a memory.Allocator) (Item[T], error) {
	r, err := p.c.Take(a)
	if err != nil {
		return Item[T]{}, err
	}
	return p.lend(r), nil
}

func (p *Inline[T]) lend(r memory.Ref[slot.Slot[T]]) Item[T] {
	r.Value().Mark(p.id)
	p.n++
	return Item[T]{r: r}
}

// Put returns it to p, invalidating it.
func (p *Inline[T]) Put(it Item[T]) {
	if it.r.IsNil() {
		panic("pool: Put of the zero Item")
	}
	s := it.r.Value()
	if !s.Unmark(p.id) {
		slot.NotLive("pool", s)
	}
	*(*uintptr)(unsafe.Pointer(nextOf(s))) = uintptr(unsafe.Pointer(p.free.Value()))
	p.free = it.r
	p.n--
}

// Free releases every chunk, invalidating all Items, and leaves p empty and
// ready for reuse.
func (p *Inline[T]) Free(a memory.Allocator) error {
	p.free, p.n = memory.Ref[slot.Slot[T]]{}, 0
	return p.c.Free(a)
}

// Pool hands out zeroed Ts and takes them back for reuse. It is not safe for
// concurrent use.
type Pool[T any] struct {
	alloc memory.Allocator
	items Inline[T]
}

// New returns a Pool that grows by chunkSize values at a time. It allocates
// nothing until the first Get.
func New[T any](a memory.Allocator, chunkSize int) (*Pool[T], error) {
	items, err := MakeInline[T](chunkSize)
	if err != nil {
		return nil, err
	}
	return &Pool[T]{alloc: a, items: items}, nil
}

// Len returns the number of Items handed out and not yet put back.
func (p *Pool[T]) Len() int { return p.items.Len() }

// Get returns a zeroed T.
func (p *Pool[T]) Get() (Item[T], error) { return p.items.Get(p.alloc) }

// GetUninit is Get without zeroing a recycled value, which then holds what it
// held when it was put back, with its first eight bytes overwritten. Use it only
// for a value that is written in full before it is read.
func (p *Pool[T]) GetUninit() (Item[T], error) { return p.items.GetUninit(p.alloc) }

// Put returns it to p, invalidating it.
func (p *Pool[T]) Put(it Item[T]) { p.items.Put(it) }

// Free releases every chunk, invalidating all Items. p must not be used
// afterwards.
func (p *Pool[T]) Free() error { return p.items.Free(p.alloc) }
