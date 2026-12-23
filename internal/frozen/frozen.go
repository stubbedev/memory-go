// Package frozen lays out the immutable hash indexes behind the module's frozen
// containers: n keys in n buckets, chosen by a hash that is the same in every
// process and on every platform, so an index written to a file works wherever it
// is mapped. A bucket holds at most maxBucket keys, so a lookup compares a
// bounded number of them.
package frozen

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"math/bits"
	"reflect"
	"slices"

	memory "github.com/stubbedev/memory-go"
)

const (
	maxBucket = 32
	seedTries = 64
	k0        = 0xa0761d6478bd642f
	k1        = 0xe7037ed1a0b428db
	k2        = 0x8ebc6af09c88c6e3
)

var (
	// ErrDuplicateKey reports a key given twice to a frozen container.
	ErrDuplicateKey = errors.New("duplicate key")
	// ErrKeyLayout reports a key type whose equal values may differ in their
	// bytes, such as one holding floats or padding, which a frozen hash index
	// cannot hash.
	ErrKeyLayout = errors.New("key type is not compared by its bytes")
	// ErrCollisions reports keys that no tried seed spreads into buckets of at
	// most maxBucket keys.
	ErrCollisions = errors.New("keys collide under every seed")
)

func mix(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return hi ^ lo
}

// Hash returns a 64-bit hash of b under seed that depends only on the bytes.
func Hash(seed uint64, b []byte) uint64 {
	h := seed ^ k0 ^ uint64(len(b))*k1
	for len(b) >= 8 {
		h = mix(h^binary.LittleEndian.Uint64(b), k1)
		b = b[8:]
	}
	if len(b) > 0 {
		var tail [8]byte
		copy(tail[:], b)
		h = mix(h^binary.LittleEndian.Uint64(tail[:]), k2)
	}
	return mix(h, k0)
}

func bucketOf(h uint64, n int) int {
	hi, _ := bits.Mul64(h, uint64(n))
	return int(hi)
}

// Meta is the first section of every frozen container: the seed its index was
// built with.
type Meta struct{ Seed uint64 }

// Index finds the bucket a key belongs to.
type Index struct {
	seed    uint64
	offsets memory.ConstView[uint32]
}

func newIndex(meta memory.ConstView[Meta], offsets memory.ConstView[uint32]) (Index, error) {
	if meta.Len() != 1 || offsets.Len() == 0 {
		return Index{}, fmt.Errorf("frozen: %d metadata entries and %d offsets: %w", meta.Len(), offsets.Len(), memory.ErrImageMismatch)
	}
	if last := offsets.At(offsets.Len() - 1); int(last) != offsets.Len()-1 {
		return Index{}, fmt.Errorf("frozen: last offset %d, want %d: %w", last, offsets.Len()-1, memory.ErrImageMismatch)
	}
	return Index{seed: meta.At(0).Seed, offsets: offsets}, nil
}

// Len returns the number of keys indexed.
func (ix Index) Len() int { return ix.offsets.Len() - 1 }

// Bucket returns the positions [from, to) of the keys that may equal key.
func (ix Index) Bucket(key []byte) (from, to int) {
	n := ix.Len()
	if n == 0 {
		return 0, 0
	}
	b := bucketOf(Hash(ix.seed, key), n)
	return int(ix.offsets.At(b)), int(ix.offsets.At(b + 1))
}

// MakeIndex adds the two sections of an Index over n keys to b, key(i) giving
// the bytes of key i, and returns which key goes to each position, in memory from
// a that the caller frees. See Plan.
func MakeIndex(a memory.Allocator, b *memory.ImageBuilder, n int, key func(int) []byte) (memory.Slice[uint32], error) {
	meta, err := memory.MakeSection[Meta](b, 1)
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
	if err := Plan(a, n, key, meta, offsets, order.Elems()); err != nil {
		return memory.Slice[uint32]{}, errors.Join(err, memory.FreeSlice(a, order))
	}
	return order, nil
}

// OpenIndex returns the Index MakeIndex stored as the first two sections of img.
func OpenIndex(img *memory.Image) (Index, error) {
	meta, err := memory.Section[Meta](img, 0)
	if err != nil {
		return Index{}, err
	}
	offsets, err := memory.Section[uint32](img, 1)
	if err != nil {
		return Index{}, err
	}
	return newIndex(meta, offsets)
}

// Plan places n keys, key(i) giving the bytes of key i, into the buckets of an
// Index. It fills meta, which must hold one entry, and offsets, which must hold
// n+1, and stores in order which key goes to each position. Within a bucket keys
// are sorted by their bytes, so the layout depends only on the set of keys. Equal
// keys return ErrDuplicateKey.
func Plan(a memory.Allocator, n int, key func(i int) []byte, meta []Meta, offsets, order []uint32) error {
	if int64(n) > math.MaxUint32-1 {
		return fmt.Errorf("frozen: %d keys: %w", n, memory.ErrTooLarge)
	}
	buckets, err := memory.MakeSliceUninit[uint32](a, n)
	if err != nil {
		return err
	}
	err = trySeeds(n, key, buckets.Elems(), meta, offsets, order)
	return errors.Join(err, memory.FreeSlice(a, buckets))
}

func trySeeds(n int, key func(int) []byte, buckets []uint32, meta []Meta, offsets, order []uint32) error {
	for seed := range uint64(seedTries) {
		fits, err := place(n, seed, key, buckets, offsets, order)
		if err != nil {
			return err
		}
		if fits {
			meta[0] = Meta{Seed: seed}
			return nil
		}
	}
	return fmt.Errorf("frozen: %d keys over %d seeds: %w", n, seedTries, ErrCollisions)
}

func place(n int, seed uint64, key func(int) []byte, buckets, offsets, order []uint32) (bool, error) {
	clear(offsets)
	for i := range n {
		b := bucketOf(Hash(seed, key(i)), n)
		buckets[i] = uint32(b)
		offsets[b]++
	}
	for b := 1; b <= n; b++ {
		offsets[b] += offsets[b-1]
	}
	for i := n - 1; i >= 0; i-- {
		b := buckets[i]
		offsets[b]--
		order[offsets[b]] = uint32(i)
	}
	fits := true
	for b := range n {
		run := order[offsets[b]:offsets[b+1]]
		slices.SortFunc(run, func(x, y uint32) int { return bytes.Compare(key(int(x)), key(int(y))) })
		for j := 1; j < len(run); j++ {
			if bytes.Equal(key(int(run[j-1])), key(int(run[j]))) {
				return false, fmt.Errorf("frozen: key %x: %w", key(int(run[j])), ErrDuplicateKey)
			}
		}
		fits = fits && len(run) <= maxBucket
	}
	return fits, nil
}

// CheckKey returns an error wrapping ErrKeyLayout unless every pair of equal
// values of t has equal bytes: t holds only booleans and integers, in arrays and
// structs without padding.
func CheckKey(t reflect.Type) error {
	if where, loose := findLoose(t, ""); loose {
		return fmt.Errorf("frozen: key type %s%s: %w", t, where, ErrKeyLayout)
	}
	return nil
}

func findLoose(t reflect.Type, path string) (string, bool) {
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return "", false
	case reflect.Array:
		return findLoose(t.Elem(), path+"[i]")
	case reflect.Struct:
		var end uintptr
		for f := range t.Fields() {
			if f.Offset != end {
				return ": padding before " + path + "." + f.Name, true
			}
			if where, loose := findLoose(f.Type, path+"."+f.Name); loose {
				return where, true
			}
			end = f.Offset + f.Type.Size()
		}
		if end != t.Size() {
			return ": padding at the end of " + cmp.Or(path, t.String()), true
		}
		return "", false
	}
	if path == "" {
		return "", true
	}
	return ": " + path + " is " + t.String(), true
}

// Build returns an Image of the given kind whose sections fill adds, freeing
// them if fill fails.
func Build(a memory.Allocator, kind string, fill func(*memory.ImageBuilder) error) (*memory.Image, error) {
	b, err := memory.NewImageBuilder(a, kind)
	if err != nil {
		return nil, err
	}
	if err := fill(b); err != nil {
		return nil, errors.Join(err, b.Free())
	}
	return b.Build(), nil
}

// Close closes img, which is nil when building it failed.
func Close(img *memory.Image) error {
	if img == nil {
		return nil
	}
	return img.Close()
}
