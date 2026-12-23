package intern

import (
	"errors"
	"fmt"
	"unsafe"

	memory "github.com/stubbedev/memory-go"
	"github.com/stubbedev/memory-go/internal/frozen"
)

const frozenKind = "intern.Frozen"

// Frozen is an immutable string table built by Freeze from a Table, keeping
// every Symbol the Table assigned, and stored in a memory.Image: a hash index
// and the text. WriteFile saves it, and OpenFrozen maps it back read-only
// without rebuilding, so Symbols written to files or other processes can be
// resolved without loading every string into memory. Reading it from several
// goroutines at once is safe.
type Frozen struct {
	image *memory.Image
	index frozen.Index
	slots memory.ConstView[Symbol]
	text  frozen.Text
}

func textBytes(s string) []byte { return unsafe.Slice(unsafe.StringData(s), len(s)) }

// Freeze builds a Frozen holding t's strings under their Symbols, in memory
// from a.
func Freeze(a memory.Allocator, t *Table) (*Frozen, error) {
	n := t.Len()
	text := func(i int) string { return t.Text(Symbol(i + 1)) } //nolint:gosec // Intern bounds the count
	img, err := frozen.Build(a, frozenKind, func(b *memory.ImageBuilder) error {
		order, err := frozen.MakeIndex(a, b, n, func(i int) []byte { return textBytes(text(i)) })
		if err != nil {
			return err
		}
		err = errors.Join(placeSymbols(b, order.Elems()), frozen.MakeText(b, n, text))
		return errors.Join(err, memory.FreeSlice(a, order))
	})
	if err != nil {
		return nil, err
	}
	return openFrozen(img)
}

func placeSymbols(b *memory.ImageBuilder, order []uint32) error {
	slots, err := memory.MakeSection[Symbol](b, len(order))
	if err != nil {
		return err
	}
	for at, i := range order {
		slots[at] = Symbol(i + 1)
	}
	return nil
}

// OpenFrozen maps the file WriteFile wrote at path read-only. A file of another
// kind returns memory.ErrImageMismatch.
func OpenFrozen(path string) (*Frozen, error) {
	img, err := memory.OpenImage(path, frozenKind)
	if err != nil {
		return nil, err
	}
	return openFrozen(img)
}

func openFrozen(img *memory.Image) (*Frozen, error) {
	index, err := frozen.OpenIndex(img)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	slots, err := memory.Section[Symbol](img, 2)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	text, err := frozen.NewText(img, 3)
	if err != nil {
		return nil, errors.Join(err, img.Close())
	}
	if slots.Len() != index.Len() || text.Len() != index.Len() {
		return nil, errors.Join(fmt.Errorf("intern: %d slots and %d strings for %d keys: %w", slots.Len(), text.Len(), index.Len(), memory.ErrImageMismatch), img.Close())
	}
	return &Frozen{image: img, index: index, slots: slots, text: text}, nil
}

// WriteFile writes f to path atomically; see memory.Image.WriteFile.
func (f *Frozen) WriteFile(path string) error { return f.image.WriteFile(path) }

// Close releases f's memory or mapping. f must not be used afterwards.
func (f *Frozen) Close() error { return f.image.Close() }

// Len returns the number of distinct strings.
func (f *Frozen) Len() int { return f.text.Len() }

// Text returns the string s names, read from f's memory and valid until Close.
// It panics if s is nil or past the end.
func (f *Frozen) Text(s Symbol) string { return f.text.At(int(s) - 1) }

// Lookup returns the Symbol of text, or reports false if it is absent.
func (f *Frozen) Lookup(text string) (Symbol, bool) {
	from, to := f.index.Bucket(textBytes(text))
	for i := from; i < to; i++ {
		if s := f.slots.At(i); f.Text(s) == text {
			return s, true
		}
	}
	return 0, false
}
