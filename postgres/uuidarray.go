package postgres

import "github.com/google/uuid"

// canonicalUUIDLength is the length of "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx".
const canonicalUUIDLength = 36

// UUIDArray is a one-dimensional PostgreSQL uuid[] with the default lower
// bound of 1, the arrays that ARRAY[...] and '{...}' build. Each element is a
// uuid.UUID or NULL.
//
// A UUIDArray cannot be changed after it is built: NewUUIDArray and
// NewUUIDArrayWithNulls copy their arguments and keep no reference to them,
// so a UUIDArray shares no memory a caller can modify, and copies of it may be
// used concurrently. reflect.DeepEqual compares UUIDArrays by their elements.
//
// The zero UUIDArray is the empty array, '{}', which has no elements. It is a
// valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL. A NULL
// element is different from both: At reports it apart from uuid.Nil, the
// all-zero UUID, which is an element like any other.
//
// UUIDArray holds no other dimensions or lower bounds: ScanUUIDArray rejects
// them rather than flattening or renumbering the array.
type UUIDArray struct {
	elems arrayElements[uuid.UUID]
}

// NewUUIDArray returns the array of elems, none of them NULL. It copies elems;
// NewUUIDArray() returns the empty array, the zero UUIDArray.
func NewUUIDArray(elems ...uuid.UUID) UUIDArray {
	return UUIDArray{elems: newArrayElements(elems)}
}

// NewUUIDArrayWithNulls returns the array of elems with a NULL element for
// each nil pointer. It copies the UUIDs and keeps no pointer. Without nil
// pointers the result equals NewUUIDArray with the same UUIDs.
func NewUUIDArrayWithNulls(elems []*uuid.UUID) UUIDArray {
	return UUIDArray{elems: newArrayElementsWithNulls(elems)}
}

// Len returns the number of elements in u, NULL elements included.
func (u UUIDArray) Len() int {
	return u.elems.len()
}

// At returns element i of u, counted from 0, and true, or uuid.Nil and false
// when the element is NULL. At panics if i is out of range, as indexing a
// slice does. PostgreSQL numbers the same element i+1.
func (u UUIDArray) At(i int) (uuid.UUID, bool) {
	return u.elems.at(i)
}

// ScanUUIDArray sets *dst from src, a value a driver returns for a uuid[]
// column. It accepts a UUIDArray, or array text as a string or []byte, the
// form in which lib/pq returns uuid[] columns, and what a uuid[]::text
// projection returns. The text is what PostgreSQL prints for a
// one-dimensional array with a lower bound of 1: "{}" for the empty array, or
// the elements in braces, separated by commas, with NULL for a NULL element.
// An element is a UUID in the canonical form PostgreSQL prints, lower-case
// hex digits in groups of 8, 4, 4, 4 and 12 separated by hyphens, such as
// {6ba7b810-9dad-11d1-80b4-00c04fd430c8,NULL}.
//
// Other UUID text, which PostgreSQL accepts as input but never prints, is
// rejected rather than interpreted: upper-case digits, braces, a "urn:uuid:"
// prefix, other hyphenation, quotes and white space. Also rejected are a
// dimension decoration such as "[0:0]={...}", which PostgreSQL prints for
// arrays whose lower bound is not 1, nested braces, as for an array of more
// than one dimension, empty text, any other text, and any other type,
// including []uuid.UUID.
//
// A nil src is rejected: the caller handles SQL NULL, as sqlext.ColumnValue
// does. *dst is set only on success, dst must not be nil, and errors wrap
// sqlext.ErrColumnType and do not quote the text. Every UUIDArray is valid,
// so an exact source needs no check.
func ScanUUIDArray(dst *UUIDArray, src any) error {
	if s, ok := src.(UUIDArray); ok {
		*dst = s
		return nil
	}
	text, ok := arrayText(src)
	if !ok {
		return columnTypeError(src, *dst)
	}
	elems, ok := parseArray(text, parseUUIDElement)
	if !ok {
		return arrayTextError(src, "uuid[]")
	}
	dst.elems = elems
	return nil
}

// FormatUUIDArray returns a as PostgreSQL prints a uuid[], the text
// sqlext.ColumnValue.DriverValue sends for a UUIDArray and the text
// ScanUUIDArray reads; see ScanUUIDArray for its form. The zero UUIDArray, the
// empty array, returns "{}". Cast the parameter explicitly in the statement,
// as in @ids::uuid[]; without a cast PostgreSQL infers the parameter type
// from its context, which may be text.
func FormatUUIDArray(a UUIDArray) string {
	return formatArray(a.elems, formatUUIDElement)
}

// parseUUIDElement accepts only the text uuid_out prints. uuid.Parse also
// accepts upper-case digits and, at other lengths, braces, a "urn:uuid:"
// prefix and no hyphens, so the length is checked first and the UUID must
// format back to the same text.
func parseUUIDElement(text string) (uuid.UUID, bool) {
	if len(text) != canonicalUUIDLength {
		return uuid.UUID{}, false
	}
	id, err := uuid.Parse(text)
	if err != nil {
		return uuid.UUID{}, false
	}
	return id, id.String() == text
}

func formatUUIDElement(id uuid.UUID) string {
	return id.String()
}
