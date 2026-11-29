package postgres

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/neumachen/sqlext/internal/decimal"
)

// NumericRange is a PostgreSQL numrange with finite bounds: the numbers
// between a lower and an upper bound, each of which is either inclusive or
// exclusive, as RangeBound records. Either bound may be omitted, independently
// of the other, to leave that side unbounded.
//
// The bounds are sqlext.Numeric values, exact decimal text, so a bound keeps
// every digit; it is never rounded through a float64. In code, name the bound
// type as RangeBound[sqlext.Numeric]: sqlext.Numeric is an alias of the type
// that appears in the signatures here, which is defined in an internal
// package.
//
// numeric is a continuous type to PostgreSQL: it has no canonical form for
// numrange, so it keeps each bound and its inclusive flag as given, and so
// does NumericRange. "[a,b]" and "[a,b)" are different ranges. PostgreSQL
// applies only two rules, which NumericRange applies too: bounds of equal
// numeric value hold that single number when both are inclusive, and are the
// empty range otherwise; and an omitted bound has no inclusive flag. Bounds
// are compared by numeric value, not text, so 1.0 and 1.00 are equal bounds.
//
// NumericRange keeps the text of each bound as given, including its scale,
// as Numeric does: the single number [1.0,1.00] keeps both spellings, as
// PostgreSQL does. Comparing NumericRange values with == therefore compares
// the text of their bounds, not their numeric values: "[1.0,2)" and
// "[1.00,2)" are different Go values, although PostgreSQL's = reports them
// equal. Compare the bounds by numeric value, or compare in SQL, when the
// spelling may differ. PostgreSQL keeps the scale of a bound but may
// normalize the rest of its spelling: it stores 007.50 as 7.50 and -0 as 0,
// so a range read back may differ in text from the one sent.
//
// The zero NumericRange is the empty range, which contains no numbers. It is
// a valid value, not SQL NULL; use the zero sqlext.ColumnValue for NULL. The
// empty range is also distinct from the fully unbounded range, which has
// neither bound and contains every number. Build any other range with
// NewNumericRange.
//
// NumericRange holds finite bounds only, as Numeric does. PostgreSQL also
// accepts the numeric values Infinity and -Infinity as bounds, which differ
// from an omitted bound: lower_inf and upper_inf report false for them, and
// they keep their inclusive flag. Such ranges, and bounds of NaN, are
// rejected rather than read as unbounded. NumericRange has no range
// operators; compute them in SQL.
type NumericRange struct {
	// The bounds are stored flat rather than as two RangeBound values, as in
	// TimestampRange.
	lower    decimal.Numeric
	upper    decimal.Numeric
	lowerInc bool
	upperInc bool
	hasLower bool
	hasUpper bool
	// nonEmpty is false for the empty range, so that the zero NumericRange is
	// empty. The bound fields are zero whenever it is false.
	nonEmpty bool
}

// NewNumericRange returns the range between lower and upper, each inclusive
// or exclusive as its Inclusive field says. A nil lower or upper omits that
// bound, leaving the range unbounded on that side, so
// NewNumericRange(nil, nil) is the fully unbounded range. The bounds are
// copied, with the text of each Value as given. Every sqlext.Numeric is a
// finite decimal number, including the zero Numeric, which is the number 0,
// so every bound is valid.
//
// Bounds of equal numeric value, whatever their text or scale, return the
// single number when both are inclusive, and the empty range, the zero
// NumericRange, otherwise, as PostgreSQL does for [n,n), (n,n] and (n,n). No
// other range is made empty. A lower bound greater than the upper bound,
// which PostgreSQL rejects too, returns an error wrapping
// sqlext.ErrColumnType. The error does not quote the input.
func NewNumericRange(lower, upper *RangeBound[decimal.Numeric]) (NumericRange, error) {
	r := NumericRange{nonEmpty: true}
	if lower != nil {
		r.lower, r.lowerInc, r.hasLower = lower.Value, lower.Inclusive, true
	}
	if upper != nil {
		r.upper, r.upperInc, r.hasUpper = upper.Value, upper.Inclusive, true
	}
	if r.hasLower && r.hasUpper {
		switch compareNumerics(r.lower, r.upper) {
		case 0:
			if !r.lowerInc || !r.upperInc {
				return NumericRange{}, nil
			}
		case 1:
			return NumericRange{}, fmt.Errorf("%w: NumericRange lower bound is greater than its upper bound", errColumnType)
		}
	}
	return r, nil
}

// IsEmpty reports whether r is the empty range, which contains no numbers.
func (r NumericRange) IsEmpty() bool {
	return !r.nonEmpty
}

// Lower returns the lower bound of r and true, or the zero RangeBound and
// false when r has none: when r is unbounded below or empty.
func (r NumericRange) Lower() (RangeBound[decimal.Numeric], bool) {
	if !r.hasLower {
		return RangeBound[decimal.Numeric]{}, false
	}
	return RangeBound[decimal.Numeric]{Value: r.lower, Inclusive: r.lowerInc}, true
}

// Upper returns the upper bound of r and true, or the zero RangeBound and
// false when r has none: when r is unbounded above or empty.
func (r NumericRange) Upper() (RangeBound[decimal.Numeric], bool) {
	if !r.hasUpper {
		return RangeBound[decimal.Numeric]{}, false
	}
	return RangeBound[decimal.Numeric]{Value: r.upper, Inclusive: r.upperInc}, true
}

// compareNumerics orders a and b by exact numeric value, ignoring their
// spelling: leading zeros, trailing fraction zeros, and the sign of zero.
// Every Numeric is decimal text without an exponent, so comparing digit
// strings is exact for any precision, without converting through big.Rat.
func compareNumerics(a, b decimal.Numeric) int {
	aNeg, aInt, aFrac := splitNumeric(a)
	bNeg, bInt, bFrac := splitNumeric(b)
	if aNeg != bNeg {
		if aNeg {
			return -1
		}
		return 1
	}
	// Without leading zeros, a longer integer part is the larger magnitude.
	// Without trailing zeros, fraction digits compare as strings: "5" (0.5)
	// is greater than "49" (0.49) and less than "51" (0.51).
	c := cmp.Compare(len(aInt), len(bInt))
	if c == 0 {
		c = strings.Compare(aInt, bInt)
	}
	if c == 0 {
		c = strings.Compare(aFrac, bFrac)
	}
	if aNeg {
		return -c
	}
	return c
}

// splitNumeric returns the sign, the integer digits without leading zeros
// and the fraction digits without trailing zeros of n. Zero, in any spelling,
// has no digits and is not negative.
func splitNumeric(n decimal.Numeric) (negative bool, integer, fraction string) {
	text, negative := strings.CutPrefix(n.String(), "-")
	integer, fraction, _ = strings.Cut(text, ".")
	integer = strings.TrimLeft(integer, "0")
	fraction = strings.TrimRight(fraction, "0")
	if integer == "" && fraction == "" {
		negative = false
	}
	return negative, integer, fraction
}

// ScanNumericRange sets *dst from src, a value a driver returns for a numrange
// column. It accepts a NumericRange, or numrange text as a string or []byte,
// the form in which lib/pq returns numrange columns, and what a numrange::text
// projection returns. The text is what PostgreSQL prints for a numrange:
// "empty"; or "[" before an inclusive lower bound, or "(" before an exclusive
// or omitted one, then a comma, the upper bound, if any, and "]" after an
// inclusive upper bound, or ")" after an exclusive or omitted one. A bound is
// decimal text as sqlext.ParseNumeric reads it, unquoted, as PostgreSQL
// prints a numeric bound, and is kept exactly, with its scale, such as
// "[1.5,2.50)", "(0.1,0.2]", "(,-7)", "[0,)" or "(,)".
//
// Text PostgreSQL accepts as input but never prints is rejected rather than
// normalized: an omitted bound with an inclusive bracket, such as "[,)";
// bounds of equal value that are not both inclusive, which PostgreSQL prints
// as "empty"; reversed bounds; quoted bounds; white space; and "empty" in
// another letter case. Also rejected are the bounds Infinity, -Infinity and
// NaN, which NumericRange cannot hold; bound text sqlext.ParseNumeric
// rejects, such as exponents or a + sign; any other text; and any other type,
// including sqlext.Numeric, Int4Range, Int8Range and float64. The empty
// range, the zero NumericRange, is a valid value.
//
// Every NumericRange is built by NewNumericRange or is the zero value, so an
// exact source needs no check. A NumericRange scanned from a []byte does not
// share memory with the driver's buffer.
//
// A nil src is rejected: the caller handles SQL NULL, as sqlext.ColumnValue
// does. *dst is set only on success, dst must not be nil, and errors wrap
// sqlext.ErrColumnType and do not quote the text.
func ScanNumericRange(dst *NumericRange, src any) error {
	var text string
	switch s := src.(type) {
	case NumericRange:
		*dst = s
		return nil
	case string:
		text = s
	case []byte:
		// The range retains the bound text, so the conversion copies the
		// bytes and the driver's buffer may be reused afterwards.
		text = string(s)
	default:
		return columnTypeError(src, *dst)
	}
	r, ok := parseNumericRange(text)
	if !ok {
		return fmt.Errorf("%w: %T is not numrange text with finite bounds", errColumnType, src)
	}
	*dst = r
	return nil
}

// FormatNumericRange returns r as PostgreSQL prints a numrange, the text
// sqlext.ColumnValue.DriverValue sends for a NumericRange and the text
// ScanNumericRange reads: "empty", or the bounds in their brackets, each the
// unquoted text of its sqlext.Numeric, such as "[1.5,2.50)", "(,-7]" or
// "(,)". Cast the parameter explicitly in the statement, as in
// @amounts::numrange; without a cast PostgreSQL infers the parameter type
// from its context, which may be text. The zero NumericRange is the empty
// range and returns "empty".
func FormatNumericRange(r NumericRange) string {
	if r.IsEmpty() {
		return emptyRangeText
	}
	var b strings.Builder
	if r.hasLower && r.lowerInc {
		b.WriteByte('[')
	} else {
		b.WriteByte(rangeOmittedLower)
	}
	if r.hasLower {
		b.WriteString(r.lower.String())
	}
	b.WriteByte(',')
	if r.hasUpper {
		b.WriteString(r.upper.String())
	}
	if r.hasUpper && r.upperInc {
		b.WriteByte(']')
	} else {
		b.WriteByte(rangeOmittedUpper)
	}
	return b.String()
}

// parseNumericRange reads only the text FormatNumericRange returns, which is
// how PostgreSQL prints a numrange. decimal.Parse rejects malformed, quoted
// and non-finite bounds, and NewNumericRange reversed bounds. A range
// NewNumericRange makes empty is rejected as well, because PostgreSQL prints
// it as "empty".
func parseNumericRange(text string) (NumericRange, bool) {
	if text == emptyRangeText {
		return NumericRange{}, true
	}
	if len(text) < len("(,)") {
		return NumericRange{}, false
	}
	open, body, closing := text[0], text[1:len(text)-1], text[len(text)-1]
	if open != '[' && open != '(' || closing != ']' && closing != ')' {
		return NumericRange{}, false
	}
	// Decimal text holds no comma, so the first comma separates the bounds,
	// and a second one fails parseNumericRangeBound.
	lowerText, upperText, ok := strings.Cut(body, ",")
	if !ok {
		return NumericRange{}, false
	}
	lower, okLower := parseNumericRangeBound(lowerText, open == '[')
	upper, okUpper := parseNumericRangeBound(upperText, closing == ']')
	if !okLower || !okUpper {
		return NumericRange{}, false
	}
	r, err := NewNumericRange(lower, upper)
	if err != nil || r.IsEmpty() {
		return NumericRange{}, false
	}
	return r, true
}

// parseNumericRangeBound returns nil for an omitted bound, which is empty
// text and must have an exclusive bracket, as PostgreSQL prints it.
func parseNumericRangeBound(text string, inclusive bool) (*RangeBound[decimal.Numeric], bool) {
	if text == "" {
		return nil, !inclusive
	}
	n, err := decimal.Parse(text)
	if err != nil {
		return nil, false
	}
	return &RangeBound[decimal.Numeric]{Value: n, Inclusive: inclusive}, true
}
