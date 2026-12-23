package intern_test

import (
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/intern"
	"github.com/stubbedev/memory-go/memtest"
)

func TestFrozenKeepsSymbols(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	tab, err := intern.New(a)
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Free()
	words := []string{"", "alpha", "beta"}
	for i := range 5000 {
		words = append(words, "word"+strconv.Itoa(i))
	}
	syms := make([]intern.Symbol, len(words))
	for i, w := range words {
		if syms[i], err = tab.Intern(w); err != nil {
			t.Fatal(err)
		}
	}
	f, err := intern.Freeze(a, tab)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "symbols")
	if err := f.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	mapped, err := intern.OpenFrozen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer mapped.Close()

	for name, c := range map[string]intern.Const{"Table": tab, "Frozen": mapped} {
		if c.Len() != len(words) {
			t.Fatalf("%s: Len = %d, want %d", name, c.Len(), len(words))
		}
		for i, w := range words {
			if got := c.Text(syms[i]); got != w {
				t.Fatalf("%s: Text(%d) = %q, want %q", name, syms[i], got, w)
			}
			if got, ok := c.Lookup(w); !ok || got != syms[i] {
				t.Fatalf("%s: Lookup(%q) = %d, %v; want %d", name, w, got, ok, syms[i])
			}
		}
		if _, ok := c.Lookup("absent"); ok {
			t.Fatalf("%s: Lookup found an absent string", name)
		}
	}
}

func TestFrozenEmptyAndMismatch(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	tab, err := intern.New(a)
	if err != nil {
		t.Fatal(err)
	}
	defer tab.Free()
	f, err := intern.Freeze(a, tab)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := f.Lookup(""); ok || f.Len() != 0 {
		t.Fatal("empty Frozen is not empty")
	}
	path := filepath.Join(t.TempDir(), "empty")
	if err := f.WriteFile(path); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := memory.OpenImage(path, "hashmap.Frozen"); !errors.Is(err, memory.ErrImageMismatch) {
		t.Errorf("opened as another kind: err = %v, want ErrImageMismatch", err)
	}
}

func BenchmarkFrozenLookup(b *testing.B) {
	const size = 1 << 22
	a := memtest.Local(b)
	tab, err := intern.New(a)
	if err != nil {
		b.Fatal(err)
	}
	defer tab.Free()
	for i := range size {
		if _, err := tab.Intern("word-" + strconv.Itoa(i)); err != nil {
			b.Fatal(err)
		}
	}
	f, err := intern.Freeze(a, tab)
	if err != nil {
		b.Fatal(err)
	}
	defer f.Close()
	words := make([]string, 1<<20)
	for i := range words {
		words[i] = "word-" + strconv.Itoa(i*0x2545f491%size)
	}
	i := 0
	for b.Loop() {
		if _, ok := f.Lookup(words[i&(len(words)-1)]); !ok {
			b.Fatal("missing word")
		}
		i++
	}
}
