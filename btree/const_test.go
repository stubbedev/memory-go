package btree_test

import "github.com/stubbedev/memory-go/btree"

var _ btree.Const[int, int] = (*btree.Tree[int, int])(nil)
