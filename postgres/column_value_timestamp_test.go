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
	timestampColumn = "scheduled_at"
	// invalidTimestampText is what DriverValue sends for the zero Timestamp;
	// the ::timestamp cast rejects it.
	invalidTimestampText = "invalid Timestamp"
	// timestampLeakYear appears only in rejected text, so an error that
	// quoted its input would contain it.
	timestampLeakYear = "7319"
	// timestampLeakDate is an ordinary date in rejected text.
	timestampLeakDate = timestampLeakYear + "-01-02"
	minTimestampText  = "4714-11-24 00:00:00 BC"
	maxTimestampText  = "294276-12-31 23:59:59.999999"
	// The first microsecond outside the range at either end.
	beforeMinTimestampText = "4714-11-23 23:59:59.999999 BC"
	afterMaxTimestampText  = "294277-01-01 00:00:00"
)

// timestampProbeValues pair each Timestamp with the text PostgreSQL 16 prints
// for it in the ISO DateStyle, which is also the text DriverValue returns.
var timestampProbeValues = []struct {
	name                              string
	year                              int
	month                             time.Month
	day                               int
	hour, minute, second, microsecond int
	text                              string
}{
	{
		name: "exact microseconds", year: 2024, month: time.February, day: 29, hour: 12, minute: 34, second: 56, microsecond: 123456,
		text: "2024-02-29 12:34:56.123456",
	},
	{
		name: "half a second on a leap day", year: 2024, month: time.February, day: 29, hour: 12, minute: 34, second: 56, microsecond: 500000,
		text: "2024-02-29 12:34:56.5",
	},
	{name: "first instant ad", year: 1, month: time.January, day: 1, text: "0001-01-01 00:00:00"},
	{
		name: "last microsecond of 1 bc", year: 0, month: time.December, day: 31, hour: 23, minute: 59, second: 59, microsecond: 999999,
		text: "0001-12-31 23:59:59.999999 BC",
	},
	{name: "january 2 of 1 bc", year: 0, month: time.January, day: 2, text: "0001-01-02 00:00:00 BC"},
	{name: "44 bc", year: -43, month: time.March, day: 15, hour: 12, text: "0044-03-15 12:00:00 BC"},
	{name: "five-digit year with a microsecond", year: 10000, month: time.January, day: 1, microsecond: 1, text: "10000-01-01 00:00:00.000001"},
	{name: "minimum timestamp", year: minDateYear, month: time.November, day: 24, text: minTimestampText},
	{
		name: "maximum timestamp", year: maxTimestampYear, month: time.December, day: 31, hour: 23, minute: 59, second: 59,
		microsecond: 999999, text: maxTimestampText,
	},
}

func timestampProbe(t *testing.T, i int) postgres.Timestamp {
	t.Helper()
	v := timestampProbeValues[i]
	return mustTimestamp(t, mustDate(t, v.year, v.month, v.day), mustTime(t, v.hour, v.minute, v.second, v.microsecond))
}

func TestColumnValueTimestampScanAccepts(t *testing.T) {
	type acceptCase struct {
		name string
		src  any
		want postgres.Timestamp
	}
	// lib/pq parses a timestamp column into a time.Time with a zero offset.
	pqZone := time.FixedZone("", 0)
	var tests []acceptCase
	for i, v := range timestampProbeValues {
		want := timestampProbe(t, i)
		at := time.Date(v.year, v.month, v.day, v.hour, v.minute, v.second, v.microsecond*1000, pqZone)
		tests = append(
			tests,
			acceptCase{v.name + " exact", want, want},
			acceptCase{v.name + " string", v.text, want},
			acceptCase{v.name + " bytes", []byte(v.text), want},
			acceptCase{v.name + " lib/pq time.Time", at, want},
		)
	}
	// Scan keeps the wall clock of a time.Time in its own location; it does
	// not convert to UTC, which would be a different day in both zones.
	leap := mustTimestamp(t, mustDate(t, 2024, time.February, 29), mustTime(t, 1, 2, 3, 4))
	tests = append(
		tests,
		acceptCase{"wall clock at +14:00", time.Date(2024, time.February, 29, 1, 2, 3, 4000, time.FixedZone("", 14*3600)), leap},
		acceptCase{"wall clock at -12:00", time.Date(2024, time.February, 29, 1, 2, 3, 4000, time.FixedZone("", -12*3600)), leap},
		acceptCase{"wall clock in local time", time.Date(2024, time.February, 29, 1, 2, 3, 4000, time.Local), leap},
		acceptCase{"utc instant seen at +14:00", time.Date(2024, time.February, 28, 11, 2, 3, 4000, time.UTC).In(time.FixedZone("", 14*3600)), leap},
	)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTimestamp(t, mustDate(t, 1999, time.December, 31), mustTime(t, 1, 2, 3, 4)))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, sqlext.NewColumnValue(tt.want), value)
		})
	}
}

// Only a nil source is SQL NULL. Every rejected source clears the earlier
// value, and no error quotes the rejected text.
func TestColumnValueTimestampScanRejects(t *testing.T) {
	tests := []struct {
		name string
		src  any
	}{
		{"exact zero Timestamp", postgres.Timestamp{}},
		{"exact Timestamp pointer", new(postgres.Timestamp)},
		{"nanosecond after midnight", time.Date(2024, time.February, 29, 0, 0, 0, 1, time.UTC)},
		{"sub-microsecond fraction", time.Date(7319, time.January, 2, 17, 43, 29, 123456789, time.UTC)},
		{"time.Time before the minimum", time.Date(minDateYear, time.November, 23, 23, 59, 59, 999999000, time.UTC)},
		{"time.Time after the maximum", time.Date(maxTimestampYear+1, time.January, 1, 0, 0, 0, 0, time.UTC)},
		{"text before the minimum", beforeMinTimestampText},
		{"text after the maximum", afterMaxTimestampText},
		{"last Date at midnight", maxDateText + " 00:00:00"},
		{"end of day", timestampLeakDate + " " + timeEndOfDayText},
		{"infinity text", dateInfinityText},
		{"negative infinity bytes", []byte(dateNegativeInfinityText)},
		{"utc offset", timestampLeakDate + " 12:00:00+00"},
		{"offset with minutes", timestampLeakDate + " 12:00:00+05:30"},
		{"offset after a fraction", timestampLeakDate + " 12:00:00.5-08"},
		{"bc with offset", timestampLeakDate + " 12:00:00+00 BC"},
		{"zulu", timestampLeakDate + " 12:00:00Z"},
		{"zone name", timestampLeakDate + " 12:00:00 UTC"},
		{"iso 8601 separator", timestampLeakDate + "T12:00:00"},
		{"date only", timestampLeakDate},
		{"clock only", timeLeakClock},
		{"two spaces", timestampLeakDate + "  12:00:00"},
		{"no seconds", timestampLeakDate + " 12:00"},
		{"trailing fractional zero", timestampLeakDate + " 12:00:00.50"},
		{"seven fraction digits", timestampLeakDate + " 12:00:00.1234567"},
		{"lower-case bc", timestampLeakDate + " 12:00:00 bc"},
		{"bc without space", timestampLeakDate + " 12:00:00BC"},
		{"bc before the clock", timestampLeakDate + " BC 12:00:00"},
		{"double bc", timestampLeakDate + " 12:00:00 BC BC"},
		{"ad suffix", timestampLeakDate + " 12:00:00 AD"},
		{"space before the date", " " + timestampLeakDate + " 12:00:00"},
		{"space after the clock", timestampLeakDate + " 12:00:00 "},
		{"year 0 timestamp", "0000-01-01 00:00:00"},
		{"common-year february 29", timestampLeakYear + "-02-29 00:00:00"},
		{"leading zero beyond four year digits", "0" + timestampLeakDate + " 00:00:00"},
		{"postgres style", "Tue Jan 02 12:00:00 " + timestampLeakYear},
		{"sql style", "01/02/" + timestampLeakYear + " 12:00:00"},
		{"empty timestamp string", ""},
		{"empty timestamp bytes", []byte{}},
		{"typed nil timestamp bytes", []byte(nil)},
		{"int64 timestamp source", int64(7319)},
		{"bool timestamp source", true},
		{"date source", mustDate(t, 2024, time.February, 29)},
		{"time source", mustTime(t, 12, 0, 0, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTimestamp(t, mustDate(t, 2024, time.February, 29), postgres.Time{}))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.Timestamp]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), timestampLeakYear, "errors must not quote the value")
		})
	}
}

// Timestamp, Date, Time and time.Time are distinct members of ColumnType:
// none of their bindings accepts a Timestamp.
func TestColumnValueTimestampIsDistinct(t *testing.T) {
	ts := mustTimestamp(t, mustDate(t, 2024, time.February, 29), postgres.Time{})
	var at sqlext.ColumnValue[time.Time]
	require.ErrorIs(t, at.Scan(ts), sqlext.ErrColumnType)
	assert.True(t, at.IsNull())
	var day sqlext.ColumnValue[postgres.Date]
	require.ErrorIs(t, day.Scan(ts), sqlext.ErrColumnType)
	assert.True(t, day.IsNull())
	var clock sqlext.ColumnValue[postgres.Time]
	require.ErrorIs(t, clock.Scan(ts), sqlext.ErrColumnType)
	assert.True(t, clock.IsNull())
}

func TestColumnValueTimestampNull(t *testing.T) {
	value := sqlext.NewColumnValue(maxTimestamp(t))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.Timestamp]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, postgres.Timestamp{}, value.Value(), "Value of NULL is the zero Timestamp; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())
}

// The zero Timestamp held by NewColumnValue is present, not NULL: DriverValue
// turns it into text that a ::timestamp cast rejects, never into SQL NULL.
func TestColumnValueTimestampInvalidZero(t *testing.T) {
	value := sqlext.NewColumnValue(postgres.Timestamp{})
	assert.False(t, value.IsNull())
	assert.False(t, value.Value().IsValid())
	assert.Equal(t, invalidTimestampText, value.DriverValue())
	assert.NotEqual(t, sqlext.ColumnValue[postgres.Timestamp]{}, value)
}

// DriverValue returns the text PostgreSQL prints, and Scan reads it back to
// the same Timestamp.
func TestColumnValueTimestampDriverValueRoundTrip(t *testing.T) {
	for i, v := range timestampProbeValues {
		t.Run(v.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(timestampProbe(t, i))
			text := value.DriverValue()
			assert.Equal(t, v.text, text)
			var scanned sqlext.ColumnValue[postgres.Timestamp]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for a timestamp column, a time.Time with
// a zero offset, or nil for NULL; and the text of a timestamp::text
// projection, in a []byte or a string.
func TestTypedRowTimestampColumns(t *testing.T) {
	pqZone := time.FixedZone("", 0)
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, timestampColumn},
		Values: [][]driver.Value{
			{time.Date(2024, time.February, 29, 12, 34, 56, 123456000, pqZone), []byte(minTimestampText)},
			{maxTimestampText, time.Date(minDateYear, time.November, 24, 0, 0, 0, 0, pqZone)},
			{maxTimestamp(t), nil},
		},
	})
	var id postgres.Timestamp
	var scheduled sqlext.ColumnValue[postgres.Timestamp]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.Timestamp) error { id = v; return nil }),
		sqlext.BindNullableColumn(timestampColumn, func(v sqlext.ColumnValue[postgres.Timestamp]) error { scheduled = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, timestampProbe(t, 0), id)
	assert.Equal(t, sqlext.NewColumnValue(minTimestamp(t)), scheduled)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, maxTimestamp(t), id)
	assert.Equal(t, sqlext.NewColumnValue(minTimestamp(t)), scheduled)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, maxTimestamp(t), id)
	assert.True(t, scheduled.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowTimestampErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"zero Timestamp":                 postgres.Timestamp{},
		"sub-microsecond time.Time":      time.Date(2024, time.February, 29, 12, 0, 0, 1, time.UTC),
		"infinity bytes":                 []byte(dateInfinityText),
		"-infinity bytes":                []byte(dateNegativeInfinityText),
		"timestamptz text":               []byte("2024-02-29 12:00:00+00"),
		"timestamp out of range":         []byte(afterMaxTimestampText),
		"empty timestamp text":           "",
		"int64 timestamp value":          int64(7),
		"time.Time after the maximum":    time.Date(maxTimestampYear+1, time.January, 1, 0, 0, 0, 0, time.UTC),
		"text before the minimum, bytes": []byte(beforeMinTimestampText),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{timestampColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(timestampColumn, func(sqlext.ColumnValue[postgres.Timestamp]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "scheduled_at"`)
			assert.Zero(t, calls)
		})
	}
}
