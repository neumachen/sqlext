// Package postgres holds the value types for PostgreSQL columns that have no
// exact Go counterpart, Date, Time, Timestamp, TimestampTZ, Interval,
// DateRange, TimestampRange, TimestampTZRange, Int4Range, Int8Range,
// NumericRange, CIDR, and the one-dimensional arrays TextArray, BigIntArray
// and UUIDArray, and the text codecs that read and write them and the inet
// text of a netip.Prefix.
//
// The types are members of sqlext.ColumnType: bind and scan them through
// package sqlext, as with any other member, and send them as query arguments
// with sqlext.ColumnValue.DriverValue. sqlext converts each of them, and
// netip.Prefix, with the Scan and Format functions of this package named
// after the type, such as ScanDate and FormatDate, whose documentation lists
// the sources each accepts and the text each sends. The types do not
// implement sql.Scanner or driver.Valuer, so they reach the database only
// through those explicit conversions.
//
// This package does not import sqlext, which imports it. Every error it
// returns for a rejected value wraps the same sentinel as
// sqlext.ErrColumnType, so errors.Is(err, sqlext.ErrColumnType) reports it.
package postgres

import (
	"fmt"

	"github.com/neumachen/sqlext/internal/columnerr"
)

// errColumnType is sqlext.ErrColumnType, shared through a leaf package so that
// this package need not import sqlext.
var errColumnType = columnerr.ErrColumnType

func columnTypeError(src, want any) error {
	return fmt.Errorf("%w: got %T, want %T", errColumnType, src, want)
}
