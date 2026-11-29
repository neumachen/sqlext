// Package columnerr holds the sentinel error shared by package sqlext and its
// postgres subpackage. postgres cannot import sqlext, which imports it, so the
// sentinel lives in this leaf package and both export or wrap the same
// instance: errors.Is(err, sqlext.ErrColumnType) holds for errors from either
// package.
package columnerr

import "errors"

// ErrColumnType is the value of sqlext.ErrColumnType.
var ErrColumnType = errors.New("sqlext: column value has an unexpected type")
