package sqlext

import "fmt"

// Numeric is an exact, finite decimal number held as its decimal text, for
// PostgreSQL numeric columns whose values do not fit an integer type or would
// lose digits in a float64. Its zero value is the number 0.
//
// Numeric only carries the text between the database and the caller: it has
// no arithmetic, rounding or normalization, and does not apply the precision
// and scale limits of PostgreSQL. ParseNumeric and ColumnValue.Scan keep the
// text exactly as given, including leading zeros, trailing zeros and the scale
// they express, so "2.50" stays "2.50". Convert it in the caller, for example
// with math/big or a decimal package, to compute with it.
//
// Comparing Numeric values with == compares their text, not their numeric
// value: "1.0" and "1.00" are different, and so are the zero Numeric and the
// result of ParseNumeric("0"), although both String to "0". String returns
// the rendered text, so comparing String results still tells "1.0" from
// "1.00". Comparing by numeric value needs a decimal representation, such as
// a big.Rat set with (*big.Rat).SetString, or a decimal package.
//
// The server applies the type of the column or cast that receives a value:
// a numeric(10,2) column stores "1.005" as 1.01 and rejects a value with more
// than eight digits before the decimal point. Scan returns the text, with its
// scale, as reported by the server, so a value read back may differ from the
// one sent.
//
// NaN and the infinities, which PostgreSQL numeric also accepts, are outside
// the scope of Numeric: ParseNumeric and Scan reject them.
type Numeric struct {
	// text is valid decimal text, or empty for the zero Numeric.
	text string
}

// ParseNumeric returns the Numeric for decimal text matching
// -?[0-9]+(\.[0-9]+)?: an optional minus sign, at least one ASCII digit, and
// optionally a decimal point followed by at least one digit. Signs other than
// a leading minus, whitespace, exponents, digit separators, a missing integer
// or fraction part, NaN and the infinities are rejected with an error wrapping
// ErrColumnType. The error does not quote text.
//
// The text is kept unchanged, so ParseNumeric("007.50").String() is "007.50".
func ParseNumeric(text string) (Numeric, error) {
	if !isDecimalText(text) {
		return Numeric{}, fmt.Errorf("%w: text is not a finite decimal number", ErrColumnType)
	}
	return Numeric{text: text}, nil
}

// String returns the decimal text of n, or "0" for the zero Numeric.
func (n Numeric) String() string {
	if n.text == "" {
		return "0"
	}
	return n.text
}

// isDecimalText reports whether text matches ^-?[0-9]+(\.[0-9]+)?$. It checks
// bytes, not runes, so only ASCII digits are accepted.
func isDecimalText(text string) bool {
	i := 0
	if i < len(text) && text[i] == '-' {
		i++
	}
	i, ok := skipDigits(text, i)
	if !ok {
		return false
	}
	if i == len(text) {
		return true
	}
	if text[i] != '.' {
		return false
	}
	i, ok = skipDigits(text, i+1)
	return ok && i == len(text)
}

// skipDigits returns the index after the ASCII digits starting at i, and
// whether there was at least one.
func skipDigits(text string, i int) (int, bool) {
	start := i
	for i < len(text) && text[i] >= '0' && text[i] <= '9' {
		i++
	}
	return i, i > start
}
