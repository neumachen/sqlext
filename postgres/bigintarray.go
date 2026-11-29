package postgres

import "strconv"

// BigIntArray is a one-dimensional PostgreSQL bigint[] with the default lower
// bound of 1, the arrays that ARRAY[...] and '{...}' build. Each element is an
// int64, which holds the full range of bigint, or NULL.
//
// A BigIntArray cannot be changed after it is built: NewBigIntArray and
// NewBigIntArrayWithNulls copy their arguments and keep no reference to them,
// so a BigIntArray shares no memory a caller can modify, and copies of it may
// be used concurrently. reflect.DeepEqual compares BigIntArrays by their
// elements.
//
// The zero BigIntArray is the empty array, '{}', which has no elements. It is
// a valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL. A
// NULL element is different from both: At reports it apart from 0, which is an
// element like any other.
//
// BigIntArray holds no other dimensions or lower bounds: ScanBigIntArray
// rejects them rather than flattening or renumbering the array.
type BigIntArray struct {
	elems arrayElements[int64]
}

// NewBigIntArray returns the array of elems, none of them NULL. It copies
// elems; NewBigIntArray() returns the empty array, the zero BigIntArray.
func NewBigIntArray(elems ...int64) BigIntArray {
	return BigIntArray{elems: newArrayElements(elems)}
}

// NewBigIntArrayWithNulls returns the array of elems with a NULL element for
// each nil pointer. It copies the values and keeps no pointer. Without nil
// pointers the result equals NewBigIntArray with the same values.
func NewBigIntArrayWithNulls(elems []*int64) BigIntArray {
	return BigIntArray{elems: newArrayElementsWithNulls(elems)}
}

// Len returns the number of elements in a, NULL elements included.
func (a BigIntArray) Len() int {
	return a.elems.len()
}

// At returns element i of a, counted from 0, and true, or 0 and false when the
// element is NULL. At panics if i is out of range, as indexing a slice does.
// PostgreSQL numbers the same element i+1.
func (a BigIntArray) At(i int) (int64, bool) {
	return a.elems.at(i)
}

// ScanBigIntArray sets *dst from src, a value a driver returns for a bigint[]
// column. It accepts a BigIntArray, or array text as a string or []byte, the
// form in which lib/pq returns bigint[] columns, and what a bigint[]::text
// projection returns. The text is what PostgreSQL prints for a
// one-dimensional array with a lower bound of 1: "{}" for the empty array, or
// the elements in braces, separated by commas, with NULL for a NULL element,
// such as {-9223372036854775808,0,NULL,9223372036854775807}. An element is
// base-10 digits, with a leading - for a negative value and no other sign,
// leading zero, quote or white space, as PostgreSQL prints a bigint.
//
// Text PostgreSQL accepts as input but never prints is rejected rather than
// interpreted, such as {+1}, {007}, {"1"} or { 1}, and so are elements
// outside the range of int64. Also rejected are a dimension decoration such
// as "[0:1]={1,2}", which PostgreSQL prints for arrays whose lower bound is
// not 1, nested braces, as for an array of more than one dimension, empty
// text, any other text, and any other type, including []int64. The integer
// arrays smallint[] and integer[] print the same way, so ScanBigIntArray also
// reads them.
//
// A nil src is rejected: the caller handles SQL NULL, as sqlext.ColumnValue
// does. *dst is set only on success, dst must not be nil, and errors wrap
// sqlext.ErrColumnType and do not quote the text. Every BigIntArray is valid,
// so an exact source needs no check.
func ScanBigIntArray(dst *BigIntArray, src any) error {
	if s, ok := src.(BigIntArray); ok {
		*dst = s
		return nil
	}
	text, ok := arrayText(src)
	if !ok {
		return columnTypeError(src, *dst)
	}
	elems, ok := parseArray(text, parseBigIntElement)
	if !ok {
		return arrayTextError(src, "bigint[]")
	}
	dst.elems = elems
	return nil
}

// FormatBigIntArray returns a as PostgreSQL prints a bigint[], the text
// sqlext.ColumnValue.DriverValue sends for a BigIntArray and the text
// ScanBigIntArray reads; see ScanBigIntArray for its form. The zero
// BigIntArray, the empty array, returns "{}". Cast the parameter explicitly
// in the statement, as in @ids::bigint[]; without a cast PostgreSQL infers the
// parameter type from its context, which may be text.
func FormatBigIntArray(a BigIntArray) string {
	return formatArray(a.elems, formatBigIntElement)
}

// parseBigIntElement accepts only the text int8out prints. strconv.ParseInt
// also accepts a + sign and leading zeros, so the value must format back to
// the same text.
func parseBigIntElement(text string) (int64, bool) {
	n, err := strconv.ParseInt(text, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, strconv.FormatInt(n, 10) == text
}

func formatBigIntElement(n int64) string {
	return strconv.FormatInt(n, 10)
}
