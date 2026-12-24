package memory

import "unsafe"

// BorrowString returns b as a string without copying, for passing a reused
// buffer to code that takes a string, such as a map lookup. The string and every
// substring of it are b itself: they are valid until b is next written, freed or
// unmapped, and reading one after that sees the new bytes or freed memory. Clone
// it with strings.Clone to keep it longer. If b is never written again the string
// is an ordinary one, which keeps b alive.
func BorrowString(b []byte) string { return unsafe.String(unsafe.SliceData(b), len(b)) }

// BorrowBytes returns the memory of elems as bytes, in the byte order of the
// machine, without copying, for bulk copies into and out of a typed slice. Both
// slices are the same memory: writing one changes the other, and the bytes are
// valid as long as elems is. T must be plain data, or BorrowBytes panics naming the
// field that holds Go pointers. Padding inside T is included and its contents are
// unspecified.
func BorrowBytes[T any](elems []T) []byte {
	mustBePlain[T]()
	var zero T
	return unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(elems))), len(elems)*int(unsafe.Sizeof(zero)))
}

func mustBePlain[T any]() {
	if err := checkType[T](); err != nil {
		panic(err.Error())
	}
}

// StringIdentity names a string by where its bytes are rather than by what they
// say, so comparing or hashing one costs the same however long the string is. It
// is comparable and may key a map. Two strings with equal identities are the same
// bytes; strings with different ones may still be equal text. reflect.DeepEqual
// agrees with ==. All empty strings share the zero StringIdentity.
//
// A StringIdentity keeps the bytes of an ordinary Go string alive, so no other
// string can take over its address while it is held. That does not extend to
// strings that borrow memory, from BorrowString, ConstString or String.String:
// their identity means nothing once that memory is written, freed or unmapped.
type StringIdentity struct {
	p unsafe.Pointer
	n int
}

// IdentityOf returns the identity of s.
func IdentityOf(s string) StringIdentity {
	if s == "" {
		return StringIdentity{}
	}
	return StringIdentity{p: unsafe.Pointer(unsafe.StringData(s)), n: len(s)}
}
