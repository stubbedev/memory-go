package btree

import (
	"errors"
	"fmt"
	"iter"
	"slices"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/frozen"
	"github.com/stubbedev/memory-go/vector"
)

const frozenKind = "btree.Frozen"

// ErrDuplicateKey reports a key given twice to Freeze.
var ErrDuplicateKey = frozen.ErrDuplicateKey

// Frozen is an immutable ordered map built once by Freeze and stored in a
// memory.Image as two sorted sections, the keys and the values. WriteFile saves
// it, and OpenFrozen maps it back read-only without rebuilding. Lookups are a
// binary search over the keys. Keys and values must be plain data. Reading it
// from several goroutines at once is safe.
type Frozen[K, V any] struct {
	image  *memory.Image
	cmp    func(a, b K) int
	keys   memory.ConstView[K]
	values memory.ConstView[V]
}

type pair[K, V any] struct {
	key   K
	value V
}

// Freeze builds a Frozen from entries, in any order, sorted by cmp, in memory
// from a. A key given twice returns ErrDuplicateKey.
func Freeze[K, V any](a memory.Allocator, entries iter.Seq2[K, V], cmp func(a, b K) int) (*Frozen[K, V], error) {
	var pairs vector.Inline[pair[K, V]]
	img, err := freezeEntries(a, &pairs, entries, cmp)
	if err := errors.Join(err, pairs.Free(a)); err != nil {
		return nil, errors.Join(err, frozen.Close(img))
	}
	return openFrozen[K, V](img, cmp)
}

func freezeEntries[K, V any](a memory.Allocator, pairs *vector.Inline[pair[K, V]], entries iter.Seq2[K, V], cmp func(a, b K) int) (*memory.Image, error) {
	for k, v := range entries {
		if err := pairs.Push(a, pair[K, V]{key: k, value: v}); err != nil {
			return nil, err
		}
	}
	sorted := pairs.Slice()
	slices.SortFunc(sorted, func(x, y pair[K, V]) int { return cmp(x.key, y.key) })
	for i := 1; i < len(sorted); i++ {
		if cmp(sorted[i-1].key, sorted[i].key) == 0 {
			return nil, fmt.Errorf("btree: key %v: %w", sorted[i].key, ErrDuplicateKey)
		}
	}
	return frozen.Build(a, frozenKind, func(b *memory.ImageBuilder) error {
		keys, err := memory.MakeSection[K](b, len(sorted))
		if err != nil {
			return err
		}
		values, err := memory.MakeSection[V](b, len(sorted))
		if err != nil {
			return err
		}
		for i, p := range sorted {
			keys[i], values[i] = p.key, p.value
		}
		return nil
	})
}

// OpenFrozen maps the file WriteFile wrote at path read-only. cmp must order
// keys as the cmp given to Freeze did. A file of another kind or for other key
// or value types returns memory.ErrImageMismatch.
func OpenFrozen[K, V any](path string, cmp func(a, b K) int) (*Frozen[K, V], error) {
	img, err := memory.OpenImage(path, frozenKind)
	if err != nil {
		return nil, err
	}
	return openFrozen[K, V](img, cmp)
}

func openFrozen[K, V any](img *memory.Image, cmp func(a, b K) int) (*Frozen[K, V], error) {
	keys, err := memory.Section[K](img, 0)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	values, err := memory.Section[V](img, 1)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	if keys.Len() != values.Len() {
		return nil, errors.Join(fmt.Errorf("btree: %d keys and %d values: %w", keys.Len(), values.Len(), memory.ErrImageMismatch), img.Close())
	}
	return &Frozen[K, V]{image: img, cmp: cmp, keys: keys, values: values}, nil
}

// WriteFile writes f to path atomically; see memory.Image.WriteFile.
func (f *Frozen[K, V]) WriteFile(path string) error { return f.image.WriteFile(path) }

// Close releases f's memory or mapping. f must not be used afterwards.
func (f *Frozen[K, V]) Close() error { return f.image.Close() }

// Len returns the number of entries.
func (f *Frozen[K, V]) Len() int { return f.keys.Len() }

func (f *Frozen[K, V]) lowerBound(key K) int {
	lo, hi := 0, f.keys.Len()
	for lo < hi {
		mid := int(uint(lo+hi) >> 1)
		if f.cmp(f.keys.At(mid), key) < 0 {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	return lo
}

// Get returns the value for key, or reports false if key is absent.
func (f *Frozen[K, V]) Get(key K) (V, bool) {
	if i := f.lowerBound(key); i < f.keys.Len() && f.cmp(f.keys.At(i), key) == 0 {
		return f.values.At(i), true
	}
	var zero V
	return zero, false
}

func (f *Frozen[K, V]) at(i int) (K, V, bool) {
	if f.keys.Len() == 0 {
		var (
			zeroK K
			zeroV V
		)
		return zeroK, zeroV, false
	}
	return f.keys.At(i), f.values.At(i), true
}

// Min returns the smallest key and its value, or reports false if f is empty.
func (f *Frozen[K, V]) Min() (K, V, bool) { return f.at(0) }

// Max returns the largest key and its value, or reports false if f is empty.
func (f *Frozen[K, V]) Max() (K, V, bool) { return f.at(f.keys.Len() - 1) }

func (f *Frozen[K, V]) span(from, to int) iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for i := from; i < to; i++ {
			if !yield(f.keys.At(i), f.values.At(i)) {
				return
			}
		}
	}
}

// All yields every key and value in ascending order of keys.
func (f *Frozen[K, V]) All() iter.Seq2[K, V] { return f.span(0, f.keys.Len()) }

// From yields every key not less than from, and its value, in ascending order.
func (f *Frozen[K, V]) From(from K) iter.Seq2[K, V] { return f.span(f.lowerBound(from), f.keys.Len()) }

// Range yields every key in [from, to), and its value, in ascending order.
func (f *Frozen[K, V]) Range(from, to K) iter.Seq2[K, V] {
	return f.span(f.lowerBound(from), max(f.lowerBound(from), f.lowerBound(to)))
}

// Backward yields every key and value in descending order of keys.
func (f *Frozen[K, V]) Backward() iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for i := f.keys.Len() - 1; i >= 0; i-- {
			if !yield(f.keys.At(i), f.values.At(i)) {
				return
			}
		}
	}
}

// Keys yields every key in ascending order.
func (f *Frozen[K, V]) Keys() iter.Seq[K] { return f.keys.Values() }

// Values yields every value in ascending order of keys.
func (f *Frozen[K, V]) Values() iter.Seq[V] { return f.values.Values() }
