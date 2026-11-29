// Package decimal defines the exact decimal type that package sqlext exports
// as sqlext.Numeric and its parser, sqlext.ParseNumeric. It is a leaf package
// because package postgres needs the type for postgres.NumericRange and cannot
// import sqlext, which imports postgres; sqlext declares Numeric as an alias
// of decimal.Numeric, so both packages use one type. sqlext documents the
// behavior.
package decimal

import (
	"fmt"

	"github.com/neumachen/sqlext/internal/columnerr"
)

// Numeric is sqlext.Numeric, which documents it.
type Numeric struct {
	// text is valid decimal text, or empty for the zero Numeric.
	text string
}

// Parse is sqlext.ParseNumeric, which documents it. Its error wraps the same
// sentinel as sqlext.ErrColumnType.
func Parse(text string) (Numeric, error) {
	if !isDecimalText(text) {
		return Numeric{}, fmt.Errorf("%w: text is not a finite decimal number", columnerr.ErrColumnType)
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
