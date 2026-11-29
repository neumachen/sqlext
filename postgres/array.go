package postgres

import (
	"fmt"
	"slices"
	"strings"
)

// The array types, TextArray, BigIntArray and UUIDArray, share the framing of
// PostgreSQL array text and differ only in how they read and write a single
// element. Each type has its own element codec, so there is no registry of
// element types and no array type for elements this package does not hold.

const (
	// emptyArrayText is how PostgreSQL prints an array without elements.
	emptyArrayText = "{}"
	// arrayNullText is how PostgreSQL prints a NULL element: unquoted, in
	// upper case. A string element that reads as NULL in any letter case is
	// quoted instead.
	arrayNullText = "NULL"
	// arrayDelimiter separates elements. PostgreSQL uses a comma for every
	// element type this package holds; only box uses another delimiter.
	arrayDelimiter = ','
	// arrayQuote encloses an element that needs quoting, and arrayEscape
	// precedes a quote or backslash inside one.
	arrayQuote  = '"'
	arrayEscape = '\\'
	// arraySpecialChars are the bytes that make array_out quote an element:
	// quotes, backslashes, braces, the delimiter and the white space that
	// array_in would otherwise trim.
	arraySpecialChars = "\"\\{}, \t\n\r\v\f"
)

// arrayElements holds the elements of an array value. Its slices are never
// modified after construction and never shared with callers, so array values
// may be copied and used concurrently.
//
// Each array has exactly one representation, so that reflect.DeepEqual, which
// tests and callers use to compare arrays, compares their elements: both
// slices are nil for the empty array, null is nil unless some element is
// NULL, and a NULL element holds the zero value.
type arrayElements[E any] struct {
	values []E
	null   []bool
}

// newArrayElements returns an array of values, none of them NULL. It copies
// values, so later changes by the caller do not reach the array.
func newArrayElements[E any](values []E) arrayElements[E] {
	if len(values) == 0 {
		return arrayElements[E]{}
	}
	return arrayElements[E]{values: slices.Clone(values)}
}

// newArrayElementsWithNulls returns an array with a NULL element for every nil
// pointer. It copies the values the pointers refer to and keeps no pointer.
func newArrayElementsWithNulls[E any](elems []*E) arrayElements[E] {
	if len(elems) == 0 {
		return arrayElements[E]{}
	}
	a := arrayElements[E]{values: make([]E, len(elems))}
	for i, elem := range elems {
		if elem != nil {
			a.values[i] = *elem
			continue
		}
		if a.null == nil {
			a.null = make([]bool, len(elems))
		}
		a.null[i] = true
	}
	return a
}

func (a arrayElements[E]) len() int {
	return len(a.values)
}

// at indexes values first, so that an index out of range panics as it does for
// a slice, and is never reported as a NULL element.
func (a arrayElements[E]) at(i int) (E, bool) {
	value := a.values[i]
	return value, len(a.null) == 0 || !a.null[i]
}

// formatArray returns a as array_out prints it: "{}" when a has no elements,
// otherwise the elements in braces, separated by commas, with NULL for a NULL
// element and every other element quoted exactly when array_out quotes it.
func formatArray[E any](a arrayElements[E], format func(E) string) string {
	if a.len() == 0 {
		return emptyArrayText
	}
	var b strings.Builder
	b.WriteByte('{')
	for i := range a.values {
		if i > 0 {
			b.WriteByte(arrayDelimiter)
		}
		value, ok := a.at(i)
		if !ok {
			b.WriteString(arrayNullText)
			continue
		}
		writeArrayElement(&b, format(value))
	}
	b.WriteByte('}')
	return b.String()
}

func writeArrayElement(b *strings.Builder, text string) {
	if !arrayElementNeedsQuotes(text) {
		b.WriteString(text)
		return
	}
	b.WriteByte(arrayQuote)
	for i := range len(text) {
		if c := text[i]; c == arrayQuote || c == arrayEscape {
			b.WriteByte(arrayEscape)
		}
		b.WriteByte(text[i])
	}
	b.WriteByte(arrayQuote)
}

// arrayElementNeedsQuotes reports whether array_out quotes an element with
// this text: when it is empty, reads as NULL in any letter case, or contains
// one of arraySpecialChars. The letter case comparison is ASCII-only, as in
// PostgreSQL, and a non-ASCII rune cannot make four bytes equal "NULL".
func arrayElementNeedsQuotes(text string) bool {
	return text == "" || (len(text) == len(arrayNullText) && strings.EqualFold(text, arrayNullText)) ||
		strings.ContainsAny(text, arraySpecialChars)
}

// arrayText returns the text of an array source: lib/pq returns array columns
// as text in a []byte, and an array::text projection as text. Converting a
// []byte copies it, so nothing parsed from it shares the driver's buffer.
func arrayText(src any) (string, bool) {
	switch s := src.(type) {
	case string:
		return s, true
	case []byte:
		return string(s), true
	}
	return "", false
}

// arrayTextError reports text that is not one-dimensional array text of the
// element type named by typeName. It does not quote the text.
func arrayTextError(src any, typeName string) error {
	return fmt.Errorf("%w: %T is not one-dimensional %s text with a lower bound of 1", errColumnType, src, typeName)
}

// parseArray reads only the text formatArray returns, which is how array_out
// prints a one-dimensional array with the default lower bound of 1, and
// parses each element that is not NULL with parse. Everything else is
// rejected rather than interpreted: a dimension decoration such as
// "[0:1]={a,b}", which array_out prints for any other lower bound; nested
// braces, as for more than one dimension; white space outside quotes; empty
// elements; quotes around an element that array_out would not quote, and
// none around one it would; escapes other than \" and \\; and NULL in any
// letter case other than upper case. Text that passes is exactly what
// formatArray returns for the result.
func parseArray[E any](text string, parse func(string) (E, bool)) (arrayElements[E], bool) {
	body, ok := strings.CutPrefix(text, "{")
	if !ok {
		return arrayElements[E]{}, false
	}
	if body, ok = strings.CutSuffix(body, "}"); !ok {
		return arrayElements[E]{}, false
	}
	if body == "" {
		return arrayElements[E]{}, true
	}
	var values []E
	var null []bool
	for {
		elem, quoted, rest, ok := nextArrayElement(body)
		if !ok {
			return arrayElements[E]{}, false
		}
		var value E
		if !quoted && elem == arrayNullText {
			if null == nil {
				null = make([]bool, len(values), cap(values))
			}
			null = append(null, true)
		} else {
			if value, ok = parse(elem); !ok {
				return arrayElements[E]{}, false
			}
			if null != nil {
				null = append(null, false)
			}
		}
		values = append(values, value)
		if rest == "" {
			return arrayElements[E]{values: values, null: null}, true
		}
		// rest starts with the delimiter, and an element must follow it.
		body = rest[1:]
	}
}

// nextArrayElement reads the element at the start of body and returns its
// unescaped text, whether it was quoted, and the rest of body, which is empty
// or starts with the delimiter. It reports false for an element that
// array_out would not print as it appears.
func nextArrayElement(body string) (elem string, quoted bool, rest string, ok bool) {
	if body == "" || body[0] != arrayQuote {
		end := strings.IndexByte(body, arrayDelimiter)
		if end < 0 {
			end = len(body)
		}
		elem, rest = body[:end], body[end:]
		// NULL is unquoted only for a NULL element; every other element that
		// needs quotes, including an empty one, must have them.
		if elem != arrayNullText && arrayElementNeedsQuotes(elem) {
			return "", false, "", false
		}
		return elem, false, rest, true
	}
	var b strings.Builder
	for i := 1; i < len(body); i++ {
		switch c := body[i]; c {
		case arrayEscape:
			i++
			if i == len(body) || (body[i] != arrayQuote && body[i] != arrayEscape) {
				return "", false, "", false
			}
			b.WriteByte(body[i])
		case arrayQuote:
			elem, rest = b.String(), body[i+1:]
			if (rest != "" && rest[0] != arrayDelimiter) || !arrayElementNeedsQuotes(elem) {
				return "", false, "", false
			}
			return elem, true, rest, true
		default:
			b.WriteByte(c)
		}
	}
	// The closing quote is missing.
	return "", false, "", false
}
