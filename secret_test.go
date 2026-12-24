package memory_test

import (
	"bytes"
	"os"
	"strings"
	"testing"

	memory "github.com/stubbedev/memory-go"
)

func newSecret(t *testing.T, n int) *memory.Secret {
	t.Helper()
	s, err := memory.NewSecret(n)
	if err != nil {
		t.Fatal(err)
	}
	closeAfter(t, s)
	return s
}

func TestSecret(t *testing.T) {
	t.Parallel()

	for _, n := range []int{1, 32, os.Getpagesize(), 3*os.Getpagesize() + 1} {
		s := newSecret(t, n)
		b := s.Bytes()
		if len(b) != n || cap(b) != n || !bytes.Equal(b, make([]byte, n)) {
			t.Fatalf("%d bytes: len %d, cap %d, or not zero", n, len(b), cap(b))
		}
		if s.Closed() {
			t.Error("an open secret says it is closed")
		}
		b[n-1] = 'x'
		if s.Bytes()[n-1] != 'x' {
			t.Error("Bytes returned a copy")
		}
		for range 2 {
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
		}
		if !s.Closed() {
			t.Error("a closed secret says it is open")
		}
		mustPanic(t, "use of a secret after it was closed", func() { s.Bytes() })
		mustPanic(t, "use of a secret after it was closed", func() { _ = s.Lock() })
	}
	for _, n := range []int{0, -1} {
		if _, err := memory.NewSecret(n); err == nil || !strings.Contains(err.Error(), "at least one byte") {
			t.Errorf("NewSecret(%d): err = %v", n, err)
		}
	}
}

func TestSecretLock(t *testing.T) {
	t.Parallel()

	s := newSecret(t, 100)
	if err := s.Lock(); err != nil {
		t.Skipf("the system does not let this process lock a page: %v", err)
	}
	copy(s.Bytes(), "hunter2")
	if err := s.Lock(); err != nil {
		t.Errorf("second Lock: %v", err)
	}
	if string(s.Bytes()[:7]) != "hunter2" {
		t.Error("Lock changed the contents")
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}
}
