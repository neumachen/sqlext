package postgres_test

import (
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func datePtr(t *testing.T, year int, month time.Month, day int) *postgres.Date {
	t.Helper()
	d := mustDate(t, year, month, day)
	return &d
}

func mustDateRange(t *testing.T, lower, upper *postgres.Date) postgres.DateRange {
	t.Helper()
	r, err := postgres.NewDateRange(lower, upper)
	require.NoError(t, err)
	return r
}

// assertDateRangeBounds checks every accessor of r against the bounds it
// should have; nil means the bound is omitted.
func assertDateRangeBounds(t *testing.T, r postgres.DateRange, lower, upper *postgres.Date) {
	t.Helper()
	assert.False(t, r.IsEmpty())
	gotLower, hasLower := r.Lower()
	gotUpper, hasUpper := r.Upper()
	assert.Equal(t, lower != nil, hasLower, "lower bound presence")
	assert.Equal(t, upper != nil, hasUpper, "upper bound presence")
	if lower != nil {
		assert.Equal(t, *lower, gotLower)
	} else {
		assert.Equal(t, postgres.Date{}, gotLower)
	}
	if upper != nil {
		assert.Equal(t, *upper, gotUpper)
	} else {
		assert.Equal(t, postgres.Date{}, gotUpper)
	}
}

func TestNewDateRangeBounds(t *testing.T) {
	jan := datePtr(t, 2024, time.January, 1)
	feb := datePtr(t, 2024, time.February, 1)
	tests := []struct {
		name         string
		lower, upper *postgres.Date
	}{
		{"both bounds", jan, feb},
		{"one day", jan, datePtr(t, 2024, time.January, 2)},
		{"unbounded below", nil, feb},
		{"unbounded above", jan, nil},
		{"fully unbounded", nil, nil},
		{"bc to ad", datePtr(t, 0, time.December, 31), datePtr(t, 1, time.January, 2)},
		{"from the minimum date", datePtr(t, minDateYear, time.November, 24), nil},
		{"below the minimum date", nil, datePtr(t, minDateYear, time.November, 24)},
		{"up to the maximum date", datePtr(t, maxDateYear, time.December, 30), datePtr(t, maxDateYear, time.December, 31)},
		{"lower bound at the maximum date", datePtr(t, maxDateYear, time.December, 31), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := postgres.NewDateRange(tt.lower, tt.upper)
			require.NoError(t, err)
			assertDateRangeBounds(t, r, tt.lower, tt.upper)
		})
	}
}

// Equal bounds hold no dates; PostgreSQL stores [d,d) as empty, and so does
// NewDateRange, so that == compares ranges.
func TestNewDateRangeEqualBoundsIsEmpty(t *testing.T) {
	for name, d := range map[string]*postgres.Date{
		"leap day bounds":     datePtr(t, 2024, time.February, 29),
		"minimum date bounds": datePtr(t, minDateYear, time.November, 24),
		"maximum date bounds": datePtr(t, maxDateYear, time.December, 31),
	} {
		t.Run(name, func(t *testing.T) {
			r, err := postgres.NewDateRange(d, d)
			require.NoError(t, err)
			assert.True(t, r.IsEmpty())
			assert.Equal(t, postgres.DateRange{}, r)
			_, hasLower := r.Lower()
			_, hasUpper := r.Upper()
			assert.False(t, hasLower)
			assert.False(t, hasUpper)
		})
	}
}

func TestNewDateRangeRejects(t *testing.T) {
	zero := &postgres.Date{}
	tests := []struct {
		name         string
		lower, upper *postgres.Date
	}{
		{"reversed by one day", datePtr(t, 2024, time.January, 2), datePtr(t, 2024, time.January, 1)},
		{"reversed across years", datePtr(t, 2025, time.January, 1), datePtr(t, 2024, time.December, 31)},
		{"reversed across eras", datePtr(t, 1, time.January, 1), datePtr(t, 0, time.December, 31)},
		{"maximum before minimum", datePtr(t, maxDateYear, time.December, 31), datePtr(t, minDateYear, time.November, 24)},
		{"zero Date lower", zero, datePtr(t, 2024, time.January, 1)},
		{"zero Date upper", datePtr(t, 2024, time.January, 1), zero},
		{"zero Date lower, unbounded above", zero, nil},
		{"zero Date upper, unbounded below", nil, zero},
		{"zero Date bounds", zero, zero},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := postgres.NewDateRange(tt.lower, tt.upper)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.DateRange{}, r)
		})
	}
}

// The zero DateRange is the empty range, which differs from the fully
// unbounded range.
func TestDateRangeZeroIsEmpty(t *testing.T) {
	var r postgres.DateRange
	assert.True(t, r.IsEmpty())
	lower, hasLower := r.Lower()
	upper, hasUpper := r.Upper()
	assert.False(t, hasLower)
	assert.False(t, hasUpper)
	assert.Equal(t, postgres.Date{}, lower)
	assert.Equal(t, postgres.Date{}, upper)

	unbounded := mustDateRange(t, nil, nil)
	assert.False(t, unbounded.IsEmpty())
	assert.NotEqual(t, r, unbounded)
}

// A range that includes the last date PostgreSQL accepts has no finite
// exclusive upper bound: the day after it is not a Date, so the range is
// unbounded above and stays so.
func TestDateRangeMaximumDateNeedsOmittedUpper(t *testing.T) {
	_, err := postgres.NewDate(maxDateYear+1, time.January, 1)
	require.ErrorIs(t, err, sqlext.ErrColumnType, "the day after the maximum date is not a Date")

	maximum := datePtr(t, maxDateYear, time.December, 31)
	including := mustDateRange(t, maximum, nil)
	assertDateRangeBounds(t, including, maximum, nil)

	excluding := mustDateRange(t, datePtr(t, maxDateYear, time.December, 30), maximum)
	assertDateRangeBounds(t, excluding, datePtr(t, maxDateYear, time.December, 30), maximum)
	assert.NotEqual(t, including, excluding)
}

// NewDateRange copies the bounds; changing the variables passed in afterwards
// does not change the range.
func TestNewDateRangeCopiesBounds(t *testing.T) {
	lower := mustDate(t, 2024, time.January, 1)
	upper := mustDate(t, 2024, time.February, 1)
	r := mustDateRange(t, &lower, &upper)
	lower = mustDate(t, 1999, time.January, 1)
	upper = mustDate(t, 1999, time.February, 1)
	assertDateRangeBounds(t, r, datePtr(t, 2024, time.January, 1), datePtr(t, 2024, time.February, 1))
}

// DateRange is comparable and canonical, so == and map keys compare ranges.
func TestDateRangeComparable(t *testing.T) {
	jan := datePtr(t, 2024, time.January, 1)
	feb := datePtr(t, 2024, time.February, 1)
	bounded := mustDateRange(t, jan, feb)
	assert.Equal(t, bounded, mustDateRange(t, datePtr(t, 2024, time.January, 1), datePtr(t, 2024, time.February, 1)))
	assert.NotEqual(t, bounded, mustDateRange(t, jan, datePtr(t, 2024, time.February, 2)))
	assert.NotEqual(t, mustDateRange(t, nil, feb), mustDateRange(t, jan, nil))
	assert.NotEqual(t, mustDateRange(t, jan, nil), mustDateRange(t, nil, nil))
	assert.Equal(t, mustDateRange(t, jan, jan), mustDateRange(t, feb, feb), "every empty range is the same value")
	seen := map[postgres.DateRange]bool{bounded: true}
	assert.True(t, seen[mustDateRange(t, jan, feb)])
	assert.False(t, seen[postgres.DateRange{}])
}
