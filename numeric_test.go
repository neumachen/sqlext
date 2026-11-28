package sqlext_test

import (
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// highPrecisionText has more significant digits than a float64 holds and
	// is far beyond the integer types.
	highPrecisionText = "123456789012345678901234567890.123456789012345678901234567890"
	zeroScale4Text    = "0.0000"
	nanText           = "NaN"
	infinityText      = "Infinity"
)

func TestParseNumericKeepsText(t *testing.T) {
	for _, text := range []string{
		"0", "-0", zeroScale4Text, "-0.000", "7", "-7", "007.50", "1.0", "1.00", "2.50",
		"18446744073709551616", "-9223372036854775809", highPrecisionText, "-" + highPrecisionText,
		"0.000000000000000000000000000001",
	} {
		n, err := sqlext.ParseNumeric(text)
		require.NoError(t, err, text)
		assert.Equal(t, text, n.String(), "the text is kept unchanged, including its scale")
	}
}

// Every rejected text wraps ErrColumnType without quoting the input.
func TestParseNumericRejects(t *testing.T) {
	for _, text := range []string{
		"", "-", "+1", "+", "--1", "1-", " 1", "1 ", "1\n", "\t1",
		".5", "-.5", "5.", "-5.", ".", "1..2", "1.2.3",
		"1e5", "1E5", "1.5e-3", "0x10", "1_000", "1,000", "1,5",
		nanText, "nan", infinityText, "-" + infinityText, "inf", "-inf",
		"١٢٣", "１２", "1\x00", "secret-value",
	} {
		n, err := sqlext.ParseNumeric(text)
		require.ErrorIs(t, err, sqlext.ErrColumnType, "%q", text)
		assert.Equal(t, sqlext.Numeric{}, n, "%q", text)
		if text != "" {
			assert.NotContains(t, err.Error(), text, "errors must not quote the input")
		}
	}
}

// Go equality compares the text: the zero Numeric and a parsed "0" are
// different values with the same String, and so are "1.0" and "1.00".
func TestNumericEqualityIsTextual(t *testing.T) {
	// equal is the documented == comparison, which the assertions below check
	// directly rather than through reflection.
	equal := func(a, b sqlext.Numeric) bool { return a == b }

	assert.Equal(t, "0", sqlext.Numeric{}.String())
	zero := mustParseNumeric(t, "0")
	assert.Equal(t, sqlext.Numeric{}.String(), zero.String())
	assert.False(t, equal(sqlext.Numeric{}, zero), "the zero Numeric is not a parsed 0")
	assert.NotEqual(t, sqlext.Numeric{}, zero)

	assert.True(t, equal(mustParseNumeric(t, "1.0"), mustParseNumeric(t, "1.0")))
	assert.False(t, equal(mustParseNumeric(t, "1.0"), mustParseNumeric(t, "1.00")), "scale is part of the text")
	assert.False(t, equal(mustParseNumeric(t, "0"), mustParseNumeric(t, "-0")), "sign is part of the text")
}

func mustParseNumeric(t *testing.T, text string) sqlext.Numeric {
	t.Helper()
	n, err := sqlext.ParseNumeric(text)
	require.NoError(t, err)
	return n
}
