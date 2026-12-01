package postgres_test

import (
	"database/sql/driver"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	timestampTZColumn = "received_at"
	// invalidTimestampTZText is what DriverValue sends for the zero
	// TimestampTZ; the ::timestamptz cast rejects it.
	invalidTimestampTZText = "invalid TimestampTZ"
	minTimestampTZText     = "4714-11-24 00:00:00+00:00 BC"
	maxTimestampTZText     = "294276-12-31 23:59:59.999999+00:00"
	goZeroTimestampTZText  = "0001-01-01 00:00:00+00:00"
)

// timestampTZProbeValues hold instants by their UTC fields, with the text
// DriverValue returns for each.
var timestampTZProbeValues = []struct {
	name                              string
	year                              int
	month                             time.Month
	day                               int
	hour, minute, second, microsecond int
	text                              string
}{
	{
		name: "exact microseconds", year: 2024, month: time.February, day: 29, hour: 12, minute: 34, second: 56, microsecond: 123456,
		text: "2024-02-29 12:34:56.123456+00:00",
	},
	{name: "one microsecond", year: 2024, month: time.February, day: 29, microsecond: 1, text: "2024-02-29 00:00:00.000001+00:00"},
	{
		name: "half a second in utc", year: 2024, month: time.February, day: 29, hour: 12, minute: 34, second: 56, microsecond: 500000,
		text: "2024-02-29 12:34:56.5+00:00",
	},
	{name: "go zero time", year: 1, month: time.January, day: 1, text: goZeroTimestampTZText},
	{
		name: "last utc microsecond of 1 bc", year: 0, month: time.December, day: 31, hour: 23, minute: 59, second: 59, microsecond: 999999,
		text: "0001-12-31 23:59:59.999999+00:00 BC",
	},
	{
		name: "five-digit year with a microsecond", year: 10000, month: time.January, day: 1, microsecond: 1,
		text: "10000-01-01 00:00:00.000001+00:00",
	},
	{name: "minimum timestamptz", year: minDateYear, month: time.November, day: 24, text: minTimestampTZText},
	{
		name: "maximum timestamptz", year: maxTimestampYear, month: time.December, day: 31, hour: 23, minute: 59, second: 59,
		microsecond: 999999, text: maxTimestampTZText,
	},
}

func timestampTZProbeTime(i int) time.Time {
	v := timestampTZProbeValues[i]
	return time.Date(v.year, v.month, v.day, v.hour, v.minute, v.second, v.microsecond*1000, time.UTC)
}

func timestampTZProbe(t *testing.T, i int) postgres.TimestampTZ {
	t.Helper()
	return mustTimestampTZ(t, timestampTZProbeTime(i))
}

// Scan keeps the instant of a time.Time whatever its zone, including the zero
// offset lib/pq uses where Go's zone data disagrees with the server.
func TestColumnValueTimestampTZScanAccepts(t *testing.T) {
	type acceptCase struct {
		name string
		src  any
		want postgres.TimestampTZ
	}
	zones := map[string]*time.Location{
		"utc":       time.UTC,
		"lib/pq +0": time.FixedZone("", 0),
		"+14:00":    time.FixedZone("", 14*3600),
		"-03:30":    time.FixedZone("", -(3*3600 + 30*60)),
		"local":     time.Local,
	}
	var tests []acceptCase
	for i, v := range timestampTZProbeValues {
		want := timestampTZProbe(t, i)
		tests = append(tests, acceptCase{v.name + " exact", want, want})
		for zone, loc := range zones {
			tests = append(tests, acceptCase{v.name + " at " + zone, timestampTZProbeTime(i).In(loc), want})
		}
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTimestampTZ(t, time.Date(1999, time.December, 31, 1, 2, 3, 4000, time.UTC)))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, sqlext.NewColumnValue(tt.want), value)
		})
	}
}

// Only a nil source is SQL NULL. Text is never parsed, so infinity, the text
// PostgreSQL prints and the text DriverValue sends are all rejected. Every
// rejected source clears the earlier value, and no error quotes the input.
func TestColumnValueTimestampTZScanRejects(t *testing.T) {
	leak := timestampLeakDate + " 12:00:00"
	tests := []struct {
		name string
		src  any
	}{
		{"exact zero TimestampTZ", postgres.TimestampTZ{}},
		{"exact TimestampTZ pointer", new(postgres.TimestampTZ)},
		{"time.Time pointer", new(time.Time)},
		{"one nanosecond", time.Date(7319, time.January, 2, 0, 0, 0, 1, time.UTC)},
		{"sub-microsecond west of utc", time.Date(7319, time.January, 2, 17, 43, 29, 123456789, time.FixedZone("", -3600))},
		{"microsecond before the minimum", minTimestampTZTime().Add(-time.Microsecond)},
		{"microsecond after the maximum", maxTimestampTZTime().Add(time.Microsecond)},
		{"minimum wall clock east of utc", time.Date(minDateYear, time.November, 24, 0, 0, 0, 0, time.FixedZone("", 3600))},
		{"maximum wall clock west of utc", time.Date(maxTimestampYear, time.December, 31, 23, 59, 59, 999999000, time.FixedZone("", -3600))},
		{"infinity as bytes", []byte(dateInfinityText)},
		{"negative infinity as bytes", []byte(dateNegativeInfinityText)},
		{"infinity string", dateInfinityText},
		{"postgres timestamptz text", leak + "+00"},
		{"postgres timestamptz bytes", []byte(leak + "+05:30")},
		{"driver value text", leak + "+00:00"},
		{"timestamp text without an offset", leak},
		{"empty text instead of an instant", ""},
		{"typed nil byte slice", []byte(nil)},
		{"Timestamp instead of an instant", mustTimestamp(t, mustDate(t, 7319, time.January, 2), postgres.Time{})},
		{"Date instead of an instant", mustDate(t, 7319, time.January, 2)},
		{"Time instead of an instant", mustTime(t, 12, 0, 0, 0)},
		{"int64 instead of an instant", int64(7319)},
		{"float64 instead of an instant", float64(7319)},
		{"bool instead of an instant", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(maxTimestampTZ(t))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.TimestampTZ]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), timestampLeakYear, "errors must not quote the value")
		})
	}
}

// TimestampTZ, Timestamp and time.Time are distinct members of ColumnType.
func TestColumnValueTimestampTZIsDistinct(t *testing.T) {
	ts := maxTimestampTZ(t)
	var at sqlext.ColumnValue[time.Time]
	require.ErrorIs(t, at.Scan(ts), sqlext.ErrColumnType)
	assert.True(t, at.IsNull())
	var wall sqlext.ColumnValue[postgres.Timestamp]
	require.ErrorIs(t, wall.Scan(ts), sqlext.ErrColumnType)
	assert.True(t, wall.IsNull())
}

func TestColumnValueTimestampTZNull(t *testing.T) {
	value := sqlext.NewColumnValue(maxTimestampTZ(t))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.TimestampTZ]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, postgres.TimestampTZ{}, value.Value(), "Value of NULL is the zero TimestampTZ; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())
}

// The zero time.Time is a valid instant, never SQL NULL: it scans and sends
// as 0001-01-01 00:00:00 UTC.
func TestColumnValueTimestampTZGoZeroIsNotNull(t *testing.T) {
	var value sqlext.ColumnValue[postgres.TimestampTZ]
	require.NoError(t, value.Scan(time.Time{}))
	assert.False(t, value.IsNull())
	assert.True(t, value.Value().IsValid())
	assert.Equal(t, sqlext.NewColumnValue(mustTimestampTZ(t, time.Time{})), value)
	assert.NotEqual(t, sqlext.ColumnValue[postgres.TimestampTZ]{}, value)
	assert.Equal(t, goZeroTimestampTZText, value.DriverValue())
}

// The zero TimestampTZ held by NewColumnValue is present, not NULL:
// DriverValue turns it into text that a ::timestamptz cast rejects.
func TestColumnValueTimestampTZInvalidZero(t *testing.T) {
	value := sqlext.NewColumnValue(postgres.TimestampTZ{})
	assert.False(t, value.IsNull())
	assert.False(t, value.Value().IsValid())
	assert.Equal(t, invalidTimestampTZText, value.DriverValue())
	assert.NotEqual(t, sqlext.ColumnValue[postgres.TimestampTZ]{}, value)
}

// DriverValue sends the UTC instant with an explicit +00:00 before any BC
// suffix, whatever zone the TimestampTZ was built in.
func TestColumnValueTimestampTZDriverValue(t *testing.T) {
	kiritimati := time.FixedZone("", 14*3600)
	for i, v := range timestampTZProbeValues {
		t.Run(v.name, func(t *testing.T) {
			assert.Equal(t, v.text, sqlext.NewColumnValue(timestampTZProbe(t, i)).DriverValue())
			seen := mustTimestampTZ(t, timestampTZProbeTime(i).In(kiritimati))
			assert.Equal(t, v.text, sqlext.NewColumnValue(seen).DriverValue())
		})
	}
}

// The rows hold what lib/pq returns for a timestamptz column, a time.Time in
// the session's zone, or nil for NULL.
func TestTypedRowTimestampTZColumns(t *testing.T) {
	kiritimati, stJohns := time.FixedZone("", 14*3600), time.FixedZone("", -(3*3600+30*60))
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, timestampTZColumn},
		Values: [][]driver.Value{
			{timestampTZProbeTime(0).In(kiritimati), minTimestampTZTime().In(stJohns)},
			{maxTimestampTZ(t), time.Time{}},
			{maxTimestampTZTime().In(kiritimati), nil},
		},
	})
	var id postgres.TimestampTZ
	var received sqlext.ColumnValue[postgres.TimestampTZ]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.TimestampTZ) error { id = v; return nil }),
		sqlext.BindNullableColumn(timestampTZColumn, func(v sqlext.ColumnValue[postgres.TimestampTZ]) error { received = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, timestampTZProbe(t, 0), id)
	assert.Equal(t, sqlext.NewColumnValue(minTimestampTZ(t)), received)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, maxTimestampTZ(t), id)
	assert.Equal(t, sqlext.NewColumnValue(mustTimestampTZ(t, time.Time{})), received, "the zero time.Time is not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, maxTimestampTZ(t), id)
	assert.True(t, received.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowTimestampTZErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"zero TimestampTZ":            postgres.TimestampTZ{},
		"time.Time with a nanosecond": time.Date(2024, time.February, 29, 12, 0, 0, 1, time.UTC),
		"infinity in the row":         []byte(dateInfinityText),
		"-infinity in the row":        []byte(dateNegativeInfinityText),
		"timestamptz text":            []byte("2024-02-29 12:00:00+00"),
		"after the maximum":           maxTimestampTZTime().Add(time.Microsecond),
		"int64 in the row":            int64(7),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{timestampTZColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(timestampTZColumn, func(sqlext.ColumnValue[postgres.TimestampTZ]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "received_at"`)
			assert.Zero(t, calls)
		})
	}
}
