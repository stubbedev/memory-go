// Package intern stores each distinct string once, off the Go heap, and names it
// with a 4-byte Symbol. Repeated text, such as field names or log labels, then
// costs one copy, and comparing two Symbols is comparing two integers.
package intern

import (
	"errors"
	"fmt"
	"hash/maphash"
	"math"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/chunks"
	"github.com/stubbedev/memory-go/internal/swiss"
	"github.com/stubbedev/memory-go/vector"
)

const textChunk = 64 << 10

// Symbol names an interned string in four bytes and may be stored off-heap. The
// zero Symbol is nil.
type Symbol uint32

// Table holds interned strings until Free. It is not safe for concurrent use.
type Table struct {
	alloc  memory.Allocator
	seed   maphash.Seed
	text   textStore
	names  vector.Inline[memory.View[byte]]
	table  swiss.Table[Symbol]
	rehash func(*Symbol) uint64
}

type textStore interface {
	add(text string) (memory.View[byte], error)
	sync() error
	free() error
}

// New returns an empty Table.
func New(a memory.Allocator) (*Table, error) {
	text, err := chunks.Make[byte](textChunk)
	if err != nil {
		return nil, err
	}
	return newTable(a, &chunkStore{alloc: a, chunks: text}), nil
}

func newTable(a memory.Allocator, text textStore) *Table {
	t := &Table{alloc: a, seed: maphash.MakeSeed(), text: text}
	t.rehash = func(s *Symbol) uint64 { return maphash.String(t.seed, t.Text(*s)) }
	return t
}

// Len returns the number of distinct strings.
func (t *Table) Len() int { return t.names.Len() }

// Text returns the string s names. The result reads off-heap memory and is valid
// until Free. It panics if s is nil or from another Table with more strings.
func (t *Table) Text(s Symbol) string {
	b := t.names.At(int(s) - 1).Elems()
	return unsafe.String(unsafe.SliceData(b), len(b))
}

func (t *Table) find(text string, h uint64) *Symbol {
	return t.table.Find(h, func(s *Symbol) bool { return t.Text(*s) == text })
}

// Lookup returns the Symbol of text, or reports false if it was never interned.
func (t *Table) Lookup(text string) (Symbol, bool) {
	if s := t.find(text, maphash.String(t.seed, text)); s != nil {
		return *s, true
	}
	return 0, false
}

// Intern returns the Symbol of text, storing a copy the first time it is seen.
func (t *Table) Intern(text string) (Symbol, error) {
	h := maphash.String(t.seed, text)
	if s := t.find(text, h); s != nil {
		return *s, nil
	}
	if err := t.reserve(); err != nil {
		return 0, err
	}
	view, err := t.text.add(text)
	if err != nil {
		return 0, err
	}
	return t.name(view, h)
}

func (t *Table) reserve() error {
	n := t.names.Len()
	if int64(n) >= math.MaxUint32-1 {
		return fmt.Errorf("intern: %d strings: %w", n, memory.ErrTooLarge)
	}
	return errors.Join(t.names.Reserve(t.alloc, n+1), t.table.Reserve(t.alloc, n+1, t.rehash))
}

func (t *Table) name(view memory.View[byte], h uint64) (Symbol, error) {
	if err := t.names.Push(t.alloc, view); err != nil {
		return 0, err
	}
	slot, err := t.table.Insert(t.alloc, h, t.rehash)
	if err != nil {
		t.names.Truncate(t.names.Len() - 1)
		return 0, err
	}
	sym := Symbol(t.names.Len()) //nolint:gosec // reserve bounds the count
	*slot = sym
	return sym, nil
}

// Sync writes the strings of a Table from Open through to stable storage,
// returning once they are durable. It does nothing for a Table from New.
func (t *Table) Sync() error { return t.text.sync() }

// Free releases every string, and closes the file of a Table from Open. t must
// not be used afterwards.
func (t *Table) Free() error {
	return errors.Join(t.table.Free(t.alloc), t.names.Free(t.alloc), t.text.free())
}

type chunkStore struct {
	alloc  memory.Allocator
	chunks chunks.Chunks[byte]
}

func (s *chunkStore) add(text string) (memory.View[byte], error) {
	view, err := s.chunks.TakeView(s.alloc, len(text))
	if err != nil {
		return memory.View[byte]{}, err
	}
	copy(view.Elems(), text)
	return view, nil
}

func (*chunkStore) sync() error   { return nil }
func (s *chunkStore) free() error { return s.chunks.Free(s.alloc) }

// Const is the read-only side of a string table, which Table and Frozen
// satisfy.
type Const interface {
	Len() int
	Text(s Symbol) string
	Lookup(text string) (Symbol, bool)
}
