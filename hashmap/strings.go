package hashmap

import (
	"errors"
	"hash/maphash"
	"iter"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/seq"
	"github.com/stubbedev/memory-go/internal/swiss"
)

type stringSlot[V any] struct {
	key   memory.String
	value V
}

// Strings is a hash map from text to V with both keys and values off-heap, so
// it costs the garbage collector nothing however many entries it holds, unlike
// a map[string]V. Lookups do not allocate. It is not safe for concurrent use.
// Iteration order is unspecified. Pointers into it are valid until the next
// call that may grow or shrink it.
type Strings[V any] struct {
	alloc memory.Allocator
	text  InlineStrings[V]
}

// NewStrings returns an empty Strings with room for capacity entries.
func NewStrings[V any](a memory.Allocator, capacity int) (*Strings[V], error) {
	m := &Strings[V]{alloc: a}
	if err := m.text.Reserve(a, capacity); err != nil {
		return nil, err
	}
	return m, nil
}

// Len returns the number of entries.
func (m *Strings[V]) Len() int { return m.text.Len() }

// Get returns the value for key, or reports false if key is absent.
func (m *Strings[V]) Get(key string) (V, bool) { return m.text.Get(key) }

// Contains reports whether key is present.
func (m *Strings[V]) Contains(key string) bool { return m.text.Contains(key) }

// GetBytes is Get for a key held as bytes, without converting it to a string.
func (m *Strings[V]) GetBytes(key []byte) (V, bool) { return m.text.GetBytes(key) }

// Ptr returns a pointer to the value for key, or reports false if key is
// absent.
func (m *Strings[V]) Ptr(key string) (*V, bool) { return m.text.Ptr(key) }

// Set stores value under key, copying key off-heap if it is new.
func (m *Strings[V]) Set(key string, value V) error { return m.text.Set(m.alloc, key, value) }

// Delete removes key and reports whether it was present, or returns an error if
// releasing the key failed.
func (m *Strings[V]) Delete(key string) (bool, error) { return m.text.Delete(m.alloc, key) }

// Clip shrinks the table to the smallest size that holds the current entries.
func (m *Strings[V]) Clip() error { return m.text.Clip(m.alloc) }

// All yields every key and value. The keys read off-heap memory and are valid
// until deleted; clone them with strings.Clone to keep them longer. Updating
// the value of an existing key during the loop is allowed; adding or deleting
// keys, or Clip, panics.
func (m *Strings[V]) All() iter.Seq2[string, V] { return m.text.All() }

// Keys yields every key, under the same rules as All.
func (m *Strings[V]) Keys() iter.Seq[string] { return seq.Keys(m.All()) }

// Values yields every value, under the same rules as All.
func (m *Strings[V]) Values() iter.Seq[V] { return seq.Values(m.All()) }

// Clear removes every entry, releasing the keys and keeping the table's memory.
func (m *Strings[V]) Clear() error { return m.text.Clear(m.alloc) }

// Free releases the keys and entries. m must not be used afterwards.
func (m *Strings[V]) Free() error { return m.text.Free(m.alloc) }

// InlineStrings is a Strings that holds no Go pointers, so it may be stored
// off-heap, under the same rules as Inline: calls that may allocate or free take
// the allocator, which must be the same on every call, and the zero
// InlineStrings is empty and ready for use. Lookups do not allocate.
type InlineStrings[V any] struct {
	table swiss.Table[stringSlot[V]]
	seed  maphash.Seed
}

func (m *InlineStrings[V]) rehash() func(*stringSlot[V]) uint64 {
	if m.seed == (maphash.Seed{}) {
		m.seed = maphash.MakeSeed()
	}
	seed := m.seed
	return func(s *stringSlot[V]) uint64 { return maphash.String(seed, s.key.String()) }
}

func (m *InlineStrings[V]) find(key string) *stringSlot[V] {
	if m.table.Len() == 0 {
		return nil
	}
	return m.table.Find(maphash.String(m.seed, key), func(s *stringSlot[V]) bool { return s.key.String() == key })
}

// Len returns the number of entries.
func (m *InlineStrings[V]) Len() int { return m.table.Len() }

// Get returns the value for key, or reports false if key is absent.
func (m *InlineStrings[V]) Get(key string) (V, bool) {
	if s := m.find(key); s != nil {
		return s.value, true
	}
	var zero V
	return zero, false
}

// Contains reports whether key is present.
func (m *InlineStrings[V]) Contains(key string) bool { return m.find(key) != nil }

// GetBytes is Get for a key held as bytes, without converting it to a string.
func (m *InlineStrings[V]) GetBytes(key []byte) (V, bool) {
	return m.Get(unsafe.String(unsafe.SliceData(key), len(key)))
}

// Ptr returns a pointer to the value for key, or reports false if key is
// absent.
func (m *InlineStrings[V]) Ptr(key string) (*V, bool) {
	s := m.find(key)
	if s == nil {
		return nil, false
	}
	return &s.value, true
}

// Reserve grows m, if needed, to hold capacity entries without growing again.
func (m *InlineStrings[V]) Reserve(a memory.Allocator, capacity int) error {
	return m.table.Reserve(a, capacity, m.rehash())
}

// Set stores value under key, copying key off-heap if it is new.
func (m *InlineStrings[V]) Set(a memory.Allocator, key string, value V) error {
	if s := m.find(key); s != nil {
		s.value = value
		return nil
	}
	rehash := m.rehash()
	copied, err := memory.NewString(a, key)
	if err != nil {
		return err
	}
	s, err := m.table.Insert(a, maphash.String(m.seed, key), rehash)
	if err != nil {
		return errors.Join(err, memory.FreeString(a, copied))
	}
	*s = stringSlot[V]{key: copied, value: value}
	return nil
}

// Delete removes key and reports whether it was present, or returns an error if
// releasing the key failed.
func (m *InlineStrings[V]) Delete(a memory.Allocator, key string) (bool, error) {
	if m.table.Len() == 0 {
		return false, nil
	}
	removed, ok := m.table.Remove(maphash.String(m.seed, key), func(s *stringSlot[V]) bool { return s.key.String() == key })
	if !ok {
		return false, nil
	}
	return true, memory.FreeString(a, removed.key)
}

// Clip shrinks the table to the smallest size that holds the current entries,
// and releases its memory when m is empty.
func (m *InlineStrings[V]) Clip(a memory.Allocator) error { return m.table.Clip(a, m.rehash()) }

// All yields every key and value, under the rules of Strings.All.
func (m *InlineStrings[V]) All() iter.Seq2[string, V] {
	return func(yield func(string, V) bool) {
		m.table.All("hashmap", func(s *stringSlot[V]) bool { return yield(s.key.String(), s.value) })
	}
}

// Keys yields every key, under the same rules as All.
func (m *InlineStrings[V]) Keys() iter.Seq[string] { return seq.Keys(m.All()) }

// Values yields every value, under the same rules as All.
func (m *InlineStrings[V]) Values() iter.Seq[V] { return seq.Values(m.All()) }

// Clear removes every entry, releasing the keys and keeping the table's memory.
func (m *InlineStrings[V]) Clear(a memory.Allocator) error {
	err := m.freeKeys(a)
	m.table.Clear()
	return err
}

func (m *InlineStrings[V]) freeKeys(a memory.Allocator) error {
	var errs []error
	m.table.All("hashmap", func(s *stringSlot[V]) bool {
		errs = append(errs, memory.FreeString(a, s.key))
		return true
	})
	return errors.Join(errs...)
}

// Free releases the keys and entries, leaving m empty and ready for reuse.
func (m *InlineStrings[V]) Free(a memory.Allocator) error {
	return errors.Join(m.freeKeys(a), m.table.Free(a))
}

// ConstStrings is the read-only side of a map keyed by text, which Strings,
// InlineStrings and FrozenStrings satisfy.
type ConstStrings[V any] interface {
	Len() int
	Get(key string) (V, bool)
	GetBytes(key []byte) (V, bool)
	Contains(key string) bool
	All() iter.Seq2[string, V]
	Keys() iter.Seq[string]
	Values() iter.Seq[V]
}
