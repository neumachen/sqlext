package postgres_test

import (
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// tzBound reads the fields of t as a UTC instant, so the probe endpoints
// declared for tsrange serve tstzrange as well.
func (t *timestampRangeEndpoint) tzBound(test *testing.T) *postgres.RangeBound[postgres.TimestampTZ] {
	test.Helper()
	if t == nil {
		return nil
	}
	return &postgres.RangeBound[postgres.TimestampTZ]{Value: mustTimestampTZ(test, t.utc()), Inclusive: t.inclusive}
}

func (t *timestampRangeEndpoint) utc() time.Time {
	return time.Date(t.year, t.month, t.day, t.hour, t.minute, t.second, t.microsecond*1000, time.UTC)
}

// tzBoundIn is the bound at the instant of t, built from a time.Time in zone.
func (t *timestampRangeEndpoint) tzBoundIn(test *testing.T, zone *time.Location) *postgres.RangeBound[postgres.TimestampTZ] {
	test.Helper()
	return &postgres.RangeBound[postgres.TimestampTZ]{Value: mustTimestampTZ(test, t.utc().In(zone)), Inclusive: t.inclusive}
}

func mustTimestampTZRange(t *testing.T, lower, upper *postgres.RangeBound[postgres.TimestampTZ]) postgres.TimestampTZRange {
	t.Helper()
	r, err := postgres.NewTimestampTZRange(lower, upper)
	require.NoError(t, err)
	return r
}

// assertTimestampTZRangeBounds checks every accessor of r against the bounds
// it should have; nil means the bound is omitted.
func assertTimestampTZRangeBounds(t *testing.T, r postgres.TimestampTZRange, lower, upper *postgres.RangeBound[postgres.TimestampTZ]) {
	t.Helper()
	assert.False(t, r.IsEmpty())
	gotLower, hasLower := r.Lower()
	gotUpper, hasUpper := r.Upper()
	assert.Equal(t, lower != nil, hasLower, "lower bound presence")
	assert.Equal(t, upper != nil, hasUpper, "upper bound presence")
	if lower != nil {
		assert.Equal(t, *lower, gotLower)
	} else {
		assert.Equal(t, postgres.RangeBound[postgres.TimestampTZ]{}, gotLower)
	}
	if upper != nil {
		assert.Equal(t, *upper, gotUpper)
	} else {
		assert.Equal(t, postgres.RangeBound[postgres.TimestampTZ]{}, gotUpper)
	}
}

// Every combination of inclusive and exclusive bounds is kept as given:
// timestamptz is continuous, so PostgreSQL does not canonicalize tstzrange
// bounds.
func TestNewTimestampTZRangeBounds(t *testing.T) {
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
			probeWholeRange, incl(minDateYear, time.November, 24, 0, 0, 0, 0),
			incl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999),
		},
		{
			"exclusive at both ends of timestamptz", excl(minDateYear, time.November, 24, 0, 0, 0, 0),
			excl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lower, upper := tt.lower.tzBound(t), tt.upper.tzBound(t)
			r, err := postgres.NewTimestampTZRange(lower, upper)
			require.NoError(t, err)
			assertTimestampTZRangeBounds(t, r, lower, upper)
		})
	}
}

// Equal bounds hold one instant when both are inclusive, and none otherwise,
// as PostgreSQL stores them. Bounds are equal when their instants are, in
// whatever zones they were built.
func TestNewTimestampTZRangeEqualBounds(t *testing.T) {
	east, west := time.FixedZone("", 14*3600), time.FixedZone("", -(3*3600+30*60+52))
	for name, at := range map[string]timestampRangeEndpoint{
		"leap day microsecond": {year: 2024, month: time.February, day: 29, hour: 12, minute: 34, second: 56, microsecond: 123456},
		"minimum timestamptz":  {year: minDateYear, month: time.November, day: 24},
		"maximum timestamptz":  {year: maxTimestampYear, month: time.December, day: 31, hour: 23, minute: 59, second: 59, microsecond: 999999},
	} {
		t.Run(name, func(t *testing.T) {
			inclusive, exclusive := at, at
			inclusive.inclusive = true
			single := mustTimestampTZRange(t, inclusive.tzBoundIn(t, east), inclusive.tzBoundIn(t, west))
			assertTimestampTZRangeBounds(t, single, inclusive.tzBound(t), inclusive.tzBound(t))

			for flags, bounds := range map[string][2]*timestampRangeEndpoint{
				"[t,t)": {&inclusive, &exclusive},
				"(t,t]": {&exclusive, &inclusive},
				"(t,t)": {&exclusive, &exclusive},
			} {
				r, err := postgres.NewTimestampTZRange(bounds[0].tzBoundIn(t, west), bounds[1].tzBoundIn(t, east))
				require.NoError(t, err, flags)
				assert.True(t, r.IsEmpty(), flags)
				assert.Equal(t, postgres.TimestampTZRange{}, r, flags)
				_, hasLower := r.Lower()
				_, hasUpper := r.Upper()
				assert.False(t, hasLower, flags)
				assert.False(t, hasUpper, flags)
			}
		})
	}
}

// Bounds are ordered as instants: a lower bound whose wall clock is earlier
// in its own zone may still be the later instant.
func TestNewTimestampTZRangeRejects(t *testing.T) {
	zero := &postgres.RangeBound[postgres.TimestampTZ]{Inclusive: true}
	valid := incl(2024, time.January, 1, 0, 0, 0, 0)
	kathmandu := time.FixedZone("", 5*3600+45*60)
	tests := []struct {
		name         string
		lower, upper *postgres.RangeBound[postgres.TimestampTZ]
	}{
		{"instants reversed by a microsecond", incl(2024, time.January, 1, 0, 0, 0, 1).tzBound(t), incl(2024, time.January, 1, 0, 0, 0, 0).tzBound(t)},
		{"reversed exclusive bounds", excl(2024, time.January, 2, 0, 0, 0, 0).tzBound(t), excl(2024, time.January, 1, 0, 0, 0, 0).tzBound(t)},
		{
			"reversed although the lower wall clock is earlier",
			&postgres.RangeBound[postgres.TimestampTZ]{Value: mustTimestampTZ(t, time.Date(2024, time.January, 1, 5, 0, 0, 0, time.UTC))},
			&postgres.RangeBound[postgres.TimestampTZ]{Value: mustTimestampTZ(t, time.Date(2024, time.January, 1, 10, 0, 0, 0, kathmandu))},
		},
		{"instants reversed across eras", incl(1, time.January, 1, 0, 0, 0, 0).tzBound(t), incl(0, time.December, 31, 23, 59, 59, 999999).tzBound(t)},
		{
			"maximum instant before minimum", incl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999).tzBound(t),
			incl(minDateYear, time.November, 24, 0, 0, 0, 0).tzBound(t),
		},
		{"zero TimestampTZ lower", zero, valid.tzBound(t)},
		{"zero TimestampTZ upper", valid.tzBound(t), zero},
		{"zero TimestampTZ lower, unbounded above", zero, nil},
		{"zero TimestampTZ upper, unbounded below", nil, zero},
		{"zero TimestampTZ exclusive bounds", &postgres.RangeBound[postgres.TimestampTZ]{}, &postgres.RangeBound[postgres.TimestampTZ]{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, err := postgres.NewTimestampTZRange(tt.lower, tt.upper)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, postgres.TimestampTZRange{}, r)
		})
	}
}

// The zero TimestampTZRange is the empty range, which differs from the fully
// unbounded range.
func TestTimestampTZRangeZeroIsEmpty(t *testing.T) {
	var r postgres.TimestampTZRange
	assert.True(t, r.IsEmpty())
	lower, hasLower := r.Lower()
	upper, hasUpper := r.Upper()
	assert.False(t, hasLower)
	assert.False(t, hasUpper)
	assert.Equal(t, postgres.RangeBound[postgres.TimestampTZ]{}, lower)
	assert.Equal(t, postgres.RangeBound[postgres.TimestampTZ]{}, upper)

	unbounded := mustTimestampTZRange(t, nil, nil)
	assert.False(t, unbounded.IsEmpty())
	assert.NotEqual(t, r, unbounded)
}

// NewTimestampTZRange copies the bounds; changing the variables passed in
// afterwards does not change the range.
func TestNewTimestampTZRangeCopiesBounds(t *testing.T) {
	lower := incl(2024, time.January, 1, 0, 0, 0, 0).tzBound(t)
	upper := excl(2024, time.February, 1, 0, 0, 0, 0).tzBound(t)
	r := mustTimestampTZRange(t, lower, upper)
	lower.Inclusive = false
	upper.Value = mustTimestampTZ(t, time.Date(1999, time.January, 1, 0, 0, 0, 0, time.UTC))
	assertTimestampTZRangeBounds(t, r, incl(2024, time.January, 1, 0, 0, 0, 0).tzBound(t), excl(2024, time.February, 1, 0, 0, 0, 0).tzBound(t))
}

// TimestampTZRange is comparable and holds each range one way, so == and map
// keys compare ranges, inclusive flags included, and the zone a bound was
// built in is not part of the value.
func TestTimestampTZRangeComparable(t *testing.T) {
	jan := incl(2024, time.January, 1, 0, 0, 0, 0)
	feb := excl(2024, time.February, 1, 0, 0, 0, 0)
	bounded := mustTimestampTZRange(t, jan.tzBound(t), feb.tzBound(t))
	for _, zone := range []*time.Location{time.FixedZone("", 14*3600), time.FixedZone("", -(15*3600 + 56*60 + 8)), time.Local} {
		assert.Equal(t, bounded, mustTimestampTZRange(t, jan.tzBoundIn(t, zone), feb.tzBoundIn(t, zone)), zone.String())
	}
	assert.NotEqual(t, bounded, mustTimestampTZRange(t, jan.tzBound(t), incl(2024, time.February, 1, 0, 0, 0, 0).tzBound(t)),
		"the inclusive flag is part of the range")
	assert.NotEqual(t, bounded, mustTimestampTZRange(t, excl(2024, time.January, 1, 0, 0, 0, 0).tzBound(t), feb.tzBound(t)))
	assert.NotEqual(t, mustTimestampTZRange(t, nil, feb.tzBound(t)), mustTimestampTZRange(t, jan.tzBound(t), nil))
	assert.NotEqual(t, mustTimestampTZRange(t, jan.tzBound(t), nil), mustTimestampTZRange(t, nil, nil))
	assert.Equal(t,
		mustTimestampTZRange(t, jan.tzBound(t), excl(2024, time.January, 1, 0, 0, 0, 0).tzBound(t)),
		mustTimestampTZRange(t, excl(2024, time.February, 1, 0, 0, 0, 0).tzBound(t), feb.tzBound(t)),
		"every empty range is the same value")
	seen := map[postgres.TimestampTZRange]bool{bounded: true}
	assert.True(t, seen[mustTimestampTZRange(t, jan.tzBound(t), feb.tzBound(t))])
	assert.False(t, seen[postgres.TimestampTZRange{}])
}
