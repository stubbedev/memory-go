package hashmap

import (
	"hash/maphash"
	"iter"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/seq"
	"github.com/stubbedev/memory-go/internal/swiss"
)

// Inline is a Map that holds no Go pointers, so it may be stored off-heap: as a
// field of a value from memory.New, an element of a vector or the value of
// another map. Calls that may allocate or free take the allocator, which must be
// the same on every call. The zero Inline is empty, holds no memory and is ready
// for use. Keys hash with hash/maphash. An Inline is a handle: a copy refers to
// the same entries, and only one copy may be used afterwards. It is not safe for
// concurrent use. Iteration order is unspecified. Pointers into it are valid
// until the next call that may grow or shrink it.
type Inline[K comparable, V any] struct {
	table swiss.Table[entry[K, V]]
	seed  maphash.Seed
}

func (m *Inline[K, V]) hash(key K) uint64 { return maphash.Comparable(m.seed, key) }

func (m *Inline[K, V]) writer(a memory.Allocator) writer[K, V] {
	seed := seeded(&m.seed)
	return writer[K, V]{
		table:  &m.table,
		alloc:  a,
		rehash: func(e *entry[K, V]) uint64 { return maphash.Comparable(seed, e.Key) },
	}
}

func seeded(seed *maphash.Seed) maphash.Seed {
	if *seed == (maphash.Seed{}) {
		*seed = maphash.MakeSeed()
	}
	return *seed
}

// Len returns the number of entries.
func (m *Inline[K, V]) Len() int { return m.table.Len() }

// Get returns the value for key, or reports false if key is absent.
func (m *Inline[K, V]) Get(key K) (V, bool) {
	if m.table.Len() == 0 {
		var zero V
		return zero, false
	}
	return valueOf(swiss.FindKey(&m.table, m.hash(key), key))
}

// Contains reports whether key is present.
func (m *Inline[K, V]) Contains(key K) bool {
	_, ok := m.Ptr(key)
	return ok
}

// Ptr returns a pointer to the value for key, or reports false if key is
// absent.
func (m *Inline[K, V]) Ptr(key K) (*V, bool) {
	if m.table.Len() == 0 {
		return nil, false
	}
	return ptrOf(swiss.FindKey(&m.table, m.hash(key), key))
}

// Reserve grows m, if needed, to hold capacity entries without growing again.
func (m *Inline[K, V]) Reserve(a memory.Allocator, capacity int) error {
	w := m.writer(a)
	return m.table.Reserve(a, capacity, w.rehash)
}

// Set stores value under key.
func (m *Inline[K, V]) Set(a memory.Allocator, key K, value V) error {
	w := m.writer(a)
	return w.set(key, m.hash(key), value)
}

// GetOrSet returns the value for key and true if key is present. Otherwise it
// stores value and returns it and false, hashing key only once either way.
func (m *Inline[K, V]) GetOrSet(a memory.Allocator, key K, value V) (V, bool, error) {
	w := m.writer(a)
	return w.getOrSet(key, m.hash(key), value)
}

// Upsert stores f(old, true) under key if key is present, and f(zero, false)
// otherwise, hashing key only once. f must not modify m.
func (m *Inline[K, V]) Upsert(a memory.Allocator, key K, f func(old V, found bool) V) error {
	w := m.writer(a)
	return w.upsert(key, m.hash(key), f)
}

// Delete removes key and reports whether it was present.
func (m *Inline[K, V]) Delete(key K) bool {
	if m.table.Len() == 0 {
		return false
	}
	return remove(&m.table, key, m.hash(key))
}

// Clear removes every entry, keeping the memory for reuse.
func (m *Inline[K, V]) Clear() { m.table.Clear() }

// Clip shrinks the table to the smallest size that holds the current entries,
// and releases its memory when m is empty.
func (m *Inline[K, V]) Clip(a memory.Allocator) error {
	w := m.writer(a)
	return m.table.Clip(a, w.rehash)
}

// All yields every key and value. Updating the value of an existing key
// during the loop is allowed; adding or deleting keys, or Clip, panics.
func (m *Inline[K, V]) All() iter.Seq2[K, V] { return all(&m.table) }

// Keys yields every key.
func (m *Inline[K, V]) Keys() iter.Seq[K] { return seq.Keys(m.All()) }

// Values yields every value.
func (m *Inline[K, V]) Values() iter.Seq[V] { return seq.Values(m.All()) }

// Free releases the entries, leaving m empty and ready for reuse.
func (m *Inline[K, V]) Free(a memory.Allocator) error { return m.table.Free(a) }
