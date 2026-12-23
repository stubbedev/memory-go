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

// Text is a sequence of strings stored as two image sections: their spans and
// their bytes.
type Text struct {
	spans memory.ConstView[Span]
	bytes memory.ConstView[byte]
}

// NewText returns the Text held in the two sections of img starting at first.
func NewText(img *memory.Image, first int) (Text, error) {
	spans, err := memory.Section[Span](img, first)
	if err != nil {
		return Text{}, err
	}
	bytes, err := memory.Section[byte](img, first+1)
	if err != nil {
		return Text{}, err
	}
	return Text{spans: spans, bytes: bytes}, nil
}

// Len returns the number of strings.
func (t Text) Len() int { return t.spans.Len() }

// At returns string i, read from the Text's memory without copying. It panics
// if i or the span it records is out of range.
func (t Text) At(i int) string {
	s := t.spans.At(i)
	return memory.ConstString(t.bytes.View(int(s.Off), int(s.Off)+int(s.Len)))
}

// MakeText adds the two sections of a Text holding n strings to b, string i
// being text(i).
func MakeText(b *memory.ImageBuilder, n int, text func(i int) string) error {
	total := 0
	for i := range n {
		total += len(text(i))
	}
	if int64(total) > math.MaxUint32 {
		return fmt.Errorf("frozen: %d bytes of text: %w", total, memory.ErrTooLarge)
	}
	spans, err := memory.MakeSection[Span](b, n)
	if err != nil {
		return err
	}
	bytes, err := memory.MakeSection[byte](b, total)
	if err != nil {
		return err
	}
	off := 0
	for i := range n {
		s := text(i)
		copy(bytes[off:], s)
		spans[i] = Span{Off: uint32(off), Len: uint32(len(s))}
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
