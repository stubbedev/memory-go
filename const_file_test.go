package memory_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	memory "github.com/stubbedev/memory-go"
)

func writeFile(t *testing.T, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func closeAfter(t *testing.T, c io.Closer) {
	t.Helper()
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
}

func openConstFile(t *testing.T, path string) *memory.ConstFile {
	t.Helper()
	c, err := memory.OpenConstFile(path)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, c)
	return c
}

func TestConstFileMapsTheWholeFile(t *testing.T) {
	t.Parallel()

	for _, size := range []int{0, 1, os.Getpagesize(), 3*os.Getpagesize() + 5} {
		content := bytes.Repeat([]byte("x"), size)
		if size > 0 {
			content[size-1] = 'e'
		}
		got := openConstFile(t, writeFile(t, content)).Bytes()
		if !bytes.Equal(got, content) || cap(got) != size {
			t.Errorf("%d bytes: mapped %d with cap %d", size, len(got), cap(got))
		}
	}
}

func TestConstFilePrefix(t *testing.T) {
	t.Parallel()

	path := writeFile(t, []byte("header and the rest"))
	tests := []struct {
		name string
		n    int
		want string
		err  error
	}{
		{name: "some", n: 6, want: "header"},
		{name: "all", n: 19, want: "header and the rest"},
		{name: "none", n: 0, want: ""},
		{name: "too long", n: 20, err: io.ErrUnexpectedEOF},
		{name: "negative", n: -1, err: memory.ErrNegativeLen},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			c, err := memory.OpenConstFilePrefix(path, tc.n)
			if !errors.Is(err, tc.err) {
				t.Fatalf("err = %v, want %v", err, tc.err)
			}
			if tc.err != nil {
				if c != nil {
					t.Errorf("c = %v on error", c)
				}
				return
			}
			closeAfter(t, c)
			if got := string(c.Bytes()); got != tc.want {
				t.Errorf("Bytes = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestConstFileMissing(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "missing")
	if _, err := memory.OpenConstFile(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("OpenConstFile: err = %v", err)
	}
	if _, err := memory.OpenConstFilePrefix(path, 1); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("OpenConstFilePrefix: err = %v", err)
	}
}

func TestConstFileCannotBeWritten(t *testing.T) {
	t.Parallel()

	path := writeFile(t, []byte("fixed"))
	b := openConstFile(t, path).Bytes()
	if !faults(t, func() { b[0] = 'X' }) {
		t.Error("a write did not fault")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "fixed" {
		t.Errorf("file = %q, %v", got, err)
	}
}

func TestConstFileUseAfterClosePanics(t *testing.T) {
	t.Parallel()

	for _, content := range []string{"", "words of text"} {
		c, err := memory.OpenConstFile(writeFile(t, []byte(content)))
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if err := c.Close(); err != nil {
			t.Errorf("second Close = %v", err)
		}
		mustPanic(t, "after it was closed", func() { c.Bytes() })
		mustPanic(t, "after it was closed", func() { c.LoadUint32(0) })
	}
}

func TestConstFileLoadUint32(t *testing.T) {
	t.Parallel()

	content := binary.NativeEndian.AppendUint32(nil, 7)
	content = binary.NativeEndian.AppendUint32(content, 0xdeadbeef)
	c := openConstFile(t, writeFile(t, append(content, 1, 2, 3)))
	if a, b := c.LoadUint32(0), c.LoadUint32(4); a != 7 || b != 0xdeadbeef {
		t.Errorf("words = %d, %#x", a, b)
	}
	mustPanic(t, "offset 8 out of range with length 11", func() { c.LoadUint32(8) })
	mustPanic(t, "offset -4 out of range", func() { c.LoadUint32(-4) })
	mustPanic(t, "offset 2, which is not a multiple of 4", func() { c.LoadUint32(2) })
	empty := openConstFile(t, writeFile(t, nil))
	mustPanic(t, "offset 0 out of range with length 0", func() { empty.LoadUint32(0) })
}

func TestConstFileFollowsWriters(t *testing.T) {
	t.Parallel()

	const (
		writes = 5000
		copyAt = 4
	)
	path := writeFile(t, make([]byte, 64))
	w := openWriter(t, path)
	c, err := memory.OpenConstFilePrefix(path, 8)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, c)

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for last := uint32(0); last < writes; {
				first := c.LoadUint32(0)
				second := c.LoadUint32(copyAt)
				if first < last || second < first {
					t.Errorf("read %d then its copy %d after %d", first, second, last)
					return
				}
				last = first
			}
		})
	}
	var word [4]byte
	for i := uint32(1); i <= writes; i++ {
		binary.NativeEndian.PutUint32(word[:], i)
		for _, at := range []int64{copyAt, 0} {
			if _, err := w.WriteAt(word[:], at); err != nil {
				t.Error(err)
			}
		}
	}
	wg.Wait()
}

func openWriter(t *testing.T, path string) *os.File {
	t.Helper()
	w, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, w)
	return w
}
