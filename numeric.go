package sqlext

import "github.com/neumachen/sqlext/internal/decimal"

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
//
// Numeric has one method, String, which returns its decimal text, or "0" for
// the zero Numeric.
//
// Numeric is an alias of a type defined in an internal package, so that
// package postgres can use the same type for the bounds of
// postgres.NumericRange: postgres cannot import sqlext, which imports it.
// sqlext.Numeric and that type are identical, so values, conversions and
// errors.Is checks are unaffected, but whatever reports a type's defining
// package or name, such as reflection, %T and the type names in error
// messages, reports the internal package rather than sqlext. That name is an
// implementation detail and may change; do not depend on it. Name the type as
// sqlext.Numeric in code; the internal package cannot be imported.
type Numeric = decimal.Numeric

// ParseNumeric returns the Numeric for decimal text matching
// -?[0-9]+(\.[0-9]+)?: an optional minus sign, at least one ASCII digit, and
// optionally a decimal point followed by at least one digit. Signs other than
// a leading minus, whitespace, exponents, digit separators, a missing integer
// or fraction part, NaN and the infinities are rejected with an error wrapping
// ErrColumnType. The error does not quote text.
//
// The text is kept unchanged, so ParseNumeric("007.50").String() is "007.50".
func ParseNumeric(text string) (Numeric, error) {
	return decimal.Parse(text)
}
