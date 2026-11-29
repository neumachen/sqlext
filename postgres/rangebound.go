package postgres

import "strings"

// RangeBound is a finite bound of a PostgreSQL range over a continuous type,
// such as the bounds of a TimestampRange: a value, and whether the range
// includes that value. An omitted bound, which leaves a range unbounded on
// that side, is not a RangeBound: the range constructors take a nil
// *RangeBound for it, and the accessors report it with false. PostgreSQL
// keeps no inclusive flag for an omitted bound, so neither does a range.
//
// RangeBound is plain data; the range constructors check its Value.
type RangeBound[T comparable] struct {
	Value     T
	Inclusive bool
}

const (
	// emptyRangeText is how PostgreSQL prints the empty range of any type.
	emptyRangeText = "empty"
	// rangeQuote encloses a bound that PostgreSQL quotes: range_out quotes a
	// bound whose text contains white space, which every ISO timestamp does.
	rangeQuote = `"`
	// rangeOmittedLower and rangeOmittedUpper are how PostgreSQL brackets an
	// omitted bound: always exclusive, whatever the input said.
	rangeOmittedLower = '('
	rangeOmittedUpper = ')'
)

// formatQuotedRange returns a non-empty range as PostgreSQL prints a range
// whose bound text always contains white space, so that every finite bound is
// quoted: the bracket of the lower bound, "[" when it is inclusive and "("
// when it is exclusive or omitted, the quoted lower bound, if any, a comma,
// the quoted upper bound, if any, and "]" or ")" by the same rule. A nil
// bound is omitted.
func formatQuotedRange[T comparable](lower, upper *RangeBound[T], formatValue func(T) string) string {
	var b strings.Builder
	if lower != nil && lower.Inclusive {
		b.WriteByte('[')
	} else {
		b.WriteByte(rangeOmittedLower)
	}
	if lower != nil {
		b.WriteString(rangeQuote + formatValue(lower.Value) + rangeQuote)
	}
	b.WriteByte(',')
	if upper != nil {
		b.WriteString(rangeQuote + formatValue(upper.Value) + rangeQuote)
	}
	if upper != nil && upper.Inclusive {
		b.WriteByte(']')
	} else {
		b.WriteByte(rangeOmittedUpper)
	}
	return b.String()
}

// parseQuotedRange reads only the text formatQuotedRange returns for a
// non-empty range, and returns its bounds, nil where a bound is omitted. It
// rejects what PostgreSQL accepts as input but never prints: an inclusive
// bracket on an omitted bound, unquoted or partly quoted bounds, escapes,
// white space outside the quotes and "empty", which the caller handles. It
// does not compare the bounds; the caller's constructor does.
func parseQuotedRange[T comparable](text string, parseValue func(string) (T, bool)) (lower, upper *RangeBound[T], ok bool) {
	if len(text) < len("(,)") {
		return nil, nil, false
	}
	open, body, closing := text[0], text[1:len(text)-1], text[len(text)-1]
	if open != '[' && open != '(' || closing != ']' && closing != ')' {
		return nil, nil, false
	}
	// A quoted bound holds no comma here, since parseValue rejects one, so
	// the first comma separates the bounds and a second one fails parseValue.
	lowerText, upperText, ok := strings.Cut(body, ",")
	if !ok {
		return nil, nil, false
	}
	lower, okLower := parseQuotedRangeBound(lowerText, open == '[', parseValue)
	upper, okUpper := parseQuotedRangeBound(upperText, closing == ']', parseValue)
	if !okLower || !okUpper {
		return nil, nil, false
	}
	return lower, upper, true
}

// parseQuotedRangeBound returns nil for an omitted bound, which is empty text
// and must have an exclusive bracket, as PostgreSQL prints it.
func parseQuotedRangeBound[T comparable](text string, inclusive bool, parseValue func(string) (T, bool)) (*RangeBound[T], bool) {
	if text == "" {
		return nil, !inclusive
	}
	inner, ok := strings.CutPrefix(text, rangeQuote)
	if !ok {
		return nil, false
	}
	if inner, ok = strings.CutSuffix(inner, rangeQuote); !ok {
		return nil, false
	}
	value, ok := parseValue(inner)
	if !ok {
		return nil, false
	}
	return &RangeBound[T]{Value: value, Inclusive: inclusive}, true
}
