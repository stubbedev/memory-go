package intern_test

import (
	"encoding/binary"
	"errors"
	"path/filepath"
	"strconv"
	"testing"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/intern"
	"github.com/stubbedev/memory-go/memtest"
)

func openTable(t *testing.T, a memory.Allocator, path string) *intern.Table {
	t.Helper()
	tab, err := intern.Open(a, path, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return tab
}

func freeTable(t *testing.T, tab *intern.Table) {
	t.Helper()
	if err := tab.Free(); err != nil {
		t.Fatal(err)
	}
}

func TestOpenKeepsSymbolsAcrossRuns(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	path := filepath.Join(t.TempDir(), "symbols")
	words := []string{"", "a", "abc", "abcd", "abcde"}
	for i := range 1000 {
		words = append(words, "w"+strconv.Itoa(i))
	}
	tab := openTable(t, a, path)
	syms := make([]intern.Symbol, len(words))
	for i, w := range words {
		var err error
		if syms[i], err = tab.Intern(w); err != nil {
			t.Fatal(err)
		}
	}
	if err := tab.Sync(); err != nil {
		t.Fatal(err)
	}
	freeTable(t, tab)

	tab = openTable(t, a, path)
	if tab.Len() != len(words) {
		t.Fatalf("reopened Len = %d, want %d", tab.Len(), len(words))
	}
	for i, w := range words {
		if got := tab.Text(syms[i]); got != w {
			t.Fatalf("Text(%d) = %q, want %q", syms[i], got, w)
		}
		if got, err := tab.Intern(w); err != nil || got != syms[i] {
			t.Fatalf("Intern(%q) = %d, %v; want %d", w, got, err, syms[i])
		}
	}
	next, err := tab.Intern("new")
	if err != nil {
		t.Fatal(err)
	}
	if int(next) != len(words)+1 {
		t.Errorf("new Symbol = %d, want %d", next, len(words)+1)
	}
	freeTable(t, tab)

	tab = openTable(t, a, path)
	defer freeTable(t, tab)
	if got, ok := tab.Lookup("new"); !ok || got != next {
		t.Errorf("Lookup(new) = %d, %v; want %d", got, ok, next)
	}
}

func TestOpenDropsTornTail(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	path := filepath.Join(t.TempDir(), "symbols")
	tab := openTable(t, a, path)
	if _, err := tab.Intern("kept"); err != nil {
		t.Fatal(err)
	}
	freeTable(t, tab)

	r, err := memory.OpenRegion[byte](path, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	at, err := r.Grow(12)
	if err != nil {
		t.Fatal(err)
	}
	copy(r.Elems()[int(at)-1+4:], "torn")
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}

	tab = openTable(t, a, path)
	defer freeTable(t, tab)
	if tab.Len() != 1 || tab.Text(1) != "kept" {
		t.Fatalf("Len = %d after a torn record", tab.Len())
	}
	if s, err := tab.Intern("after"); err != nil || s != 2 || tab.Text(s) != "after" {
		t.Fatalf("Intern after torn record = %d, %v", s, err)
	}
}

func TestOpenRejectsCorruptFiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		records func(b []byte)
	}{
		{name: "length past end", records: func(b []byte) { binary.NativeEndian.PutUint32(b, 1000) }},
		{name: "string twice", records: func(b []byte) {
			binary.NativeEndian.PutUint32(b, 2)
			b[4] = 'x'
			binary.NativeEndian.PutUint32(b[8:], 2)
			b[12] = 'x'
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			path := filepath.Join(t.TempDir(), "symbols")
			r, err := memory.OpenRegion[byte](path, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := r.Grow(16); err != nil {
				t.Fatal(err)
			}
			tc.records(r.Elems())
			if err := r.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := intern.Open(memtest.Local(t), path, 1<<20); !errors.Is(err, intern.ErrCorrupt) {
				t.Fatalf("err = %v, want ErrCorrupt", err)
			}
		})
	}
}

func TestOpenStopsAtMaxBytes(t *testing.T) {
	t.Parallel()

	a := memtest.Local(t)
	tab, err := intern.Open(a, filepath.Join(t.TempDir(), "symbols"), 16)
	if err != nil {
		t.Fatal(err)
	}
	defer freeTable(t, tab)
	if _, err := tab.Intern("12345678"); err != nil {
		t.Fatal(err)
	}
	if _, err := tab.Intern("too long for the rest"); !errors.Is(err, memory.ErrRegionFull) {
		t.Fatalf("err = %v, want ErrRegionFull", err)
	}
	if tab.Len() != 1 {
		t.Errorf("Len = %d after a failed Intern", tab.Len())
	}
	if err := tab.Sync(); err != nil {
		t.Fatal(err)
	}
}

func TestNewTableSyncDoesNothing(t *testing.T) {
	t.Parallel()

	tab, err := intern.New(memtest.Local(t))
	if err != nil {
		t.Fatal(err)
	}
	defer freeTable(t, tab)
	if err := tab.Sync(); err != nil {
		t.Fatal(err)
	}
}
