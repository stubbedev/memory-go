// Package swiss is the open-addressed table behind the module's hash maps:
// groups of eight slots, each with one control byte holding seven bits of the
// hash, probed a group at a time with word-at-a-time comparisons. It needs no
// stored hash and reaches a 7/8 load, so it costs one byte per slot.
package swiss

import (
	"fmt"
	"math"
	"math/bits"

	memory "github.com/stubbedev/memory-go"
)

const (
	groupSlots  = 8
	groupGrowth = 7
	lsbs        = 0x0101010101010101
	msbs        = 0x8080808080808080
	empties     = 0x8080808080808080
	ctrlEmpty   = 0x80
	ctrlDeleted = 0xfe
	h2Bits      = 7
	h2Mask      = 1<<h2Bits - 1
)

type group[S any] struct {
	ctrl  uint64
	slots [groupSlots]S
}

func matchH2(ctrl, h2 uint64) uint64 {
	x := ctrl ^ (lsbs * h2)
	return (x - lsbs) &^ x & msbs
}

func matchEmpty(ctrl uint64) uint64 { return ctrl &^ (ctrl << 6) & msbs }

func matchFree(ctrl uint64) uint64 { return ctrl & msbs }

func slotOf(match uint64) uint64 { return uint64(bits.TrailingZeros64(match)) >> 3 }

// Table is an open-addressed table of slots. It holds no Go pointers, so it may
// be stored off-heap; the allocator and the hash of a slot are passed to the calls
// that may grow it. The zero Table is empty and holds no memory. It is not safe
// for concurrent use. Pointers into it are valid until the next call that may grow
// or shrink it.
type Table[S any] struct {
	store      memory.Slice[group[S]]
	view       memory.View[group[S]]
	mask       uint64
	n          int
	growthLeft int
	mods       uint
}

func groupsFor(entries int) (int, error) {
	switch {
	case entries < 0:
		return 0, fmt.Errorf("swiss: capacity %d: %w", entries, memory.ErrNegativeLen)
	case entries > math.MaxInt/2:
		return 0, fmt.Errorf("swiss: capacity %d: %w", entries, memory.ErrTooLarge)
	case entries <= groupGrowth:
		return 1, nil
	}
	return 1 << bits.Len(uint((entries+groupGrowth-1)/groupGrowth-1)), nil
}

// Len returns the number of entries.
func (t *Table[S]) Len() int { return t.n }

func (t *Table[S]) groups() []group[S] { return t.view.Elems() }

// Reserve grows t, if needed, to hold capacity entries without growing again.
// hash must return the hash each slot was inserted under.
func (t *Table[S]) Reserve(a memory.Allocator, capacity int, hash func(*S) uint64) error {
	count, err := groupsFor(capacity)
	if err != nil {
		return err
	}
	if count <= t.store.Len() {
		return nil
	}
	return t.rehash(a, count, hash)
}

func (t *Table[S]) rehash(a memory.Allocator, count int, hash func(*S) uint64) error {
	store, err := memory.MakeSlice[group[S]](a, count)
	if err != nil {
		return err
	}
	fresh := store.Elems()
	for i := range fresh {
		fresh[i].ctrl = empties
	}
	old := t.store
	oldGroups := old.Elems()
	t.store, t.view, t.mask = store, store.View(0, count), uint64(count)-1
	t.growthLeft = count*groupGrowth - t.n
	t.mods++
	for i := range oldGroups {
		g := &oldGroups[i]
		for m := ^g.ctrl & msbs; m != 0; m &= m - 1 {
			at := slotOf(m)
			h := hash(&g.slots[at])
			into, slot := firstFree(fresh, t.mask, h)
			into.setCtrl(slot, h&h2Mask)
			into.slots[slot] = g.slots[at]
		}
	}
	return memory.FreeSlice(a, old)
}

func (g *group[S]) setCtrl(slot, value uint64) {
	shift := slot * 8
	g.ctrl = g.ctrl&^(0xff<<shift) | value<<shift
}

func firstFree[S any](groups []group[S], mask, h uint64) (*group[S], uint64) {
	at := (h >> h2Bits) & mask
	for step := uint64(1); ; step++ {
		g := &groups[at]
		if m := matchFree(g.ctrl); m != 0 {
			return g, slotOf(m)
		}
		at = (at + step) & mask
	}
}

// Find returns the slot under hash h for which eq reports true, or nil.
func (t *Table[S]) Find(h uint64, eq func(*S) bool) *S {
	g, slot := t.locate(h, eq)
	if g == nil {
		return nil
	}
	return &g.slots[slot]
}

func (t *Table[S]) locate(h uint64, eq func(*S) bool) (*group[S], uint64) {
	if t.n == 0 {
		return nil, 0
	}
	groups := t.groups()
	h2 := h & h2Mask
	at := (h >> h2Bits) & t.mask
	for step := uint64(1); ; step++ {
		g := &groups[at]
		for m := matchH2(g.ctrl, h2); m != 0; m &= m - 1 {
			slot := slotOf(m)
			if eq(&g.slots[slot]) {
				return g, slot
			}
		}
		if matchEmpty(g.ctrl) != 0 {
			return nil, 0
		}
		at = (at + step) & t.mask
	}
}

// Entry is a slot holding a comparable key and its value.
type Entry[K comparable, V any] struct {
	Key   K
	Value V
}

// FindKey is Find for an Entry table. It compares keys directly instead of calling
// a closure per candidate, which shows in the hottest lookups.
func FindKey[K comparable, V any](t *Table[Entry[K, V]], h uint64, key K) *Entry[K, V] {
	if t.n == 0 {
		return nil
	}
	groups := t.groups()
	h2 := h & h2Mask
	at := (h >> h2Bits) & t.mask
	for step := uint64(1); ; step++ {
		g := &groups[at]
		for m := matchH2(g.ctrl, h2); m != 0; m &= m - 1 {
			e := &g.slots[slotOf(m)]
			if e.Key == key {
				return e
			}
		}
		if matchEmpty(g.ctrl) != 0 {
			return nil
		}
		at = (at + step) & t.mask
	}
}

// Insert returns a slot to fill for hash h, whose key must be absent. hash
// must return the hash each slot was inserted under.
func (t *Table[S]) Insert(a memory.Allocator, h uint64, hash func(*S) uint64) (*S, error) {
	if t.store.Len() == 0 {
		if err := t.rehash(a, 1, hash); err != nil {
			return nil, err
		}
	}
	g, slot := firstFree(t.groups(), t.mask, h)
	reusesTombstone := (g.ctrl>>(slot*8))&0xff == ctrlDeleted
	if !reusesTombstone && t.growthLeft == 0 {
		if err := t.makeRoom(a, hash); err != nil {
			return nil, err
		}
		g, slot = firstFree(t.groups(), t.mask, h)
		reusesTombstone = false
	}
	if !reusesTombstone {
		t.growthLeft--
	}
	g.setCtrl(slot, h&h2Mask)
	t.n++
	t.mods++
	return &g.slots[slot], nil
}

func (t *Table[S]) makeRoom(a memory.Allocator, hash func(*S) uint64) error {
	count := t.store.Len()
	if t.n <= count*groupGrowth/2 {
		return t.rehash(a, count, hash)
	}
	return t.rehash(a, 2*count, hash)
}

// Remove deletes the slot under hash h for which eq reports true and returns
// it, or reports false.
func (t *Table[S]) Remove(h uint64, eq func(*S) bool) (S, bool) {
	var zero S
	g, slot := t.locate(h, eq)
	if g == nil {
		return zero, false
	}
	removed := g.slots[slot]
	g.slots[slot] = zero
	if matchEmpty(g.ctrl) != 0 {
		g.setCtrl(slot, ctrlEmpty)
		t.growthLeft++
	} else {
		g.setCtrl(slot, ctrlDeleted)
	}
	t.n--
	t.mods++
	return removed, true
}

// Clip shrinks the table to the smallest size that holds the current entries,
// releasing all of its memory when it is empty.
func (t *Table[S]) Clip(a memory.Allocator, hash func(*S) uint64) error {
	if t.n == 0 {
		return t.Free(a)
	}
	count, err := groupsFor(t.n)
	if err != nil {
		return err
	}
	if count >= t.store.Len() {
		return nil
	}
	return t.rehash(a, count, hash)
}

// All calls yield with every slot until it returns false. A change to the set
// of entries during the loop panics, reporting who as the modified container.
func (t *Table[S]) All(who string, yield func(*S) bool) {
	if t.n == 0 {
		return
	}
	mods := t.mods
	groups := t.groups()
	for i := range groups {
		g := &groups[i]
		for m := ^g.ctrl & msbs; m != 0; m &= m - 1 {
			if !yield(&g.slots[slotOf(m)]) {
				return
			}
			if t.mods != mods {
				panic(who + ": modified during All")
			}
		}
	}
}

// Clear removes every entry, keeping the table's memory.
func (t *Table[S]) Clear() {
	groups := t.groups()
	clear(groups)
	for i := range groups {
		groups[i].ctrl = empties
	}
	t.n, t.growthLeft = 0, len(groups)*groupGrowth
	t.mods++
}

// Free releases the table's memory, leaving it empty and ready for reuse.
func (t *Table[S]) Free(a memory.Allocator) error {
	err := memory.FreeSlice(a, t.store)
	t.store, t.view, t.mask, t.n, t.growthLeft = memory.Slice[group[S]]{}, memory.View[group[S]]{}, 0, 0, 0
	t.mods++
	return err
}

// Touch loads the group hash h probes first and returns its control word. Loads
// from several Touch calls run in parallel on an out-of-order core, so touching a
// batch before searching it turns serial cache misses into overlapping ones.
func (t *Table[S]) Touch(h uint64) uint64 {
	if t.n == 0 {
		return 0
	}
	return t.groups()[(h>>h2Bits)&t.mask].ctrl
}
