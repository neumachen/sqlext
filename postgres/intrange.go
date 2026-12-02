package postgres

import (
	"fmt"
	"strconv"
	"strings"
)

// Int4Range is a PostgreSQL int4range: the integers from an inclusive lower
// bound up to, but not including, an exclusive upper bound. Either bound may
// be omitted, independently of the other, to leave that side unbounded. This
// is the canonical form in which PostgreSQL stores and prints every
// int4range, so an Int4Range holds each range in exactly one way and ==
// compares ranges.
//
// The zero Int4Range is the empty range, which contains no integers. It is a
// valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL. The
// empty range is also distinct from the fully unbounded range, which has
// neither bound and contains every integer. Build any other range with
// NewInt4Range.
//
// The upper bound is exclusive because that is the only form PostgreSQL can
// store for every finite range it accepts. PostgreSQL turns an inclusive
// upper bound into the exclusive bound of the next integer, and so rejects
// with "integer out of range" any range whose inclusive upper bound is
// math.MaxInt32: the next integer is not an int4. A range that ends with
// math.MaxInt32 therefore has no finite upper bound; omit the upper bound to
// include it, as PostgreSQL does in [2147483647,). Int4Range never turns a
// finite bound into an omitted one, or the reverse. Int4Range has no range
// operators; compute them in SQL.
type Int4Range struct {
	r integerRange[int32]
}

// Int8Range is a PostgreSQL int8range, the int64 counterpart of Int4Range,
// which describes both. A range that ends with math.MaxInt64 has no finite
// upper bound; omit the upper bound to include it, as PostgreSQL does in
// [9223372036854775807,).
type Int8Range struct {
	r integerRange[int64]
}

// NewInt4Range returns the range of the integers from lower, inclusive, up to
// upper, exclusive. A nil lower or upper omits that bound, leaving the range
// unbounded on that side, so NewInt4Range(nil, nil) is the fully unbounded
// range. The bounds are copied. Equal bounds return the empty range, the zero
// Int4Range, as PostgreSQL does for [n,n). A lower bound after the upper
// bound returns an error wrapping sqlext.ErrColumnType. The error does not
// quote the input.
//
// To include a last integer n, pass n+1 as upper. math.MaxInt32 has no
// successor; omit upper to include it. See Int4Range.
func NewInt4Range(lower, upper *int32) (Int4Range, error) {
	r, ok := newIntegerRange(lower, upper)
	if !ok {
		return Int4Range{}, fmt.Errorf("%w: Int4Range lower bound is after its upper bound", errColumnType)
	}
	return Int4Range{r: r}, nil
}

// NewInt8Range is NewInt4Range for an Int8Range. math.MaxInt64 has no
// successor; omit upper to include it.
func NewInt8Range(lower, upper *int64) (Int8Range, error) {
	r, ok := newIntegerRange(lower, upper)
	if !ok {
		return Int8Range{}, fmt.Errorf("%w: Int8Range lower bound is after its upper bound", errColumnType)
	}
	return Int8Range{r: r}, nil
}

// IsEmpty reports whether i is the empty range, which contains no integers.
func (i Int4Range) IsEmpty() bool {
	return !i.r.nonEmpty
}

// Lower returns the inclusive lower bound of i and true, or 0 and false when
// i has none: when i is unbounded below or empty.
func (i Int4Range) Lower() (int32, bool) {
	return i.r.lower, i.r.hasLower
}

// Upper returns the exclusive upper bound of i and true, or 0 and false when
// i has none: when i is unbounded above or empty.
func (i Int4Range) Upper() (int32, bool) {
	return i.r.upper, i.r.hasUpper
}

// IsEmpty reports whether i is the empty range, which contains no integers.
func (i Int8Range) IsEmpty() bool {
	return !i.r.nonEmpty
}

// Lower returns the inclusive lower bound of i and true, or 0 and false when
// i has none: when i is unbounded below or empty.
func (i Int8Range) Lower() (int64, bool) {
	return i.r.lower, i.r.hasLower
}

// Upper returns the exclusive upper bound of i and true, or 0 and false when
// i has none: when i is unbounded above or empty.
func (i Int8Range) Upper() (int64, bool) {
	return i.r.upper, i.r.hasUpper
}

// ScanInt4Range sets *dst from src, a value a driver returns for an int4range
// column. It accepts an Int4Range, or int4range text as a string or []byte,
// the form in which lib/pq returns int4range columns, and what an
// int4range::text projection returns. The text is what PostgreSQL prints for
// an int4range, which is always canonical: "empty"; or "[" and an inclusive
// lower bound, or "(" where there is none, then a comma, an exclusive upper
// bound, if any, and ")". A bound is base-10 digits, with a leading - for a
// negative value and no other sign, leading zero, quote or white space, as
// PostgreSQL prints an integer, such as "[1,10)", "[-2147483648,0)",
// "(,10)", "[2147483647,)" or "(,)".
//
// Text PostgreSQL accepts as input but never prints is rejected rather than
// canonicalized: an inclusive upper bound, such as "[1,9]"; an exclusive
// lower bound; equal or reversed bounds; signs, leading zeros, quotes and
// white space; and "empty" in another letter case. PostgreSQL never prints
// such text for an int4range column, so ScanInt4Range does not guess at its
// meaning, and canonicalizing an inclusive upper bound of math.MaxInt32 would
// need an integer after it, which is not an int32; Int4Range explains why
// such a range has no finite upper bound. Also rejected are bounds outside
// the range of int32, such as those of an int8range; any other text; and any
// other type, including Int8Range and int64. The empty range, the zero
// Int4Range, is a valid value.
//
// Every Int4Range is canonical, so an exact source needs no check.
//
// A nil src is rejected: the caller handles SQL NULL, as sqlext.ColumnValue
// does. *dst is set only on success, dst must not be nil, and errors wrap
// sqlext.ErrColumnType and do not quote the text.
func ScanInt4Range(dst *Int4Range, src any) error {
	if s, ok := src.(Int4Range); ok {
		*dst = s
		return nil
	}
	r, err := scanIntegerRange[int32](src, *dst, "int4range")
	if err != nil {
		return err
	}
	*dst = Int4Range{r: r}
	return nil
}

// ScanInt8Range is ScanInt4Range for an int8range column, with bounds in the
// range of int64. An int4range prints the same way, so ScanInt8Range also
// reads int4range text. An Int4Range source is rejected by type.
func ScanInt8Range(dst *Int8Range, src any) error {
	if s, ok := src.(Int8Range); ok {
		*dst = s
		return nil
	}
	r, err := scanIntegerRange[int64](src, *dst, "int8range")
	if err != nil {
		return err
	}
	*dst = Int8Range{r: r}
	return nil
}

// FormatInt4Range returns r as PostgreSQL prints an int4range, the text
// sqlext.ColumnValue.DriverValue sends for an Int4Range and the text
// ScanInt4Range reads: "empty", or "[" and the lower bound, or "(" when there
// is none, then a comma, the upper bound, if any, and ")", such as "[1,10)",
// "(,10)", "[2147483647,)" or "(,)". Cast the parameter explicitly in the
// statement, as in @seats::int4range; without a cast PostgreSQL infers the
// parameter type from its context, which may be text. The zero Int4Range is
// the empty range and returns "empty".
func FormatInt4Range(r Int4Range) string {
	return formatIntegerRange(r.r)
}

// FormatInt8Range is FormatInt4Range for an Int8Range. Cast the parameter
// explicitly in the statement, as in @ids::int8range.
func FormatInt8Range(r Int8Range) string {
	return formatIntegerRange(r.r)
}

// integerRange holds the bounds of an Int4Range or Int8Range, which differ
// only in the type of their bounds and in their names.
type integerRange[T int32 | int64] struct {
	lower    T
	upper    T
	hasLower bool
	hasUpper bool
	// nonEmpty is false for the empty range, so that the zero range is empty.
	// The bound fields are zero whenever it is false.
	nonEmpty bool
}

// newIntegerRange returns the range from lower, inclusive, to upper,
// exclusive, with nil for an omitted bound, and the empty range for equal
// bounds. It reports false for reversed bounds, for which the caller returns
// an error naming its type.
func newIntegerRange[T int32 | int64](lower, upper *T) (integerRange[T], bool) {
	r := integerRange[T]{nonEmpty: true}
	if lower != nil {
		r.lower, r.hasLower = *lower, true
	}
	if upper != nil {
		r.upper, r.hasUpper = *upper, true
	}
	if r.hasLower && r.hasUpper {
		switch {
		case r.lower == r.upper:
			return integerRange[T]{}, true
		case r.lower > r.upper:
			return integerRange[T]{}, false
		}
	}
	return r, true
}

// scanIntegerRange reads the text of a string or []byte src, and rejects any
// other type with an error naming want. pgType names the PostgreSQL type in
// the error for text that is not canonical.
func scanIntegerRange[T int32 | int64](src, want any, pgType string) (integerRange[T], error) {
	var text string
	switch s := src.(type) {
	case string:
		text = s
	case []byte:
		text = string(s)
	default:
		return integerRange[T]{}, columnTypeError(src, want)
	}
	r, ok := parseIntegerRange[T](text)
	if !ok {
		return integerRange[T]{}, fmt.Errorf("%w: %T is not canonical %s text", errColumnType, src, pgType)
	}
	return r, nil
}

// formatIntegerRange returns r as PostgreSQL prints an int4range or
// int8range. PostgreSQL quotes no integer bound, since none contains white
// space or punctuation.
func formatIntegerRange[T int32 | int64](r integerRange[T]) string {
	if !r.nonEmpty {
		return emptyRangeText
	}
	var b strings.Builder
	if r.hasLower {
		b.WriteByte('[')
		b.WriteString(strconv.FormatInt(int64(r.lower), 10))
	} else {
		b.WriteByte(rangeOmittedLower)
	}
	b.WriteByte(',')
	if r.hasUpper {
		b.WriteString(strconv.FormatInt(int64(r.upper), 10))
	}
	b.WriteByte(')')
	return b.String()
}

// parseIntegerRange reads only the text formatIntegerRange returns, which is
// how PostgreSQL prints an int4range or int8range. Everything PostgreSQL
// accepts as input but never prints is rejected: an inclusive upper bound, an
// exclusive lower bound, bounds that are equal or reversed, bounds outside
// the range of T, and any text that is not exactly what PostgreSQL prints for
// a bound or for the empty range.
func parseIntegerRange[T int32 | int64](text string) (integerRange[T], bool) {
	if text == emptyRangeText {
		return integerRange[T]{}, true
	}
	body, ok := strings.CutSuffix(text, ")")
	if !ok || body == "" {
		return integerRange[T]{}, false
	}
	// Integer text holds no comma, so the first comma separates the bounds,
	// and a second one fails parseIntegerRangeBound.
	lowerText, upperText, ok := strings.Cut(body[1:], ",")
	if !ok {
		return integerRange[T]{}, false
	}
	// PostgreSQL prints "[" before a lower bound and "(" where there is none.
	open := byte('[')
	if lowerText == "" {
		open = rangeOmittedLower
	}
	lower, okLower := parseIntegerRangeBound[T](lowerText)
	upper, okUpper := parseIntegerRangeBound[T](upperText)
	if body[0] != open || !okLower || !okUpper {
		return integerRange[T]{}, false
	}
	r, ok := newIntegerRange(lower, upper)
	// PostgreSQL prints a range with equal bounds as empty.
	if !ok || !r.nonEmpty {
		return integerRange[T]{}, false
	}
	return r, true
}

// parseIntegerRangeBound returns nil for an omitted bound, which is empty
// text. It accepts only the text int4out and int8out print: strconv.ParseInt
// also accepts a + sign and leading zeros, so the value must format back to
// the same text, and it must fit in T.
func parseIntegerRangeBound[T int32 | int64](text string) (*T, bool) {
	if text == "" {
		return nil, true
	}
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil || strconv.FormatInt(n, 10) != text {
		return nil, false
	}
	v := T(n)
	if int64(v) != n {
		return nil, false
	}
	return &v, true
}
