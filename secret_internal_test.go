package memory

import (
	"bytes"
	"errors"
	"testing"
	"unsafe"
)

func TestSecretIsErasedBeforeItIsUnmapped(t *testing.T) {
	t.Parallel()

	s, err := NewSecret(100)
	if err != nil {
		t.Fatal(err)
	}
	page := unsafe.Slice((*byte)(s.p), s.size)
	copy(page, "hunter2")
	page[s.size-1] = 1
	failure := errors.New("still mapped")
	err = s.release(func(p unsafe.Pointer, size int) error {
		if p != unsafe.Pointer(&page[0]) || size != len(page) {
			t.Errorf("unmapping %d bytes at %p, want %d at %p", size, p, len(page), page)
		}
		if !bytes.Equal(page, make([]byte, len(page))) {
			t.Error("the pages still held the secret when they were unmapped")
		}
		return errors.Join(osUnmap(p, size), failure)
	})
	if !errors.Is(err, failure) {
		t.Errorf("err = %v, want the failure to unmap", err)
	}
}
