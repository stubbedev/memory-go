package hashmap

import (
	"errors"
	"iter"
	"reflect"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/frozen"
	"github.com/stubbedev/memory-go/internal/seq"
	"github.com/stubbedev/memory-go/vector"
)

const (
	frozenKind        = "hashmap.Frozen"
	frozenStringsKind = "hashmap.FrozenStrings"
)

var (
	// ErrDuplicateKey reports a key given twice to Freeze or FreezeStrings.
	ErrDuplicateKey = frozen.ErrDuplicateKey
	// ErrKeyLayout reports a key type Frozen cannot hash: one whose equal values
	// may differ in their bytes, because it holds floats or padding.
	ErrKeyLayout = frozen.ErrKeyLayout
)

// Frozen is an immutable map built once by Freeze and stored in a
// memory.Image: a hash index, the keys and the values, each one contiguous
// section. WriteFile saves it, and OpenFrozen maps it back read-only without
// rebuilding, so a large lookup table loads in the time it takes to map a file
// and is shared by every process that maps it. Its hash is the same in every
// process, so keys must be compared by their bytes: integers, booleans, and
// arrays and structs of them without padding. Values must be plain data.
// Reading it from several goroutines at once is safe.
type Frozen[K comparable, V any] struct {
	image  *memory.Image
	index  frozen.Index
	keys   memory.ConstView[K]
	values memory.ConstView[V]
}

func keyBytes[K any](key *K) []byte {
	return unsafe.Slice((*byte)(unsafe.Pointer(key)), unsafe.Sizeof(*key))
}

// Freeze builds a Frozen from entries in memory from a. A key given twice
// returns ErrDuplicateKey, and a key type that is not compared by its bytes
// ErrKeyLayout. The layout depends only on the entries, not on their order.
func Freeze[K comparable, V any](a memory.Allocator, entries iter.Seq2[K, V]) (*Frozen[K, V], error) {
	if err := frozen.CheckKey(reflect.TypeFor[K]()); err != nil {
		return nil, err
	}
	var keys vector.Inline[K]
	var values vector.Inline[V]
	img, err := freezeEntries(a, &keys, &values, entries)
	if err := errors.Join(err, keys.Free(a), values.Free(a)); err != nil {
		return nil, errors.Join(err, frozen.Close(img))
	}
	return openFrozen[K, V](img)
}

func freezeEntries[K comparable, V any](a memory.Allocator, keys *vector.Inline[K], values *vector.Inline[V], entries iter.Seq2[K, V]) (*memory.Image, error) {
	for k, v := range entries {
		if err := errors.Join(keys.Push(a, k), values.Push(a, v)); err != nil {
			return nil, err
		}
	}
	return frozen.Build(a, frozenKind, func(b *memory.ImageBuilder) error {
		return buildFrozen(a, b, keys.Slice(), values.Slice())
	})
}

func buildFrozen[K comparable, V any](a memory.Allocator, b *memory.ImageBuilder, keys []K, values []V) error {
	n := len(keys)
	order, err := plan(a, b, n, func(i int) []byte { return keyBytes(&keys[i]) })
	if err != nil {
		return err
	}
	err = placeFrozen(b, keys, values, order.Elems())
	return errors.Join(err, memory.FreeSlice(a, order))
}

func placeFrozen[K comparable, V any](b *memory.ImageBuilder, keys []K, values []V, order []uint32) error {
	n := len(keys)
	outKeys, err := memory.MakeSection[K](b, n)
	if err != nil {
		return err
	}
	outValues, err := memory.MakeSection[V](b, n)
	if err != nil {
		return err
	}
	for at, i := range order {
		outKeys[at], outValues[at] = keys[i], values[i]
	}
	return nil
}

func plan(a memory.Allocator, b *memory.ImageBuilder, n int, key func(int) []byte) (memory.Slice[uint32], error) {
	meta, err := memory.MakeSection[frozen.Meta](b, 1)
	if err != nil {
		return memory.Slice[uint32]{}, err
	}
	offsets, err := memory.MakeSection[uint32](b, n+1)
	if err != nil {
		return memory.Slice[uint32]{}, err
	}
	order, err := memory.MakeSliceUninit[uint32](a, n)
	if err != nil {
		return memory.Slice[uint32]{}, err
	}
	if err := frozen.Plan(a, n, key, meta, offsets, order.Elems()); err != nil {
		return memory.Slice[uint32]{}, errors.Join(err, memory.FreeSlice(a, order))
	}
	return order, nil
}

func indexOf(img *memory.Image) (frozen.Index, error) {
	meta, err := memory.Section[frozen.Meta](img, 0)
	if err != nil {
		return frozen.Index{}, err
	}
	offsets, err := memory.Section[uint32](img, 1)
	if err != nil {
		return frozen.Index{}, err
	}
	return frozen.NewIndex(meta, offsets)
}

// OpenFrozen maps the file WriteFile wrote at path read-only. A file of
// another kind or for other key or value types returns memory.ErrImageMismatch.
func OpenFrozen[K comparable, V any](path string) (*Frozen[K, V], error) {
	if err := frozen.CheckKey(reflect.TypeFor[K]()); err != nil {
		return nil, err
	}
	img, err := memory.OpenImage(path, frozenKind)
	if err != nil {
		return nil, err
	}
	return openFrozen[K, V](img)
}

func openFrozen[K comparable, V any](img *memory.Image) (*Frozen[K, V], error) {
	index, err := indexOf(img)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	keys, err := memory.Section[K](img, 2)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	values, err := memory.Section[V](img, 3)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	if keys.Len() != index.Len() || values.Len() != index.Len() {
		return nil, errors.Join(memory.ErrImageMismatch, img.Close())
	}
	return &Frozen[K, V]{image: img, index: index, keys: keys, values: values}, nil
}

// WriteFile writes f to path atomically; see memory.Image.WriteFile.
func (f *Frozen[K, V]) WriteFile(path string) error { return f.image.WriteFile(path) }

// Close releases f's memory or mapping. f must not be used afterwards.
func (f *Frozen[K, V]) Close() error { return f.image.Close() }

// Len returns the number of entries.
func (f *Frozen[K, V]) Len() int { return f.keys.Len() }

func (f *Frozen[K, V]) find(key K) int {
	from, to := f.index.Bucket(keyBytes(&key))
	for i := from; i < to; i++ {
		if f.keys.At(i) == key {
			return i
		}
	}
	return -1
}

// Get returns the value for key, or reports false if key is absent.
func (f *Frozen[K, V]) Get(key K) (V, bool) {
	if i := f.find(key); i >= 0 {
		return f.values.At(i), true
	}
	var zero V
	return zero, false
}

// Contains reports whether key is present.
func (f *Frozen[K, V]) Contains(key K) bool { return f.find(key) >= 0 }

// All yields every key and value.
func (f *Frozen[K, V]) All() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for i, k := range f.keys.All() {
			if !yield(k, f.values.At(i)) {
				return
			}
		}
	}
}

// Keys yields every key.
func (f *Frozen[K, V]) Keys() iter.Seq[K] { return f.keys.Values() }

// Values yields every value.
func (f *Frozen[K, V]) Values() iter.Seq[V] { return f.values.Values() }

// FrozenStrings is a Frozen keyed by text: the hash index, the keys' text and
// the values in one memory.Image. Lookups do not allocate.
type FrozenStrings[V any] struct {
	image  *memory.Image
	index  frozen.Index
	keys   frozen.Text
	values memory.ConstView[V]
}

// FreezeStrings builds a FrozenStrings from entries in memory from a. A key
// given twice returns ErrDuplicateKey. The layout depends only on the entries,
// not on their order.
func FreezeStrings[V any](a memory.Allocator, entries iter.Seq2[string, V]) (*FrozenStrings[V], error) {
	var keys frozen.Strings
	var values vector.Inline[V]
	img, err := freezeStringEntries(a, &keys, &values, entries)
	if err := errors.Join(err, keys.Free(a), values.Free(a)); err != nil {
		return nil, errors.Join(err, frozen.Close(img))
	}
	return openFrozenStrings[V](img)
}

func freezeStringEntries[V any](a memory.Allocator, keys *frozen.Strings, values *vector.Inline[V], entries iter.Seq2[string, V]) (*memory.Image, error) {
	for k, v := range entries {
		if err := errors.Join(keys.Add(a, k), values.Push(a, v)); err != nil {
			return nil, err
		}
	}
	return frozen.Build(a, frozenStringsKind, func(b *memory.ImageBuilder) error {
		return buildFrozenStrings(a, b, keys, values.Slice())
	})
}

func buildFrozenStrings[V any](a memory.Allocator, b *memory.ImageBuilder, keys *frozen.Strings, values []V) error {
	n := keys.Len()
	order, err := plan(a, b, n, keys.Bytes)
	if err != nil {
		return err
	}
	err = placeFrozenStrings(b, keys, values, order.Elems())
	return errors.Join(err, memory.FreeSlice(a, order))
}

func placeFrozenStrings[V any](b *memory.ImageBuilder, keys *frozen.Strings, values []V, at []uint32) error {
	n := len(at)
	if err := frozen.MakeText(b, n, func(i int) string { return keys.At(int(at[i])) }); err != nil {
		return err
	}
	outValues, err := memory.MakeSection[V](b, n)
	if err != nil {
		return err
	}
	for j, i := range at {
		outValues[j] = values[i]
	}
	return nil
}

// OpenFrozenStrings maps the file WriteFile wrote at path read-only. A file of
// another kind or for another value type returns memory.ErrImageMismatch.
func OpenFrozenStrings[V any](path string) (*FrozenStrings[V], error) {
	img, err := memory.OpenImage(path, frozenStringsKind)
	if err != nil {
		return nil, err
	}
	return openFrozenStrings[V](img)
}

func openFrozenStrings[V any](img *memory.Image) (*FrozenStrings[V], error) {
	index, err := indexOf(img)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	keys, err := frozen.NewText(img, 2)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	values, err := memory.Section[V](img, 4)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	if keys.Len() != index.Len() || values.Len() != index.Len() {
		return nil, errors.Join(memory.ErrImageMismatch, img.Close())
	}
	return &FrozenStrings[V]{image: img, index: index, keys: keys, values: values}, nil
}

// WriteFile writes f to path atomically; see memory.Image.WriteFile.
func (f *FrozenStrings[V]) WriteFile(path string) error { return f.image.WriteFile(path) }

// Close releases f's memory or mapping. f must not be used afterwards.
func (f *FrozenStrings[V]) Close() error { return f.image.Close() }

// Len returns the number of entries.
func (f *FrozenStrings[V]) Len() int { return f.keys.Len() }

func (f *FrozenStrings[V]) find(key string) int {
	from, to := f.index.Bucket(unsafe.Slice(unsafe.StringData(key), len(key)))
	for i := from; i < to; i++ {
		if f.keys.At(i) == key {
			return i
		}
	}
	return -1
}

// Get returns the value for key, or reports false if key is absent.
func (f *FrozenStrings[V]) Get(key string) (V, bool) {
	if i := f.find(key); i >= 0 {
		return f.values.At(i), true
	}
	var zero V
	return zero, false
}

// GetBytes is Get for a key held as bytes, without converting it to a string.
func (f *FrozenStrings[V]) GetBytes(key []byte) (V, bool) {
	return f.Get(unsafe.String(unsafe.SliceData(key), len(key)))
}

// Contains reports whether key is present.
func (f *FrozenStrings[V]) Contains(key string) bool { return f.find(key) >= 0 }

// All yields every key and value. The keys read f's memory and are valid until
// Close.
func (f *FrozenStrings[V]) All() iter.Seq2[string, V] {
	return func(yield func(string, V) bool) {
		for i, v := range f.values.All() {
			if !yield(f.keys.At(i), v) {
				return
			}
		}
	}
}

// Keys yields every key, under the same rules as All.
func (f *FrozenStrings[V]) Keys() iter.Seq[string] { return seq.Keys(f.All()) }

// Values yields every value.
func (f *FrozenStrings[V]) Values() iter.Seq[V] { return f.values.Values() }
