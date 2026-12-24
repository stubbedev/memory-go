package memory_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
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

func TestBorrowValueBytesIsTheSameMemory(t *testing.T) {
	t.Parallel()

	var v borrowPair
	b := memory.BorrowValueBytes(&v)
	if len(b) != 8 || cap(b) != 8 {
		t.Fatalf("len %d, cap %d, want 8", len(b), cap(b))
	}
	binary.NativeEndian.PutUint32(b[4:], 0xfeedbeef)
	if v != (borrowPair{B: 0xfeedbeef}) {
		t.Errorf("v = %+v", v)
	}
	name := "x"
	mustPanic(t, "string: type holds Go pointers", func() { memory.BorrowValueBytes(&name) })
}

func TestBorrowStringBytes(t *testing.T) {
	t.Parallel()

	text := strings.Clone("some text")
	b := memory.BorrowStringBytes(text)
	if string(b) != text || cap(b) != len(text) || memory.IdentityOf(memory.BorrowString(b)) != memory.IdentityOf(text) {
		t.Errorf("BorrowStringBytes = %q with cap %d", b, cap(b))
	}
	if got := memory.BorrowStringBytes(""); len(got) != 0 {
		t.Errorf("the empty string gave %d bytes", len(got))
	}
}

func alignedBytes(n int) []byte { return memory.BorrowBytes(make([]uint64, (n+7)/8))[:n] }

func TestBorrowSliceIsTheSameMemory(t *testing.T) {
	t.Parallel()

	pix := alignedBytes(16)
	words := memory.BorrowSlice[uint32](pix[4:12])
	if len(words) != 2 || cap(words) != 2 {
		t.Fatalf("len %d, cap %d, want 2", len(words), cap(words))
	}
	words[1] = 0xaabbccdd
	if got := binary.NativeEndian.Uint32(pix[8:]); got != 0xaabbccdd {
		t.Errorf("bytes 8:12 = %#x", got)
	}
	pix[4] = 1
	if words[0] == 0 {
		t.Error("a write to the bytes did not reach the elements")
	}
	for name, empty := range map[string][]byte{"nil": nil, "misaligned": pix[1:1]} {
		if got := memory.BorrowSlice[uint32](empty); len(got) != 0 {
			t.Errorf("%s: %d elements from no bytes", name, len(got))
		}
	}
}

func TestBorrowSliceRefuses(t *testing.T) {
	t.Parallel()

	b := alignedBytes(16)
	mustPanic(t, "15 bytes are not a whole number of uint32 of 4 bytes", func() { memory.BorrowSlice[uint32](b[:15]) })
	mustPanic(t, "are not aligned for uint32, which needs a multiple of 4", func() { memory.BorrowSlice[uint32](b[2:10]) })
	mustPanic(t, "string: type holds Go pointers", func() { memory.BorrowSlice[string](b) })
	mustPanic(t, "16 bytes cannot be read as struct {}, which has no size", func() { memory.BorrowSlice[struct{}](b) })
}

func TestBorrowRange(t *testing.T) {
	t.Parallel()

	b := alignedBytes(24)
	for i := range b {
		b[i] = byte(i)
	}
	tests := []struct {
		name   string
		off, n int
		want   string
	}{
		{name: "one", off: 8, n: 1},
		{name: "up to the end", off: 8, n: 2},
		{name: "none", off: 24, n: 0},
		{name: "none misaligned", off: 1, n: 0},
		{name: "past the end", off: 8, n: 3, want: "3×memory_test.borrowPair of 8 bytes at offset 8 do not lie within 24 bytes"},
		{name: "offset past the end", off: 25, n: 0, want: "do not lie within 24 bytes"},
		{name: "negative offset", off: -8, n: 1, want: "at offset -8 do not lie within"},
		{name: "negative count", off: 0, n: -1, want: "negative length"},
		{name: "count that overflows", off: 0, n: math.MaxInt, want: "overflows int"},
		{name: "misaligned", off: 2, n: 1, want: "1×memory_test.borrowPair at offset 2: bytes at"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := memory.BorrowRange[borrowPair](b, tc.off, tc.n)
			if tc.want != "" {
				if err == nil || !strings.Contains(err.Error(), tc.want) || got != nil {
					t.Fatalf("got %v, err = %v, want an error containing %q", got, err, tc.want)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != tc.n || !bytes.Equal(memory.BorrowBytes(got), b[tc.off:tc.off+8*tc.n]) {
				t.Errorf("got %v", got)
			}
		})
	}
	if _, err := memory.BorrowRange[*byte](b, 0, 1); !errors.Is(err, memory.ErrHoldsPointers) {
		t.Errorf("pointer type: err = %v", err)
	}
	if _, err := memory.BorrowRange[struct{}](b, 0, 1); err == nil {
		t.Error("a type without a size was borrowed")
	}
}

func TestOffsetWithin(t *testing.T) {
	t.Parallel()

	whole := []byte("0123456789")
	outer := whole[2:8]
	tests := []struct {
		name  string
		inner []byte
		off   int
		ok    bool
	}{
		{name: "itself", inner: outer, off: 0, ok: true},
		{name: "middle", inner: outer[2:4], off: 2, ok: true},
		{name: "last byte", inner: outer[5:], off: 5, ok: true},
		{name: "starts before", inner: whole[1:4]},
		{name: "ends after", inner: whole[6:9]},
		{name: "wholly before", inner: whole[:2]},
		{name: "wholly after", inner: whole[8:]},
		{name: "copy", inner: bytes.Clone(outer)},
		{name: "empty", inner: outer[1:1]},
		{name: "nil"},
	}
	for _, tc := range tests {
		if off, ok := memory.OffsetWithin(outer, tc.inner); off != tc.off || ok != tc.ok {
			t.Errorf("%s: %d, %t, want %d, %t", tc.name, off, ok, tc.off, tc.ok)
		}
	}
	if _, ok := memory.OffsetWithin(nil, whole); ok {
		t.Error("bytes lie within nothing")
	}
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
	var pair borrowPair
	seen := map[string]int{string(buf): 1}
	ids := map[memory.StringIdentity]int{}
	total := 0
	if n := testing.AllocsPerRun(100, func() {
		view := memory.BorrowString(buf)
		total += seen[view] + ids[memory.IdentityOf(view)] + len(memory.BorrowBytes(words))
		raw := memory.BorrowBytes(words)
		part, err := memory.BorrowRange[borrowPair](raw, 8, 2)
		if err != nil {
			t.Fatal(err)
		}
		off, _ := memory.OffsetWithin(raw, raw[4:])
		total += len(part) + off + len(memory.BorrowSlice[uint16](raw)) + len(memory.BorrowValueBytes(&pair)) + len(memory.BorrowStringBytes(view))
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
	if total == 0 {
		t.Error("nothing was read")
	}
}
