package intern

import (
	"errors"
	"fmt"
	"hash/maphash"
	"sync/atomic"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
)

const recordHeader = 4

// ErrCorrupt reports a table file whose records do not parse: a length running
// past the end of the file, or a string stored twice.
var ErrCorrupt = errors.New("corrupt table file")

type fileStore struct{ region *memory.Region[byte] }

func recordSize(n int) int { return (recordHeader + n + recordHeader - 1) &^ (recordHeader - 1) }

func lengthAt(region memory.View[byte], off int) *uint32 {
	return (*uint32)(unsafe.Pointer(unsafe.SliceData(region.View(off, off+recordHeader).Elems())))
}

func (s fileStore) add(text string) (memory.View[byte], error) {
	start := s.region.Len()
	if _, err := s.region.Grow(recordSize(len(text))); err != nil {
		return memory.View[byte]{}, fmt.Errorf("intern: store %d bytes: %w", len(text), err)
	}
	all := s.region.View()
	view := all.View(start+recordHeader, start+recordHeader+len(text))
	copy(view.Elems(), text)
	atomic.StoreUint32(lengthAt(all, start), uint32(len(text))+1) //nolint:gosec // the region holds at most 2³²−2 bytes
	return view, nil
}

func (s fileStore) sync() error { return s.region.Sync() }
func (s fileStore) free() error { return s.region.Close() }

// Open opens the table file at path, creating it if it does not exist, as a
// Table whose strings persist: each one is appended to the file, mapped shared,
// as it is interned, and Text reads it from the mapping. The Symbols of a
// reopened file are the ones it was written with, so they may be stored in
// other files. The file holds at most maxBytes, its strings and a four-byte
// header each, rounded up to four bytes; the index is rebuilt in memory from a
// on open. A string cut short by a crash is dropped on the next open; only Sync
// makes the strings durable against an operating system crash. One process at a
// time may open the file.
func Open(a memory.Allocator, path string, maxBytes int) (*Table, error) {
	region, err := memory.OpenRegion[byte](path, maxBytes)
	if err != nil {
		return nil, err
	}
	t := newTable(a, fileStore{region})
	if err := t.load(region); err != nil {
		return nil, errors.Join(fmt.Errorf("intern: open %s: %w", path, err), t.Free())
	}
	return t, nil
}

func (t *Table) load(region *memory.Region[byte]) error {
	all, n := region.View(), region.Len()
	off := 0
	for off+recordHeader <= n {
		length := atomic.LoadUint32(lengthAt(all, off))
		if length == 0 {
			break
		}
		start, end := off+recordHeader, off+recordHeader+int(length-1)
		if end > n {
			return fmt.Errorf("record at %d of %d bytes runs past the end at %d: %w", off, length-1, n, ErrCorrupt)
		}
		view := all.View(start, end)
		text := memory.ConstString(view.Const())
		h := maphash.String(t.seed, text)
		if t.find(text, h) != nil {
			return fmt.Errorf("record at %d holds %q again: %w", off, text, ErrCorrupt)
		}
		if err := t.reserve(); err != nil {
			return err
		}
		if _, err := t.name(view, h); err != nil {
			return err
		}
		off += recordSize(int(length - 1))
	}
	if off < n {
		return region.Truncate(off)
	}
	return nil
}
