package postgres_test

import (
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// timestampRangeEndpoint is a bound of a probe range by its fields, so that
// probe values can be declared without a *testing.T.
type timestampRangeEndpoint struct {
	year                              int
	month                             time.Month
	day                               int
	hour, minute, second, microsecond int
	inclusive                         bool
}

// incl and excl declare an inclusive or exclusive probe bound at a date and
// clock.
func incl(year int, month time.Month, day, hour, minute, second, microsecond int) *timestampRangeEndpoint {
	return &timestampRangeEndpoint{year, month, day, hour, minute, second, microsecond, true}
}

func excl(year int, month time.Month, day, hour, minute, second, microsecond int) *timestampRangeEndpoint {
	return &timestampRangeEndpoint{year, month, day, hour, minute, second, microsecond, false}
}

func (t *timestampRangeEndpoint) bound(test *testing.T) *postgres.RangeBound[postgres.Timestamp] {
	test.Helper()
	if t == nil {
		return nil
	}
	ts := mustTimestamp(test, mustDate(test, t.year, t.month, t.day), mustTime(test, t.hour, t.minute, t.second, t.microsecond))
	return &postgres.RangeBound[postgres.Timestamp]{Value: ts, Inclusive: t.inclusive}
}

func mustTimestampRange(t *testing.T, lower, upper *postgres.RangeBound[postgres.Timestamp]) postgres.TimestampRange {
	t.Helper()
	r, err := postgres.NewTimestampRange(lower, upper)
	require.NoError(t, err)
	return r
}

// assertTimestampRangeBounds checks every accessor of r against the bounds it
// should have; nil means the bound is omitted.
func assertTimestampRangeBounds(t *testing.T, r postgres.TimestampRange, lower, upper *postgres.RangeBound[postgres.Timestamp]) {
	t.Helper()
	assert.False(t, r.IsEmpty())
	gotLower, hasLower := r.Lower()
	gotUpper, hasUpper := r.Upper()
	assert.Equal(t, lower != nil, hasLower, "lower bound presence")
	assert.Equal(t, upper != nil, hasUpper, "upper bound presence")
	if lower != nil {
		assert.Equal(t, *lower, gotLower)
	} else {
		assert.Equal(t, postgres.RangeBound[postgres.Timestamp]{}, gotLower)
	}
	if upper != nil {
		assert.Equal(t, *upper, gotUpper)
	} else {
		assert.Equal(t, postgres.RangeBound[postgres.Timestamp]{}, gotUpper)
	}
}

// Every combination of inclusive and exclusive bounds is kept as given:
// timestamp is continuous, so PostgreSQL does not canonicalize tsrange bounds.
func TestNewTimestampRangeBounds(t *testing.T) {
	tests := []struct {
		name         string
		lower, upper *timestampRangeEndpoint
	}{
		{"[a,b)", incl(2024, time.January, 1, 0, 0, 0, 0), excl(2024, time.February, 1, 0, 0, 0, 0)},
		{"[a,b]", incl(2024, time.January, 1, 0, 0, 0, 0), incl(2024, time.February, 1, 0, 0, 0, 0)},
		{"(a,b]", excl(2024, time.January, 1, 0, 0, 0, 0), incl(2024, time.February, 1, 0, 0, 0, 0)},
		{"(a,b)", excl(2024, time.January, 1, 0, 0, 0, 0), excl(2024, time.February, 1, 0, 0, 0, 0)},
		{"[t,t]", incl(2024, time.February, 29, 12, 34, 56, 123456), incl(2024, time.February, 29, 12, 34, 56, 123456)},
		{"(t,t+1µs)", excl(2024, time.January, 1, 0, 0, 0, 0), excl(2024, time.January, 1, 0, 0, 0, 1)},
		{"(,b]", nil, incl(2024, time.February, 1, 0, 0, 0, 0)},
		{"(,b)", nil, excl(2024, time.February, 1, 0, 0, 0, 0)},
		{"[a,)", incl(2024, time.January, 1, 0, 0, 0, 0), nil},
		{"(a,)", excl(2024, time.January, 1, 0, 0, 0, 0), nil},
		{"(,) unbounded", nil, nil},
		{"(1 bc,1 ad]", excl(0, time.December, 31, 23, 59, 59, 999999), incl(1, time.January, 1, 0, 0, 0, 0)},
		{
			"whole range of timestamp", incl(minDateYear, time.November, 24, 0, 0, 0, 0),
			incl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999),
		},
		{
			"exclusive at both ends of timestamp", excl(minDateYear, time.November, 24, 0, 0, 0, 0),
			excl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lower, upper := tt.lower.bound(t), tt.upper.bound(t)
			r, err := postgres.NewTimestampRange(lower, upper)
			require.NoError(t, err)
			assertTimestampRangeBounds(t, r, lower, upper)
		})
	}
}

// Equal bounds hold one timestamp when both are inclusive, and none
// otherwise; PostgreSQL stores [t,t), (t,t] and (t,t) as empty, and so does
// NewTimestampRange, so that == compares ranges.
func TestNewTimestampRangeEqualBounds(t *testing.T) {
	for name, at := range map[string]timestampRangeEndpoint{
		"leap day microsecond": {year: 2024, month: time.February, day: 29, hour: 12, minute: 34, second: 56, microsecond: 123456},
		"minimum timestamp":    {year: minDateYear, month: time.November, day: 24},
		"maximum timestamp":    {year: maxTimestampYear, month: time.December, day: 31, hour: 23, minute: 59, second: 59, microsecond: 999999},
	} {
		t.Run(name, func(t *testing.T) {
			inclusive, exclusive := at, at
			inclusive.inclusive = true
			single := mustTimestampRange(t, inclusive.bound(t), inclusive.bound(t))
			assertTimestampRangeBounds(t, single, inclusive.bound(t), inclusive.bound(t))

			for flags, bounds := range map[string][2]*timestampRangeEndpoint{
				"[t,t)": {&inclusive, &exclusive},
				"(t,t]": {&exclusive, &inclusive},
				"(t,t)": {&exclusive, &exclusive},
			} {
				r, err := postgres.NewTimestampRange(bounds[0].bound(t), bounds[1].bound(t))
				require.NoError(t, err, flags)
				assert.True(t, r.IsEmpty(), flags)
				assert.Equal(t, postgres.TimestampRange{}, r, flags)
				_, hasLower := r.Lower()
				_, hasUpper := r.Upper()
				assert.False(t, hasLower, flags)
				assert.False(t, hasUpper, flags)
			}
		})
	}
}

func TestNewTimestampRangeRejects(t *testing.T) {
	zero := &postgres.RangeBound[postgres.Timestamp]{Inclusive: true}
	valid := incl(2024, time.January, 1, 0, 0, 0, 0)
	tests := []struct {
		name         string
		lower, upper *postgres.RangeBound[postgres.Timestamp]
	}{
		{"reversed by a microsecond", incl(2024, time.January, 1, 0, 0, 0, 1).bound(t), incl(2024, time.January, 1, 0, 0, 0, 0).bound(t)},
		{"reversed exclusive bounds", excl(2024, time.January, 2, 0, 0, 0, 0).bound(t), excl(2024, time.January, 1, 0, 0, 0, 0).bound(t)},
		{"reversed across eras", incl(1, time.January, 1, 0, 0, 0, 0).bound(t), incl(0, time.December, 31, 23, 59, 59, 999999).bound(t)},
		{
			"maximum before minimum", incl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999).bound(t),
			incl(minDateYear, time.November, 24, 0, 0, 0, 0).bound(t),
		},
		{"zero Timestamp lower", zero, valid.bound(t)},
		{"zero Timestamp upper", valid.bound(t), zero},
		{"zero Timestamp lower, unbounded above", zero, nil},
		{"zero Timestamp upper, unbounded below", nil, zero},
		{"zero Timestamp exclusive bounds", &postgres.RangeBound[postgres.Timestamp]{}, &postgres.RangeBound[postgres.Timestamp]{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := postgres.NewTimestampRange(tt.lower, tt.upper)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.TimestampRange{}, r)
		})
	}
}

// The zero TimestampRange is the empty range, which differs from the fully
// unbounded range.
func TestTimestampRangeZeroIsEmpty(t *testing.T) {
	var r postgres.TimestampRange
	assert.True(t, r.IsEmpty())
	lower, hasLower := r.Lower()
	upper, hasUpper := r.Upper()
	assert.False(t, hasLower)
	assert.False(t, hasUpper)
	assert.Equal(t, postgres.RangeBound[postgres.Timestamp]{}, lower)
	assert.Equal(t, postgres.RangeBound[postgres.Timestamp]{}, upper)

	unbounded := mustTimestampRange(t, nil, nil)
	assert.False(t, unbounded.IsEmpty())
	assert.NotEqual(t, r, unbounded)
}

// NewTimestampRange copies the bounds; changing the variables passed in
// afterwards does not change the range.
func TestNewTimestampRangeCopiesBounds(t *testing.T) {
	lower := incl(2024, time.January, 1, 0, 0, 0, 0).bound(t)
	upper := excl(2024, time.February, 1, 0, 0, 0, 0).bound(t)
	r := mustTimestampRange(t, lower, upper)
	lower.Inclusive = false
	upper.Value = mustTimestamp(t, mustDate(t, 1999, time.January, 1), postgres.Time{})
	assertTimestampRangeBounds(t, r, incl(2024, time.January, 1, 0, 0, 0, 0).bound(t), excl(2024, time.February, 1, 0, 0, 0, 0).bound(t))
}

// TimestampRange is comparable and holds each range one way, so == and map
// keys compare ranges, inclusive flags included.
func TestTimestampRangeComparable(t *testing.T) {
	jan := incl(2024, time.January, 1, 0, 0, 0, 0)
	feb := excl(2024, time.February, 1, 0, 0, 0, 0)
	bounded := mustTimestampRange(t, jan.bound(t), feb.bound(t))
	assert.Equal(t, bounded, mustTimestampRange(t, incl(2024, time.January, 1, 0, 0, 0, 0).bound(t), feb.bound(t)))
	assert.NotEqual(t, bounded, mustTimestampRange(t, jan.bound(t), incl(2024, time.February, 1, 0, 0, 0, 0).bound(t)),
		"the inclusive flag is part of the range")
	assert.NotEqual(t, bounded, mustTimestampRange(t, excl(2024, time.January, 1, 0, 0, 0, 0).bound(t), feb.bound(t)))
	assert.NotEqual(t, mustTimestampRange(t, nil, feb.bound(t)), mustTimestampRange(t, jan.bound(t), nil))
	assert.NotEqual(t, mustTimestampRange(t, jan.bound(t), nil), mustTimestampRange(t, nil, nil))
	assert.Equal(t,
		mustTimestampRange(t, jan.bound(t), excl(2024, time.January, 1, 0, 0, 0, 0).bound(t)),
		mustTimestampRange(t, excl(2024, time.February, 1, 0, 0, 0, 0).bound(t), feb.bound(t)),
		"every empty range is the same value")
	seen := map[postgres.TimestampRange]bool{bounded: true}
	assert.True(t, seen[mustTimestampRange(t, jan.bound(t), feb.bound(t))])
	assert.False(t, seen[postgres.TimestampRange{}])
}
