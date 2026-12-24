package memory_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	memory "github.com/stubbedev/memory-go"
)

func memfd(t testing.TB, size int) *os.File {
	t.Helper()
	fd, err := unix.MemfdCreate("memory-go test", unix.MFD_CLOEXEC|unix.MFD_ALLOW_SEALING)
	if err != nil {
		t.Fatal(err)
	}
	f := os.NewFile(uintptr(fd), "memfd")
	t.Cleanup(func() { f.Close() })
	if err := f.Truncate(int64(size)); err != nil {
		t.Fatal(err)
	}
	return f
}

func TestMappingResize(t *testing.T) {
	t.Parallel()

	page := os.Getpagesize()
	const off = 100
	f := memfd(t, 2*page)
	m, err := memory.NewMapping(f.Fd(), off, 2*page-off)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, m)
	copy(m.Bytes(), numbered(2*page-off))
	for _, n := range []int{64 * page, 64*page + 1, page, 3 * page} {
		if err := f.Truncate(int64(off + n)); err != nil {
			t.Fatal(err)
		}
		if err := m.Resize(n); err != nil {
			t.Fatal(err)
		}
		b := m.Bytes()
		if len(b) != n || cap(b) != n {
			t.Fatalf("after Resize(%d): len %d, cap %d", n, len(b), cap(b))
		}
		if kept := min(n, page) - 1; !bytes.Equal(b[:kept], numbered(kept)) {
			t.Errorf("Resize(%d) changed the contents", n)
		}
		b[n-1] = 7
		var last [1]byte
		if _, err := f.ReadAt(last[:], int64(off+n-1)); err != nil || last[0] != 7 {
			t.Errorf("after Resize(%d) the last byte is %d in the file, %v", n, last[0], err)
		}
	}
	if err := m.Resize(0); err == nil || !strings.Contains(err.Error(), "resize a mapping of") {
		t.Errorf("Resize(0): err = %v", err)
	}
	if len(m.Bytes()) != 3*page {
		t.Error("a failed Resize changed the mapping")
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	mustPanic(t, "use of a mapping after it was closed", func() { _ = m.Resize(page) })
}

func TestPrivateMappingOfASealedFile(t *testing.T) {
	t.Parallel()

	f := memfd(t, 100)
	if _, err := f.WriteAt([]byte("keymap"), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := unix.FcntlInt(f.Fd(), unix.F_ADD_SEALS, unix.F_SEAL_WRITE|unix.F_SEAL_SHRINK|unix.F_SEAL_GROW); err != nil {
		t.Fatal(err)
	}
	m, err := memory.NewPrivateMapping(f.Fd(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, m)
	if got := string(m.Bytes()[:6]); got != "keymap" {
		t.Errorf("mapped %q", got)
	}
}

func TestMappingLeavesTheFileOffset(t *testing.T) {
	t.Parallel()

	f := memfd(t, 100)
	if _, err := f.Seek(40, 0); err != nil {
		t.Fatal(err)
	}
	m, err := memory.NewConstMapping(f.Fd(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, m)
	if at, err := f.Seek(0, 1); err != nil || at != 40 {
		t.Errorf("offset = %d, %v, want 40", at, err)
	}
}
