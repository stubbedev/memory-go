package memory_test

import (
	"bytes"
	"errors"
	"math"
	"os"
	"strings"
	"testing"

	memory "github.com/stubbedev/memory-go"
)

func openFile(t *testing.T, path string, flag int) *os.File {
	t.Helper()
	f, err := os.OpenFile(path, flag, 0)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, f)
	return f
}

func numbered(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

type mapped interface {
	Bytes() []byte
	Close() error
}

type mapFunc func(fd uintptr, off int64, n int) (mapped, error)

func mappers() map[string]mapFunc {
	return map[string]mapFunc{
		"const":   func(fd uintptr, off int64, n int) (mapped, error) { return memory.NewConstMapping(fd, off, n) },
		"shared":  func(fd uintptr, off int64, n int) (mapped, error) { return memory.NewMapping(fd, off, n) },
		"private": func(fd uintptr, off int64, n int) (mapped, error) { return memory.NewPrivateMapping(fd, off, n) },
	}
}

func TestMappingRange(t *testing.T) {
	t.Parallel()

	const big = 3 << 16
	content := numbered(big + 5)
	path := writeFile(t, content)
	page := os.Getpagesize()
	tests := []struct {
		name string
		off  int64
		n    int
	}{
		{name: "whole file", off: 0, n: len(content)},
		{name: "first byte", off: 0, n: 1},
		{name: "one page in", off: int64(page), n: page},
		{name: "unaligned across a page", off: int64(page) - 3, n: 7},
		{name: "unaligned past 64 KiB", off: 1<<16 + 13, n: 1 << 16},
		{name: "last byte", off: big + 4, n: 1},
	}
	for kind, open := range mappers() {
		for _, tc := range tests {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				t.Parallel()

				f, err := os.OpenFile(path, os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				m, err := open(f.Fd(), tc.off, tc.n)
				if err != nil {
					t.Fatal(err)
				}
				closeAfter(t, m)
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
				got := m.Bytes()
				if cap(got) != tc.n || !bytes.Equal(got, content[tc.off:tc.off+int64(tc.n)]) {
					t.Errorf("mapped %d bytes with cap %d that differ from the file", len(got), cap(got))
				}
			})
		}
	}
}

func TestMappingRefuses(t *testing.T) {
	t.Parallel()

	f := openFile(t, writeFile(t, numbered(100)), os.O_RDWR)
	tests := []struct {
		name string
		off  int64
		n    int
		want string
	}{
		{name: "no bytes", n: 0, want: "map 0 bytes at offset 0 of descriptor"},
		{name: "negative length", n: -1, want: "at least one byte is needed"},
		{name: "negative offset", off: -1, n: 1, want: "negative offset"},
		{name: "end that overflows", off: math.MaxInt64 - 5, n: 10, want: memory.ErrTooLarge.Error()},
	}
	for kind, open := range mappers() {
		for _, tc := range tests {
			if _, err := open(f.Fd(), tc.off, tc.n); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s/%s: err = %v, want one containing %q", kind, tc.name, err, tc.want)
			}
		}
		if _, err := open(^uintptr(0), 0, 1); err == nil || !strings.Contains(err.Error(), "of descriptor -1") {
			t.Errorf("%s: bad descriptor: err = %v", kind, err)
		}
	}
}

func TestMappingSharing(t *testing.T) {
	t.Parallel()

	path := writeFile(t, []byte("0123456789"))
	f := openFile(t, path, os.O_RDWR)
	shared, err := memory.NewMapping(f.Fd(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, shared)
	reader, err := memory.NewConstMapping(openFile(t, path, os.O_RDONLY).Fd(), 2, 8)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, reader)
	private, err := memory.NewPrivateMapping(openFile(t, path, os.O_RDONLY).Fd(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, private)

	private.Bytes()[2] = 'P'
	if got := string(reader.Bytes()); got != "23456789" {
		t.Errorf("a write to a private mapping reached the file: %q", got)
	}
	shared.Bytes()[2] = 'S'
	if got := string(reader.Bytes()); got != "S3456789" {
		t.Errorf("reader sees %q after a write to the shared mapping", got)
	}
	if got := string(private.Bytes()); got != "01P3456789" {
		t.Errorf("private mapping = %q", got)
	}
	if err := shared.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "01S3456789" {
		t.Errorf("file = %q, %v", got, err)
	}
	if !faults(t, func() { reader.Bytes()[0] = 'x' }) {
		t.Error("writing a read-only mapping did not fault")
	}
}

func TestMappingUseAfterClose(t *testing.T) {
	t.Parallel()

	f := openFile(t, writeFile(t, numbered(100)), os.O_RDWR)
	for kind, open := range mappers() {
		m, err := open(f.Fd(), 0, 100)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := m.Close(); err != nil {
				t.Errorf("%s: %v", kind, err)
			}
		}
		mustPanic(t, "use of a mapping after it was closed", func() { m.Bytes() })
	}
	m, err := memory.NewMapping(f.Fd(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "use of a mapping after it was closed", func() { _ = m.Populate(0, 1) })
}

func TestMappingPopulate(t *testing.T) {
	t.Parallel()

	content := numbered(10*os.Getpagesize() + 3)
	f := openFile(t, writeFile(t, content), os.O_RDWR)
	for kind, open := range map[string]func(uintptr, int64, int) (*memory.Mapping, error){
		"shared": memory.NewMapping, "private": memory.NewPrivateMapping,
	} {
		m, err := open(f.Fd(), 5, len(content)-5)
		if err != nil {
			t.Fatal(err)
		}
		closeAfter(t, m)
		n := len(m.Bytes())
		for _, r := range [][2]int{{0, n}, {7, 1}, {n - 1, 1}, {n, 0}, {0, 0}} {
			if err := m.Populate(r[0], r[1]); err != nil {
				t.Errorf("%s: Populate(%d, %d): %v", kind, r[0], r[1], err)
			}
		}
		if !bytes.Equal(m.Bytes(), content[5:]) {
			t.Errorf("%s: Populate changed the contents", kind)
		}
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: a range past the end was populated", kind)
				}
			}()
			_ = m.Populate(n, 1)
		}()
	}
}

func TestMappingReportsTheCause(t *testing.T) {
	t.Parallel()

	f := openFile(t, writeFile(t, numbered(100)), os.O_RDONLY)
	if _, err := memory.NewMapping(f.Fd(), 0, 100); !errors.Is(err, os.ErrPermission) {
		t.Errorf("writable mapping of a file open for reading: err = %v, want ErrPermission", err)
	}
}
