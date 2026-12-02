package postgres_test

import (
	"math/big"
	"strconv"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// adjacentLowText and adjacentHighText differ by 1e-40, far beyond the
	// about 17 significant digits a float64 holds.
	adjacentLowText  = "0.1000000000000000000000000000000000000001"
	adjacentHighText = "0.1000000000000000000000000000000000000002"
	// wideLowText and wideHighText are adjacent at the scale of
	// highPrecisionText, with 60 significant digits.
	wideLowText  = highPrecisionText
	wideHighText = "123456789012345678901234567890.123456789012345678901234567891"
	// oneScale1Text and oneScale2Text are the number 1 at two scales.
	oneScale1Text = "1.0"
	oneScale2Text = "1.00"
	// negativeZeroScale3Text is zero spelled with a sign and a scale.
	negativeZeroScale3Text = "-0.000"
)

// numericRangeEndpoint is a bound of a probe range by its text, so that probe
// values can be declared without a *testing.T.
type numericRangeEndpoint struct {
	text      string
	inclusive bool
}

// nincl and nexcl declare an inclusive or exclusive probe bound.
func nincl(text string) *numericRangeEndpoint {
	return &numericRangeEndpoint{text: text, inclusive: true}
}

func nexcl(text string) *numericRangeEndpoint {
	return &numericRangeEndpoint{text: text}
}

func (n *numericRangeEndpoint) bound(t *testing.T) *postgres.RangeBound[sqlext.Numeric] {
	t.Helper()
	if n == nil {
		return nil
	}
	return &postgres.RangeBound[sqlext.Numeric]{Value: mustParseNumeric(t, n.text), Inclusive: n.inclusive}
}

func mustNumericRange(t *testing.T, lower, upper *postgres.RangeBound[sqlext.Numeric]) postgres.NumericRange {
	t.Helper()
	r, err := postgres.NewNumericRange(lower, upper)
	require.NoError(t, err)
	return r
}

// assertNumericRangeBounds checks every accessor of r against the bounds it
// should have; nil means the bound is omitted. The bound text is compared
// exactly, scale included.
func assertNumericRangeBounds(t *testing.T, r postgres.NumericRange, lower, upper *postgres.RangeBound[sqlext.Numeric]) {
	t.Helper()
	assert.False(t, r.IsEmpty())
	gotLower, hasLower := r.Lower()
	gotUpper, hasUpper := r.Upper()
	assert.Equal(t, lower != nil, hasLower, "lower bound presence")
	assert.Equal(t, upper != nil, hasUpper, "upper bound presence")
	if lower != nil {
		assert.Equal(t, *lower, gotLower)
		assert.Equal(t, lower.Value.String(), gotLower.Value.String())
	} else {
		assert.Equal(t, postgres.RangeBound[sqlext.Numeric]{}, gotLower)
	}
	if upper != nil {
		assert.Equal(t, *upper, gotUpper)
		assert.Equal(t, upper.Value.String(), gotUpper.Value.String())
	} else {
		assert.Equal(t, postgres.RangeBound[sqlext.Numeric]{}, gotUpper)
	}
}

// The adjacent probe bounds are distinct decimals that a float64 cannot tell
// apart, so a range that kept them through a float64 would be empty or
// reversed.
func TestNumericRangeProbeBoundsExceedFloat64(t *testing.T) {
	for _, pair := range [][2]string{{adjacentLowText, adjacentHighText}, {wideLowText, wideHighText}} {
		low, err := strconv.ParseFloat(pair[0], 64)
		require.NoError(t, err)
		high, err := strconv.ParseFloat(pair[1], 64)
		require.NoError(t, err)
		assert.InDelta(t, low, high, 0, "float64 rounds both bounds to the same value")
		lowRat, ok := new(big.Rat).SetString(pair[0])
		require.True(t, ok)
		highRat, ok := new(big.Rat).SetString(pair[1])
		require.True(t, ok)
		assert.Equal(t, -1, lowRat.Cmp(highRat), "the decimals differ")
	}
}

// Every combination of inclusive and exclusive bounds is kept as given, with
// the exact text of each bound: numeric is continuous, so PostgreSQL does not
// canonicalize numrange bounds.
func TestNewNumericRangeBounds(t *testing.T) {
	tests := []struct {
		name         string
		lower, upper *numericRangeEndpoint
	}{
		{"[low,high)", nincl(adjacentLowText), nexcl(adjacentHighText)},
		{"[low,high]", nincl(adjacentLowText), nincl(adjacentHighText)},
		{"(low,high]", nexcl(adjacentLowText), nincl(adjacentHighText)},
		{"(low,high)", nexcl(adjacentLowText), nexcl(adjacentHighText)},
		{"(low,high) at 60 significant digits", nexcl(wideLowText), nexcl(wideHighText)},
		{"negative to positive", nincl("-" + wideHighText), nexcl(wideLowText)},
		{"negative bounds", nexcl("-2.5"), nincl("-2.4999999999999999999999999999")},
		{"trailing zeros kept", nincl("2.50"), nexcl("10.000")},
		{"leading zeros kept", nincl("007.50"), nexcl("8")},
		{"parsed zero lower", nincl("0"), nexcl("1")},
		{"[n,n] at different scales", nincl(oneScale1Text), nincl(oneScale2Text)},
		{"[n,n] at the same text", nincl("-3.25"), nincl("-3.25")},
		{"[0,-0.000]", nincl("0"), nincl(negativeZeroScale3Text)},
		{"(,high]", nil, nincl(adjacentHighText)},
		{"(,high)", nil, nexcl(adjacentHighText)},
		{"[low,)", nincl(adjacentLowText), nil},
		{"(low,)", nexcl(adjacentLowText), nil},
		{"(,) no bounds", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lower, upper := tt.lower.bound(t), tt.upper.bound(t)
			r, err := postgres.NewNumericRange(lower, upper)
			require.NoError(t, err)
			assertNumericRangeBounds(t, r, lower, upper)
		})
	}
}

// The zero Numeric is the number 0 and a valid bound, equal by value to a
// parsed "0.00".
func TestNewNumericRangeZeroNumericBound(t *testing.T) {
	zero := &postgres.RangeBound[sqlext.Numeric]{Inclusive: true}
	r := mustNumericRange(t, zero, nincl("0.00").bound(t))
	assertNumericRangeBounds(t, r, zero, nincl("0.00").bound(t))
	lower, ok := r.Lower()
	require.True(t, ok)
	assert.Equal(t, "0", lower.Value.String())

	empty := mustNumericRange(t, &postgres.RangeBound[sqlext.Numeric]{}, nincl("0.00").bound(t))
	assert.True(t, empty.IsEmpty(), "(0,0.00] is empty")
}

// Bounds of equal value hold one number when both are inclusive, and none
// otherwise, whatever their text; PostgreSQL stores [n,n), (n,n] and (n,n)
// as empty, and so does NewNumericRange.
func TestNewNumericRangeEqualBounds(t *testing.T) {
	for name, texts := range map[string][2]string{
		"same text":             {"1.5", "1.5"},
		"different scales":      {oneScale1Text, oneScale2Text},
		"leading zeros":         {"007.50", "7.5"},
		"zero and negative 0":   {"0", negativeZeroScale3Text},
		"negative scales":       {"-2.500", "-2.5"},
		"beyond float64":        {adjacentHighText, adjacentHighText + "000"},
		"60 significant digits": {wideHighText, wideHighText + "0"},
	} {
		t.Run(name, func(t *testing.T) {
			single := mustNumericRange(t, nincl(texts[0]).bound(t), nincl(texts[1]).bound(t))
			assertNumericRangeBounds(t, single, nincl(texts[0]).bound(t), nincl(texts[1]).bound(t))

			for flags, bounds := range map[string][2]*numericRangeEndpoint{
				"[n,n)": {nincl(texts[0]), nexcl(texts[1])},
				"(n,n]": {nexcl(texts[0]), nincl(texts[1])},
				"(n,n)": {nexcl(texts[0]), nexcl(texts[1])},
			} {
				r, err := postgres.NewNumericRange(bounds[0].bound(t), bounds[1].bound(t))
				require.NoError(t, err, flags)
				assert.True(t, r.IsEmpty(), flags)
				assert.Equal(t, postgres.NumericRange{}, r, flags)
				_, hasLower := r.Lower()
				_, hasUpper := r.Upper()
				assert.False(t, hasLower, flags)
				assert.False(t, hasUpper, flags)
			}
		})
	}
}

// A lower bound greater than the upper bound is rejected, by however little
// and whatever the flags and spelling.
func TestNewNumericRangeRejectsReversedBounds(t *testing.T) {
	tests := []struct {
		name         string
		lower, upper *numericRangeEndpoint
	}{
		{"reversed by 1e-40", nincl(adjacentHighText), nincl(adjacentLowText)},
		{"reversed at 60 significant digits", nexcl(wideHighText), nexcl(wideLowText)},
		{"reversed, both exclusive", nexcl("2"), nexcl("1")},
		{"reversed negative bounds", nincl("-1"), nincl("-1.0000000000000000000000000001")},
		{"positive before negative", nincl("0.001"), nincl("-0.001")},
		{"longer integer part", nincl("10"), nincl("9.99999999999999999999")},
		{"reversed despite leading zeros", nincl("010"), nincl("9")},
		{"reversed despite trailing zeros", nincl("1.10"), nincl("1.09999")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := postgres.NewNumericRange(tt.lower.bound(t), tt.upper.bound(t))
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.NumericRange{}, r)
			assert.NotContains(t, err.Error(), tt.lower.text, "errors must not quote the input")
		})
	}
}

// NewNumericRange orders bounds by exact value. Every ordered pair of these
// decimals, in several spellings, is checked against big.Rat.
func TestNewNumericRangeOrdersByExactValue(t *testing.T) {
	texts := []string{
		"0", "-0", "0.000", negativeZeroScale3Text, "000", "1", oneScale1Text, "01.00", "-1", "-1.00", "0.5", "0.49", "0.51", "0.05",
		"-0.5", "-0.49", "-0.51", "9", "10", "09.9", "99.99", "100", "-100", "-99.99",
		adjacentLowText, adjacentHighText, "-" + adjacentLowText, "-" + adjacentHighText,
		wideLowText, wideHighText, "-" + wideLowText, "-" + wideHighText,
	}
	for _, a := range texts {
		for _, b := range texts {
			ratA, ok := new(big.Rat).SetString(a)
			require.True(t, ok, a)
			ratB, ok := new(big.Rat).SetString(b)
			require.True(t, ok, b)
			r, err := postgres.NewNumericRange(nexcl(a).bound(t), nincl(b).bound(t))
			switch ratA.Cmp(ratB) {
			case -1:
				require.NoError(t, err, "(%s,%s]", a, b)
				assert.False(t, r.IsEmpty(), "(%s,%s]", a, b)
			case 0:
				require.NoError(t, err, "(%s,%s]", a, b)
				assert.True(t, r.IsEmpty(), "(%s,%s]", a, b)
			case 1:
				require.ErrorIs(t, err, sqlext.ErrColumnType, "(%s,%s]", a, b)
			}
		}
	}
}

// The zero NumericRange is the empty range, which differs from the fully
// unbounded range.
func TestNumericRangeZeroIsEmpty(t *testing.T) {
	var r postgres.NumericRange
	assert.True(t, r.IsEmpty())
	lower, hasLower := r.Lower()
	upper, hasUpper := r.Upper()
	assert.False(t, hasLower)
	assert.False(t, hasUpper)
	assert.Equal(t, postgres.RangeBound[sqlext.Numeric]{}, lower)
	assert.Equal(t, postgres.RangeBound[sqlext.Numeric]{}, upper)

	unbounded := mustNumericRange(t, nil, nil)
	assert.False(t, unbounded.IsEmpty())
	assert.NotEqual(t, r, unbounded)
}

// NewNumericRange copies the bounds; changing the variables passed in
// afterwards does not change the range.
func TestNewNumericRangeCopiesBounds(t *testing.T) {
	lower := nincl(adjacentLowText).bound(t)
	upper := nexcl(adjacentHighText).bound(t)
	r := mustNumericRange(t, lower, upper)
	lower.Inclusive = false
	upper.Value = mustParseNumeric(t, "-1")
	assertNumericRangeBounds(t, r, nincl(adjacentLowText).bound(t), nexcl(adjacentHighText).bound(t))
}

// NumericRange is comparable, and == compares the text of its bounds, not
// their numeric value: ranges PostgreSQL's = reports equal may differ in Go
// when their bounds are spelled differently. Empty ranges are all the same
// value.
func TestNumericRangeEqualityIsTextual(t *testing.T) {
	equal := func(a, b postgres.NumericRange) bool { return a == b }
	bounded := mustNumericRange(t, nincl(oneScale1Text).bound(t), nexcl("2").bound(t))
	assert.True(t, equal(bounded, mustNumericRange(t, nincl(oneScale1Text).bound(t), nexcl("2").bound(t))))
	assert.False(t, equal(bounded, mustNumericRange(t, nincl(oneScale2Text).bound(t), nexcl("2").bound(t))),
		"the scale of a bound is part of the Go value")
	assert.False(t, equal(bounded, mustNumericRange(t, nincl(oneScale1Text).bound(t), nincl("2").bound(t))),
		"the inclusive flag is part of the range")
	assert.False(t, equal(mustNumericRange(t, nincl(oneScale1Text).bound(t), nincl(oneScale2Text).bound(t)),
		mustNumericRange(t, nincl(oneScale2Text).bound(t), nincl(oneScale1Text).bound(t))), "the same single number, spelled differently")
	assert.False(t, equal(mustNumericRange(t, nil, nexcl("2").bound(t)), mustNumericRange(t, nincl(oneScale1Text).bound(t), nil)))
	assert.True(t, equal(
		mustNumericRange(t, nincl("1").bound(t), nexcl(oneScale1Text).bound(t)),
		mustNumericRange(t, nexcl("2").bound(t), nexcl("2.00").bound(t)),
	), "every empty range is the same value")
	seen := map[postgres.NumericRange]bool{bounded: true}
	assert.True(t, seen[mustNumericRange(t, nincl(oneScale1Text).bound(t), nexcl("2").bound(t))])
	assert.False(t, seen[postgres.NumericRange{}])
}

// ScanNumericRange, called directly, rejects non-finite, reversed and
// collapsed bounds, other types and nil with an error wrapping
// sqlext.ErrColumnType and leaves an already populated destination as it
// was; ColumnValue.Scan clears its own value instead.
func TestScanNumericRangeKeepsDestinationOnError(t *testing.T) {
	previous := mustNumericRange(t, nexcl(adjacentLowText).bound(t), nincl(adjacentHighText).bound(t))
	var sources []any
	for _, text := range []string{
		"[1,NaN)", nanNumericRangeText, "[-Infinity,1)", "(1,Infinity]", infiniteNumericRangeText, infiniteUpperNumericRangeText,
		"[" + adjacentHighText + "," + adjacentLowText + "]", "(" + oneScale1Text + "," + oneScale2Text + ")",
	} {
		sources = append(sources, text, []byte(text))
	}
	sources = append(sources, nil, mustParseNumeric(t, adjacentLowText), float64(0.1))
	for _, src := range sources {
		dst := previous
		err := postgres.ScanNumericRange(&dst, src)
		require.ErrorIs(t, err, sqlext.ErrColumnType, "%v", src)
		assert.Equal(t, previous, dst, "%v: the destination keeps its value", src)
	}
}
