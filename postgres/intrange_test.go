package postgres_test

import (
	"math"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	int4RangeType = "int4range"
	int8RangeType = "int8range"
)

// intRange is postgres.Int4Range or postgres.Int8Range with bounds of type B,
// so that one generic test covers both.
type intRange[B int32 | int64] interface {
	postgres.Int4Range | postgres.Int8Range
	IsEmpty() bool
	Lower() (B, bool)
	Upper() (B, bool)
}

// intRangeKind describes one of the integer range types for the generic
// tests: its PostgreSQL name, constructor, Scan and Format functions, extreme
// bounds, and probe values.
type intRangeKind[B int32 | int64, R intRange[B]] struct {
	pgType   string
	newRange func(lower, upper *B) (R, error)
	scan     func(*R, any) error
	format   func(R) string
	minimum  B
	maximum  B
	probes   []intRangeProbe[B]
}

// intRangeProbe is a range and the text PostgreSQL 16 prints for it, which is
// also the text DriverValue returns. A nil bound is omitted; empty marks the
// empty range.
type intRangeProbe[B int32 | int64] struct {
	name         string
	empty        bool
	lower, upper *B
	text         string
}

// The probe names that tests look up, or that both probe lists share.
const (
	intRangeProbeEmpty     = "empty range"
	intRangeProbeBounded   = "bounded"
	intRangeProbeUnbounded = "fully unbounded"
	intRangeProbeBelow     = "unbounded below"
	intRangeProbeAbove     = "unbounded above"
	intRangeProbeBelowMin  = "below the minimum"
	intRangeProbeFinite    = "every finite bound"
	intRangeProbeMaximum   = "maximum unbounded above"
)

var int4RangeKind = intRangeKind[int32, postgres.Int4Range]{
	pgType:   int4RangeType,
	newRange: postgres.NewInt4Range,
	scan:     postgres.ScanInt4Range,
	format:   postgres.FormatInt4Range,
	minimum:  math.MinInt32,
	maximum:  math.MaxInt32,
	probes: []intRangeProbe[int32]{
		{name: intRangeProbeBounded, lower: elem[int32](1), upper: elem[int32](10), text: "[1,10)"},
		{name: "single integer", lower: elem[int32](5), upper: elem[int32](6), text: "[5,6)"},
		{name: "negative", lower: elem[int32](-10), upper: elem[int32](-1), text: "[-10,-1)"},
		{name: "across zero", lower: elem[int32](-1), upper: elem[int32](1), text: "[-1,1)"},
		{name: intRangeProbeBelow, upper: elem[int32](10), text: "(,10)"},
		{name: intRangeProbeAbove, lower: elem[int32](1), text: "[1,)"},
		{name: intRangeProbeUnbounded, text: unboundedRangeText},
		{name: intRangeProbeEmpty, empty: true, text: emptyTimestampRangeText},
		{name: "from the minimum", lower: elem[int32](math.MinInt32), upper: elem[int32](0), text: "[-2147483648,0)"},
		{name: "minimum unbounded above", lower: elem[int32](math.MinInt32), text: "[-2147483648,)"},
		{name: intRangeProbeBelowMin, upper: elem[int32](math.MinInt32), text: "(,-2147483648)"},
		{
			name: "minimum only", lower: elem[int32](math.MinInt32), upper: elem[int32](math.MinInt32 + 1),
			text: "[-2147483648,-2147483647)",
		},
		{
			name: intRangeProbeFinite, lower: elem[int32](math.MinInt32), upper: elem[int32](math.MaxInt32),
			text: "[-2147483648,2147483647)",
		},
		{
			name: "up to the maximum, excluded", lower: elem[int32](math.MaxInt32 - 1), upper: elem[int32](math.MaxInt32),
			text: "[2147483646,2147483647)",
		},
		{name: "below the maximum, unbounded below", upper: elem[int32](math.MaxInt32), text: "(,2147483647)"},
		{name: intRangeProbeMaximum, lower: elem[int32](math.MaxInt32), text: "[2147483647,)"},
	},
}

var int8RangeKind = intRangeKind[int64, postgres.Int8Range]{
	pgType:   int8RangeType,
	newRange: postgres.NewInt8Range,
	scan:     postgres.ScanInt8Range,
	format:   postgres.FormatInt8Range,
	minimum:  math.MinInt64,
	maximum:  math.MaxInt64,
	probes: []intRangeProbe[int64]{
		{name: intRangeProbeBounded, lower: elem[int64](1), upper: elem[int64](10), text: "[1,10)"},
		{name: "single integer", lower: elem[int64](5), upper: elem[int64](6), text: "[5,6)"},
		{name: "negative", lower: elem[int64](-10), upper: elem[int64](-1), text: "[-10,-1)"},
		{name: "beyond int4", lower: elem[int64](math.MaxInt32 + 1), upper: elem[int64](1 << 32), text: "[2147483648,4294967296)"},
		{name: intRangeProbeBelow, upper: elem[int64](10), text: "(,10)"},
		{name: intRangeProbeAbove, lower: elem[int64](1), text: "[1,)"},
		{name: intRangeProbeUnbounded, text: unboundedRangeText},
		{name: intRangeProbeEmpty, empty: true, text: emptyTimestampRangeText},
		{name: "from the minimum", lower: elem[int64](math.MinInt64), upper: elem[int64](0), text: "[-9223372036854775808,0)"},
		{name: "minimum unbounded above", lower: elem[int64](math.MinInt64), text: "[-9223372036854775808,)"},
		{name: intRangeProbeBelowMin, upper: elem[int64](math.MinInt64), text: "(,-9223372036854775808)"},
		{
			name: "minimum only", lower: elem[int64](math.MinInt64), upper: elem[int64](math.MinInt64 + 1),
			text: "[-9223372036854775808,-9223372036854775807)",
		},
		{
			name: intRangeProbeFinite, lower: elem[int64](math.MinInt64), upper: elem[int64](math.MaxInt64),
			text: "[-9223372036854775808,9223372036854775807)",
		},
		{
			name: "up to the maximum, excluded", lower: elem[int64](math.MaxInt64 - 1), upper: elem[int64](math.MaxInt64),
			text: "[9223372036854775806,9223372036854775807)",
		},
		{name: "below the maximum, unbounded below", upper: elem[int64](math.MaxInt64), text: "(,9223372036854775807)"},
		{name: intRangeProbeMaximum, lower: elem[int64](math.MaxInt64), text: "[9223372036854775807,)"},
	},
}

func (i intRangeKind[B, R]) mustRange(t *testing.T, lower, upper *B) R {
	t.Helper()
	r, err := i.newRange(lower, upper)
	require.NoError(t, err)
	return r
}

func (i intRangeKind[B, R]) probeRange(t *testing.T, p intRangeProbe[B]) R {
	t.Helper()
	if p.empty {
		var empty R
		return empty
	}
	return i.mustRange(t, p.lower, p.upper)
}

func (i intRangeKind[B, R]) probe(name string) intRangeProbe[B] {
	for _, p := range i.probes {
		if p.name == name {
			return p
		}
	}
	panic(i.pgType + " has no probe " + name)
}

// assertIntRangeBounds checks every accessor of r against the bounds it should
// have; nil means the bound is omitted.
func assertIntRangeBounds[B int32 | int64, R intRange[B]](t *testing.T, r R, lower, upper *B) {
	t.Helper()
	assert.False(t, r.IsEmpty())
	gotLower, hasLower := r.Lower()
	gotUpper, hasUpper := r.Upper()
	assert.Equal(t, lower != nil, hasLower, "lower bound presence")
	assert.Equal(t, upper != nil, hasUpper, "upper bound presence")
	if lower != nil {
		assert.Equal(t, *lower, gotLower)
	} else {
		assert.Zero(t, gotLower)
	}
	if upper != nil {
		assert.Equal(t, *upper, gotUpper)
	} else {
		assert.Zero(t, gotUpper)
	}
}

// runIntRangeKinds runs test once for each integer range type.
func runIntRangeKinds(t *testing.T, testInt4 func(*testing.T, intRangeKind[int32, postgres.Int4Range]),
	testInt8 func(*testing.T, intRangeKind[int64, postgres.Int8Range]),
) {
	t.Helper()
	t.Run(int4RangeType, func(t *testing.T) { testInt4(t, int4RangeKind) })
	t.Run(int8RangeType, func(t *testing.T) { testInt8(t, int8RangeKind) })
}

func TestNewIntRangeBounds(t *testing.T) {
	runIntRangeKinds(t, testNewIntRangeBounds, testNewIntRangeBounds)
}

func testNewIntRangeBounds[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	for _, p := range k.probes {
		if p.empty {
			continue
		}
		t.Run(p.name, func(t *testing.T) {
			r, err := k.newRange(p.lower, p.upper)
			require.NoError(t, err)
			assertIntRangeBounds(t, r, p.lower, p.upper)
		})
	}
}

// Equal bounds hold no integers; PostgreSQL stores [n,n) as empty, and so do
// the constructors, so that == compares ranges.
func TestNewIntRangeEqualBoundsIsEmpty(t *testing.T) {
	runIntRangeKinds(t, testNewIntRangeEqualBoundsIsEmpty, testNewIntRangeEqualBoundsIsEmpty)
}

func testNewIntRangeEqualBoundsIsEmpty[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	for name, n := range map[string]B{"zero bounds": 0, "negative bounds": -7, "minimum bounds": k.minimum, "maximum bounds": k.maximum} {
		t.Run(name, func(t *testing.T) {
			r, err := k.newRange(&n, &n)
			require.NoError(t, err)
			assert.True(t, r.IsEmpty())
			var zero R
			assert.Equal(t, zero, r)
			lower, hasLower := r.Lower()
			upper, hasUpper := r.Upper()
			assert.False(t, hasLower)
			assert.False(t, hasUpper)
			assert.Zero(t, lower)
			assert.Zero(t, upper)
		})
	}
}

func TestNewIntRangeRejectsReversedBounds(t *testing.T) {
	runIntRangeKinds(t, testNewIntRangeRejectsReversedBounds, testNewIntRangeRejectsReversedBounds)
}

func testNewIntRangeRejectsReversedBounds[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	tests := []struct {
		name         string
		lower, upper B
	}{
		{"reversed by one", 2, 1},
		{"reversed across zero", 1, -1},
		{"maximum before the minimum", k.maximum, k.minimum},
		{"maximum before its predecessor", k.maximum, k.maximum - 1},
		{"minimum successor before minimum", k.minimum + 1, k.minimum},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := k.newRange(&tt.lower, &tt.upper)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			var zero R
			assert.Equal(t, zero, r)
		})
	}
}

// The zero range is the empty range, which differs from the fully unbounded
// range.
func TestIntRangeZeroIsEmpty(t *testing.T) {
	runIntRangeKinds(t, testIntRangeZeroIsEmpty, testIntRangeZeroIsEmpty)
}

func testIntRangeZeroIsEmpty[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	var r R
	assert.True(t, r.IsEmpty())
	lower, hasLower := r.Lower()
	upper, hasUpper := r.Upper()
	assert.False(t, hasLower)
	assert.False(t, hasUpper)
	assert.Zero(t, lower)
	assert.Zero(t, upper)

	unbounded := k.mustRange(t, nil, nil)
	assert.False(t, unbounded.IsEmpty())
	assert.NotEqual(t, r, unbounded)
}

// A range that includes the maximum has no finite exclusive upper bound, so it
// is unbounded above and stays so; it differs from the range that ends just
// before the maximum.
func TestIntRangeMaximumNeedsOmittedUpper(t *testing.T) {
	runIntRangeKinds(t, testIntRangeMaximumNeedsOmittedUpper, testIntRangeMaximumNeedsOmittedUpper)
}

func testIntRangeMaximumNeedsOmittedUpper[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	maximum, before := k.maximum, k.maximum-1
	including := k.mustRange(t, &maximum, nil)
	assertIntRangeBounds(t, including, &maximum, nil)
	excluding := k.mustRange(t, &before, &maximum)
	assertIntRangeBounds(t, excluding, &before, &maximum)
	assert.NotEqual(t, including, excluding)
}

// The constructors copy the bounds; changing the variables passed in
// afterwards does not change the range.
func TestNewIntRangeCopiesBounds(t *testing.T) {
	runIntRangeKinds(t, testNewIntRangeCopiesBounds, testNewIntRangeCopiesBounds)
}

func testNewIntRangeCopiesBounds[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	lower, upper := B(1), B(10)
	r := k.mustRange(t, &lower, &upper)
	lower, upper = -5, 50
	assertIntRangeBounds(t, r, elem[B](1), elem[B](10))
}

// The ranges are comparable and canonical, so == and map keys compare ranges.
func TestIntRangeComparable(t *testing.T) {
	runIntRangeKinds(t, testIntRangeComparable, testIntRangeComparable)
}

func testIntRangeComparable[B int32 | int64, R intRange[B]](t *testing.T, k intRangeKind[B, R]) {
	one, two, ten := elem[B](1), elem[B](2), elem[B](10)
	bounded := k.mustRange(t, one, ten)
	assert.Equal(t, bounded, k.mustRange(t, elem[B](1), elem[B](10)))
	assert.NotEqual(t, bounded, k.mustRange(t, one, elem[B](11)))
	assert.NotEqual(t, k.mustRange(t, nil, ten), k.mustRange(t, one, nil))
	assert.NotEqual(t, k.mustRange(t, one, nil), k.mustRange(t, nil, nil))
	assert.Equal(t, k.mustRange(t, one, one), k.mustRange(t, two, two), "every empty range is the same value")
	seen := map[R]bool{bounded: true}
	assert.True(t, seen[k.mustRange(t, one, ten)])
	var empty R
	assert.False(t, seen[empty])
}
