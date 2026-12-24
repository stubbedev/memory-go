package memory_test

import (
	"encoding/binary"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"weak"

	memory "github.com/stubbedev/memory-go"
)

func TestBorrowStringSharesTheBuffer(t *testing.T) {
	t.Parallel()

	buf := []byte("/srv/app")
	view := memory.BorrowString(buf)
	if view != "/srv/app" {
		t.Fatalf("view = %q", view)
	}
	owned := strings.Clone(view)
	buf[1] = 'X'
	if view != "/Xrv/app" || owned != "/srv/app" {
		t.Errorf("after a write: view = %q, clone = %q", view, owned)
	}
	for _, empty := range [][]byte{nil, {}, buf[:0]} {
		if got := memory.BorrowString(empty); got != "" {
			t.Errorf("BorrowString(%#v) = %q", empty, got)
		}
	}
}

func TestBorrowStringKeepsBufferAlive(t *testing.T) {
	t.Parallel()

	collected := func(probe weak.Pointer[byte]) bool {
		for range 50 {
			runtime.GC()
			if probe.Value() == nil {
				return true
			}
			time.Sleep(time.Millisecond)
		}
		return false
	}
	buf := slices.Repeat([]byte("#"), 1<<16)
	probe := weak.Make(&buf[0])
	suffix := memory.BorrowString(buf)[1<<15:]
	runtime.GC()
	if probe.Value() == nil {
		t.Fatal("bytes were collected while a substring of the borrowed string was in use")
	}
	runtime.KeepAlive(suffix)
	if !collected(probe) {
		t.Error("bytes outlived the last string borrowing them")
	}
}

type borrowPair struct {
	A uint16
	B uint32
}

func TestBorrowBytesIsTheSameMemory(t *testing.T) {
	t.Parallel()

	words := make([]uint16, 3)
	b := memory.BorrowBytes(words)
	if len(b) != 6 || cap(b) != 6 {
		t.Fatalf("len %d, cap %d, want 6", len(b), cap(b))
	}
	binary.NativeEndian.PutUint16(b[2:], 0xbeef)
	if !slices.Equal(words, []uint16{0, 0xbeef, 0}) {
		t.Errorf("words = %#x", words)
	}
	words[2] = 0x1234
	if got := binary.NativeEndian.Uint16(b[4:]); got != 0x1234 {
		t.Errorf("bytes 4:6 = %#x", got)
	}
	if got := len(memory.BorrowBytes(make([]borrowPair, 2))); got != 16 {
		t.Errorf("two structs are %d bytes, want 16", got)
	}
	if got := memory.BorrowBytes([]uint64(nil)); len(got) != 0 {
		t.Errorf("nil slice gave %d bytes", len(got))
	}
}

func TestBorrowBytesRefusesPointers(t *testing.T) {
	t.Parallel()

	type user struct {
		ID   int
		Name string
	}
	mustPanic(t, ".Name is string", func() { memory.BorrowBytes([]user{{Name: "x"}}) })
	mustPanic(t, "holds Go pointers", func() { memory.BorrowBytes([]*int(nil)) })
}

func TestStringIdentity(t *testing.T) {
	t.Parallel()

	text := strings.Repeat("same text ", 10)
	other := strings.Clone(text)
	id := memory.IdentityOf(text)
	tests := []struct {
		name string
		s    string
		same bool
	}{
		{name: "itself", s: text, same: true},
		{name: "whole slice", s: text[0:], same: true},
		{name: "equal text elsewhere", s: other, same: false},
		{name: "prefix", s: text[:10], same: false},
		{name: "suffix", s: text[10:], same: false},
		{name: "empty", s: text[:0], same: false},
	}
	for _, tc := range tests {
		if got := memory.IdentityOf(tc.s) == id; got != tc.same {
			t.Errorf("%s: identical = %t, want %t", tc.name, got, tc.same)
		}
	}
	for _, empty := range []string{"", text[:0], text[len(text):], memory.BorrowString([]byte{})} {
		if memory.IdentityOf(empty) != (memory.StringIdentity{}) {
			t.Error("an empty string has an identity of its own")
		}
	}
	counts := map[memory.StringIdentity]int{id: 7}
	if counts[memory.IdentityOf(text)] != 7 || counts[memory.IdentityOf(other)] != 0 {
		t.Errorf("counts = %v", counts)
	}
}

func TestStringIdentityCannotGoOffHeap(t *testing.T) {
	t.Parallel()

	if memory.CheckType[memory.StringIdentity]() == nil {
		t.Fatal("a StringIdentity may be stored off-heap, where it would not keep its string alive")
	}
}

func TestBorrowingDoesNotAllocate(t *testing.T) {
	buf := []byte("a path long enough not to fit in any small buffer of the runtime")
	words := make([]uint32, 16)
	seen := map[string]int{string(buf): 1}
	ids := map[memory.StringIdentity]int{}
	total := 0
	if n := testing.AllocsPerRun(100, func() {
		view := memory.BorrowString(buf)
		total += seen[view] + ids[memory.IdentityOf(view)] + len(memory.BorrowBytes(words))
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
	if total == 0 {
		t.Error("nothing was read")
	}
}
