package postgres

// TextArray is a one-dimensional PostgreSQL text[] with the default lower
// bound of 1, the arrays that ARRAY[...] and '{...}' build. Each element is a
// string or NULL.
//
// A TextArray cannot be changed after it is built: NewTextArray and
// NewTextArrayWithNulls copy their arguments and keep no reference to them,
// so a TextArray shares no memory a caller can modify, and copies of it may be
// used concurrently. reflect.DeepEqual compares TextArrays by their elements.
//
// The zero TextArray is the empty array, '{}', which has no elements. It is a
// valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL. A NULL
// element is different from both: At reports it apart from the empty string
// and from the string "NULL", which are elements like any other.
//
// TextArray holds no other dimensions or lower bounds: ScanTextArray rejects
// them rather than flattening or renumbering the array.
type TextArray struct {
	elems arrayElements[string]
}

// NewTextArray returns the array of elems, none of them NULL. It copies elems;
// NewTextArray() returns the empty array, the zero TextArray.
//
// The elements are not validated: PostgreSQL rejects text that contains a NUL
// byte or that is not valid in the database encoding.
func NewTextArray(elems ...string) TextArray {
	return TextArray{elems: newArrayElements(elems)}
}

// NewTextArrayWithNulls returns the array of elems with a NULL element for
// each nil pointer. It copies the strings and keeps no pointer. Without nil
// pointers the result equals NewTextArray with the same strings.
func NewTextArrayWithNulls(elems []*string) TextArray {
	return TextArray{elems: newArrayElementsWithNulls(elems)}
}

// Len returns the number of elements in a, NULL elements included.
func (a TextArray) Len() int {
	return a.elems.len()
}

// At returns element i of a, counted from 0, and true, or the empty string and
// false when the element is NULL. At panics if i is out of range, as indexing
// a slice does. PostgreSQL numbers the same element i+1.
func (a TextArray) At(i int) (string, bool) {
	return a.elems.at(i)
}

// ScanTextArray sets *dst from src, a value a driver returns for a text[]
// column. It accepts a TextArray, or array text as a string or []byte, the
// form in which lib/pq returns text[] columns, and what a text[]::text
// projection returns. The text is what PostgreSQL prints for a
// one-dimensional array with a lower bound of 1: "{}" for the empty array, or
// the elements in braces, separated by commas, with NULL for a NULL element.
// An element is in double quotes, with \ before each " and \ in it, exactly
// when PostgreSQL quotes it: when it is empty, reads as NULL in any letter
// case, or contains a quote, backslash, brace, comma or white space, such as
// {plain,"","NULL","a,b","say \"hi\""}.
//
// Text PostgreSQL accepts as input but never prints is rejected rather than
// interpreted, so that only one text reads as each array: white space
// outside quotes, quotes PostgreSQL would not print, other escapes, and an
// unquoted NULL in another letter case. Also rejected are a dimension
// decoration such as "[0:1]={a,b}", which PostgreSQL prints for arrays whose
// lower bound is not 1, nested braces, as for an array of more than one
// dimension, empty text, any other text, and any other type, including
// []string. Text of other array types prints the same way, so ScanTextArray
// also reads, for example, a varchar[] column.
//
// A nil src is rejected: the caller handles SQL NULL, as sqlext.ColumnValue
// does. *dst is set only on success, dst must not be nil, and errors wrap
// sqlext.ErrColumnType and do not quote the text. Every TextArray is valid,
// so an exact source needs no check.
func ScanTextArray(dst *TextArray, src any) error {
	if s, ok := src.(TextArray); ok {
		*dst = s
		return nil
	}
	text, ok := arrayText(src)
	if !ok {
		return columnTypeError(src, *dst)
	}
	elems, ok := parseArray(text, parseTextElement)
	if !ok {
		return arrayTextError(src, "text[]")
	}
	dst.elems = elems
	return nil
}

// FormatTextArray returns a as PostgreSQL prints a text[], the text
// sqlext.ColumnValue.DriverValue sends for a TextArray and the text
// ScanTextArray reads; see ScanTextArray for its form. The zero TextArray, the
// empty array, returns "{}". Cast the parameter explicitly in the statement,
// as in @tags::text[]; without a cast PostgreSQL infers the parameter type
// from its context, which may be text.
func FormatTextArray(a TextArray) string {
	return formatArray(a.elems, formatTextElement)
}

// parseTextElement accepts any element: parseArray has already checked its
// quoting, and text has no other form.
func parseTextElement(text string) (string, bool) {
	return text, true
}

func formatTextElement(s string) string {
	return s
}
