package hashmap_test

import (
	"bytes"
	"errors"
	"iter"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/hashmap"
	"github.com/stubbedev/memory-go/memtest"
)

func closeFrozen(t *testing.T, c interface{ Close() error }) {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

func frozenModel(n int) map[key]uint64 {
	model := make(map[key]uint64, n)
	for i := range n {
		model[key{A: uint16(i), B: [2]int8{int8(i >> 16), int8(i % 3)}}] = uint64(i) * 7
	}
	return model
}

func checkFrozen(t *testing.T, f hashmap.Const[key, uint64], model map[key]uint64) {
	t.Helper()
	if f.Len() != len(model) {
		t.Fatalf("Len = %d, want %d", f.Len(), len(model))
	}
	for k, want := range model {
		if got, ok := f.Get(k); !ok || got != want {
			t.Fatalf("Get(%v) = %d, %v; want %d", k, got, ok, want)
		}
	}
	for _, k := range []key{{A: 1, B: [2]int8{9, 9}}, {A: 65535, B: [2]int8{-1, -1}}} {
		if _, ok := f.Get(k); ok || f.Contains(k) {
			t.Fatalf("absent key %v found", k)
		}
	}
	if got := maps.Collect(f.All()); !maps.Equal(got, model) {
		t.Fatal("All differs from model")
	}
	if got := len(slices.Collect(f.Keys())); got != len(model) {
		t.Fatalf("Keys yielded %d, want %d", got, len(model))
	}
	if got := len(slices.Collect(f.Values())); got != len(model) {
		t.Fatalf("Values yielded %d, want %d", got, len(model))
	}
}

func TestFrozenMatchesModelInMemoryAndFromFile(t *testing.T) {
	t.Parallel()

	for _, n := range []int{0, 1, 13, 50_000} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			t.Parallel()

			a := memtest.Local(t)
			model := frozenModel(n)
			f, err := hashmap.Freeze(a, maps.All(model))
			if err != nil {
				t.Fatal(err)
			}
			checkFrozen(t, f, model)
			path := filepath.Join(t.TempDir(), "map")
			if err := f.WriteFile(path); err != nil {
				t.Fatal(err)
			}
			closeFrozen(t, f)
			mapped, err := hashmap.OpenFrozen[key, uint64](path)
			if err != nil {
				t.Fatal(err)
			}
			defer closeFrozen(t, mapped)
			checkFrozen(t, mapped, model)
		})
	}
}

func TestFreezeFromMap(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	m, err := hashmap.New[key, uint64](a, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Free()
	model := frozenModel(1000)
	for k, v := range model {
		if err := m.Set(k, v); err != nil {
			t.Fatal(err)
		}
	}
	f, err := hashmap.Freeze(a, m.All())
	if err != nil {
		t.Fatal(err)
	}
	defer closeFrozen(t, f)
	checkFrozen(t, f, model)
}

func sortedBy[K, V any](entries []struct {
	K K
	V V
},
) iter.Seq2[K, V] {
	return func(yield func(K, V) bool) {
		for _, e := range entries {
			if !yield(e.K, e.V) {
				return
			}
		}
	}
}

func TestFrozenFileDependsOnlyOnEntries(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	entries := make([]struct {
		K uint64
		V uint32
	}, 5000)
	for i := range entries {
		entries[i].K, entries[i].V = uint64(i)*2654435761, uint32(i)
	}
	dir := t.TempDir()
	var files [][]byte
	for i := range 2 {
		if i == 1 {
			slices.Reverse(entries)
		}
		f, err := hashmap.Freeze(a, sortedBy(entries))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, strconv.Itoa(i))
		if err := f.WriteFile(path); err != nil {
			t.Fatal(err)
		}
		closeFrozen(t, f)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, data)
	}
	if !bytes.Equal(files[0], files[1]) {
		t.Error("the same entries in another order wrote a different file")
	}
}

func TestFreezeRejects(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	twice := func(yield func(uint64, uint64) bool) {
		for _, k := range []uint64{1, 2, 3, 2} {
			if !yield(k, k) {
				return
			}
		}
	}
	if _, err := hashmap.Freeze(a, twice); !errors.Is(err, hashmap.ErrDuplicateKey) {
		t.Errorf("duplicate key: err = %v, want ErrDuplicateKey", err)
	}
	floats := func(yield func(float64, int) bool) { yield(1.5, 1) }
	if _, err := hashmap.Freeze(a, floats); !errors.Is(err, hashmap.ErrKeyLayout) {
		t.Errorf("float key: err = %v, want ErrKeyLayout", err)
	}
	handles := func(yield func(int, memory.String) bool) { yield(1, memory.String{}) }
	if _, err := hashmap.Freeze(a, handles); !errors.Is(err, memory.ErrHoldsPointers) {
		t.Errorf("handle value: err = %v, want ErrHoldsPointers", err)
	}
	strings := func(yield func(string, int) bool) {
		for _, k := range []string{"a", "b", "a"} {
			if !yield(k, 0) {
				return
			}
		}
	}
	if _, err := hashmap.FreezeStrings(a, strings); !errors.Is(err, hashmap.ErrDuplicateKey) {
		t.Errorf("duplicate string: err = %v, want ErrDuplicateKey", err)
	}
}

func TestOpenFrozenRejectsOtherTypes(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	f, err := hashmap.Freeze(a, maps.All(map[uint64]uint32{1: 1}))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "map")
	if err := f.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	closeFrozen(t, f)
	if _, err := hashmap.OpenFrozen[uint64, uint64](path); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("other value type: err = %v, want ErrImageMismatch", err)
	}
	if _, err := hashmap.OpenFrozen[uint32, uint32](path); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("other key type: err = %v, want ErrImageMismatch", err)
	}
	if _, err := hashmap.OpenFrozenStrings[uint32](path); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("as FrozenStrings: err = %v, want ErrImageMismatch", err)
	}
}

func TestFrozenStringsMatchesModel(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	model := map[string]uint64{"": 1}
	for i := range 20_000 {
		model["key-"+strconv.Itoa(i*31)] = uint64(i)
	}
	f, err := hashmap.FreezeStrings(a, maps.All(model))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "strings")
	if err := f.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	closeFrozen(t, f)
	mapped, err := hashmap.OpenFrozenStrings[uint64](path)
	if err != nil {
		t.Fatal(err)
	}
	defer closeFrozen(t, mapped)
	var c hashmap.ConstStrings[uint64] = mapped
	if c.Len() != len(model) {
		t.Fatalf("Len = %d, want %d", c.Len(), len(model))
	}
	for k, want := range model {
		if got, ok := c.Get(k); !ok || got != want {
			t.Fatalf("Get(%q) = %d, %v; want %d", k, got, ok, want)
		}
	}
	if got, ok := c.GetBytes([]byte("key-31")); !ok || got != 1 {
		t.Fatalf("GetBytes(key-31) = %d, %v", got, ok)
	}
	if c.Contains("key-1") || c.Contains("missing") {
		t.Fatal("absent key found")
	}
	if got := maps.Collect(c.All()); !maps.Equal(got, model) {
		t.Fatal("All differs from model")
	}
	if len(slices.Collect(c.Keys())) != len(model) || len(slices.Collect(c.Values())) != len(model) {
		t.Fatal("Keys or Values yielded the wrong count")
	}
}

func TestFrozenLookupsDoNotAllocate(t *testing.T) {
	a := memtest.Local(t)
	f, err := hashmap.Freeze(a, maps.All(map[uint64]uint64{1: 2, 3: 4}))
	if err != nil {
		t.Fatal(err)
	}
	defer closeFrozen(t, f)
	s, err := hashmap.FreezeStrings(a, maps.All(map[string]uint64{"one": 1}))
	if err != nil {
		t.Fatal(err)
	}
	defer closeFrozen(t, s)
	key := []byte("one")
	if n := testing.AllocsPerRun(100, func() {
		f.Get(3)
		s.GetBytes(key)
	}); n != 0 {
		t.Errorf("lookups allocate %v times", n)
	}
}

func BenchmarkFrozenGet(b *testing.B) {
	for _, size := range []uint64{1 << 16, 1 << 22} {
		b.Run(strconv.FormatUint(size, 10), func(b *testing.B) {
			a := memtest.Local(b)
			f, err := hashmap.Freeze(a, func(yield func(uint64, uint64) bool) {
				for i := range size {
					if !yield(i*0x9e3779b97f4a7c15, i) {
						return
					}
				}
			})
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			i := uint64(0)
			for b.Loop() {
				if _, ok := f.Get((i * 0x2545f4914f6cdd1d % size) * 0x9e3779b97f4a7c15); !ok {
					b.Fatal("missing key")
				}
				i++
			}
		})
	}
}

func BenchmarkFrozenStringsGet(b *testing.B) {
	for _, size := range []int{1 << 16, 1 << 22} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			a := memtest.Local(b)
			key := func(i int) string { return "key-" + strconv.Itoa(i) }
			f, err := hashmap.FreezeStrings(a, func(yield func(string, int) bool) {
				for i := range size {
					if !yield(key(i), i) {
						return
					}
				}
			})
			if err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			keys := make([][]byte, min(size, 1<<20))
			for i := range keys {
				keys[i] = []byte(key(i * 0x2545f491 % size))
			}
			i := 0
			for b.Loop() {
				if _, ok := f.GetBytes(keys[i&(len(keys)-1)]); !ok {
					b.Fatal("missing key")
				}
				i++
			}
		})
	}
}
