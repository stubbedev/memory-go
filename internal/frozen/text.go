package frozen

import (
	"errors"
	"fmt"
	"math"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/vector"
)

// TextBytes returns the bytes of s without copying. They must not be written.
func TextBytes(s string) []byte { return unsafe.Slice(unsafe.StringData(s), len(s)) }

// Span locates one string in the bytes of a Text.
type Span struct{ Off, Len uint32 }

// Text is the bytes of a sequence of strings, stored as one image section, each
// string located by a Span its container keeps next to what it needs at the
// same time.
type Text struct{ bytes memory.ConstView[byte] }

// NewText returns the Text held in section i of img.
func NewText(img *memory.Image, i int) (Text, error) {
	bytes, err := memory.Section[byte](img, i)
	if err != nil {
		return Text{}, err
	}
	return Text{bytes: bytes}, nil
}

// At returns the string at s, read from the Text's memory without copying. It
// panics if s is out of range.
func (t Text) At(s Span) string {
	return memory.ConstString(t.bytes.View(int(s.Off), int(s.Off)+int(s.Len)))
}

// MakeText adds the section of a Text holding n strings to b, string i being
// text(i), and calls place with the Span of each.
func MakeText(b *memory.ImageBuilder, n int, text func(i int) string, place func(i int, s Span)) error {
	total := 0
	for i := range n {
		total += len(text(i))
	}
	if int64(total) > math.MaxUint32 {
		return fmt.Errorf("frozen: %d bytes of text: %w", total, memory.ErrTooLarge)
	}
	bytes, err := memory.MakeSection[byte](b, total)
	if err != nil {
		return err
	}
	off := 0
	for i := range n {
		s := text(i)
		copy(bytes[off:], s)
		place(i, Span{Off: uint32(off), Len: uint32(len(s))})
		off += len(s)
	}
	return nil
}

// Strings collects strings off-heap while a frozen container is built. The zero
// Strings is empty.
type Strings struct {
	bytes vector.Inline[byte]
	spans vector.Inline[Span]
}

// Add copies text.
func (s *Strings) Add(a memory.Allocator, text string) error {
	off := s.bytes.Len()
	if int64(off)+int64(len(text)) > math.MaxUint32 {
		return fmt.Errorf("frozen: %d bytes of text: %w", off+len(text), memory.ErrTooLarge)
	}
	if err := s.spans.Push(a, Span{Off: uint32(off), Len: uint32(len(text))}); err != nil {
		return err
	}
	return s.bytes.Append(a, TextBytes(text)...)
}

// Len returns the number of strings.
func (s *Strings) Len() int { return s.spans.Len() }

// At returns string i, valid until the next Add or Free.
func (s *Strings) At(i int) string {
	b := s.Bytes(i)
	return unsafe.String(unsafe.SliceData(b), len(b))
}

// Bytes returns the bytes of string i, valid until the next Add or Free.
func (s *Strings) Bytes(i int) []byte {
	span := s.spans.At(i)
	return s.bytes.Slice()[span.Off : span.Off+span.Len]
}

// Free releases the strings.
func (s *Strings) Free(a memory.Allocator) error {
	return errors.Join(s.bytes.Free(a), s.spans.Free(a))
}
