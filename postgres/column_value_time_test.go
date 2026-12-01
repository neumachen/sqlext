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
	timeColumn = "clock"
	// timeStartOfDayText and timeEndOfDayText are the text PostgreSQL prints
	// for the zero Time and for 24:00:00.
	timeStartOfDayText = "00:00:00"
	timeEndOfDayText   = "24:00:00"
	// timeLeakClock appears only in rejected text, so an error that quoted its
	// input would contain it.
	timeLeakClock = "17:43:29"
)

// timeProbeValues pair each Time with the text PostgreSQL 16 prints for it,
// which is also the text DriverValue returns.
var timeProbeValues = []struct {
	name                              string
	hour, minute, second, microsecond int
	text                              string
}{
	{name: "start of day", text: timeStartOfDayText},
	{name: "first microsecond of the day", microsecond: 1, text: timeStartOfDayText + ".000001"},
	{name: "twelve noon", hour: 12, text: "12:00:00"},
	{name: "half a second", hour: 12, minute: 34, second: 56, microsecond: 500000, text: "12:34:56.5"},
	{name: "fractional microseconds", hour: 7, minute: 8, second: 9, microsecond: 10203, text: "07:08:09.010203"},
	{name: "last microsecond of the day", hour: 23, minute: 59, second: 59, microsecond: 999999, text: "23:59:59.999999"},
	{name: "end of day", hour: endOfDayHour, text: timeEndOfDayText},
}

func TestColumnValueTimeScanAccepts(t *testing.T) {
	type acceptCase struct {
		name string
		src  any
		want postgres.Time
	}
	var tests []acceptCase
	for _, v := range timeProbeValues {
		want := mustTime(t, v.hour, v.minute, v.second, v.microsecond)
		tests = append(
			tests,
			acceptCase{v.name + " exact", want, want},
			acceptCase{v.name + " string", v.text, want},
			acceptCase{v.name + " bytes", []byte(v.text), want},
		)
		if v.hour < endOfDayHour {
			// lib/pq parses a time column into January 1 of year 0 in UTC.
			pq := time.Date(0, time.January, 1, v.hour, v.minute, v.second, v.microsecond*1000, time.UTC)
			tests = append(tests, acceptCase{v.name + " lib/pq time.Time", pq, want})
		}
	}
	// Scan reads the clock of a time.Time in its own location, whatever its
	// date and zone, without converting it.
	last := mustTime(t, 23, 59, 59, 999999)
	tests = append(
		tests,
		acceptCase{"clock at +14:00", time.Date(2024, time.February, 29, 23, 59, 59, 999999000, time.FixedZone("", 14*3600)), last},
		acceptCase{"clock at -12:00", time.Date(1999, time.December, 31, 23, 59, 59, 999999000, time.FixedZone("", -12*3600)), last},
		acceptCase{"clock in local time", time.Date(2024, time.July, 1, 23, 59, 59, 999999000, time.Local), last},
	)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTime(t, 1, 2, 3, 4))
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, sqlext.NewColumnValue(tt.want), value)
		})
	}
}

// libPQEndOfDay is the time.Time lib/pq decodes a native 24:00:00 into, since
// time.Time has no hour 24: midnight of the next day, January 2 of year 0.
var libPQEndOfDay = time.Date(0, time.January, 2, 0, 0, 0, 0, time.UTC)

// Scan rejects the encoding lib/pq uses for 24:00:00, in any location with a
// zero offset, rather than read it as midnight, the start of a day, and its
// error points to time::text, which reads the end of the day exactly.
func TestColumnValueTimeScanRejectsLibPQEndOfDay(t *testing.T) {
	for name, src := range map[string]time.Time{
		"lib/pq utc":              libPQEndOfDay,
		"unnamed zero offset":     time.Date(0, time.January, 2, 0, 0, 0, 0, time.FixedZone("", 0)),
		"named zero offset":       time.Date(0, time.January, 2, 0, 0, 0, 0, time.FixedZone("GMT", 0)),
		"same instant re-located": libPQEndOfDay.In(time.FixedZone("", 0)),
	} {
		t.Run(name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTime(t, 1, 2, 3, 4))
			err := value.Scan(src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), "time::text")
			assert.True(t, value.IsNull(), "a failed scan clears the earlier value")
		})
	}
	var text sqlext.ColumnValue[postgres.Time]
	require.NoError(t, text.Scan(timeEndOfDayText))
	endOfDay := sqlext.NewColumnValue(mustTime(t, endOfDayHour, 0, 0, 0))
	assert.Equal(t, endOfDay, text, "time::text reads the end of the day")
	assert.NotEqual(t, sqlext.NewColumnValue(postgres.Time{}), text, "the end of the day is not midnight")
	assert.NotEqual(t, sqlext.ColumnValue[postgres.Time]{}, text, "the end of the day is not NULL")
}

// Only the exact encoding is reserved: a time.Time that differs from it in
// any field, or that shows the same instant in a zone with a non-zero offset,
// is read by its clock in its own location as usual.
func TestColumnValueTimeScanNearLibPQEndOfDay(t *testing.T) {
	plusOne := time.FixedZone("", 3600)
	tests := []struct {
		name string
		src  time.Time
		want postgres.Time
	}{
		{"lib/pq midnight of january 1", time.Date(0, time.January, 1, 0, 0, 0, 0, time.UTC), postgres.Time{}},
		{"january 3 of year 0", time.Date(0, time.January, 3, 0, 0, 0, 0, time.UTC), postgres.Time{}},
		{"february 2 of year 0", time.Date(0, time.February, 2, 0, 0, 0, 0, time.UTC), postgres.Time{}},
		{"january 2 of year 1", time.Date(1, time.January, 2, 0, 0, 0, 0, time.UTC), postgres.Time{}},
		{"january 2 of year -1", time.Date(-1, time.January, 2, 0, 0, 0, 0, time.UTC), postgres.Time{}},
		{"one microsecond later", time.Date(0, time.January, 2, 0, 0, 0, 1000, time.UTC), mustTime(t, 0, 0, 0, 1)},
		{"one second later", time.Date(0, time.January, 2, 0, 0, 1, 0, time.UTC), mustTime(t, 0, 0, 1, 0)},
		{"one minute later", time.Date(0, time.January, 2, 0, 1, 0, 0, time.UTC), mustTime(t, 0, 1, 0, 0)},
		{"one hour later", time.Date(0, time.January, 2, 1, 0, 0, 0, time.UTC), mustTime(t, 1, 0, 0, 0)},
		{"local midnight at +01:00", time.Date(0, time.January, 2, 0, 0, 0, 0, plusOne), postgres.Time{}},
		{"same instant at +01:00", libPQEndOfDay.In(plusOne), mustTime(t, 1, 0, 0, 0)},
		{"same instant at -01:00", libPQEndOfDay.In(time.FixedZone("", -3600)), mustTime(t, 23, 0, 0, 0)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var value sqlext.ColumnValue[postgres.Time]
			require.NoError(t, value.Scan(tt.src))
			assert.Equal(t, sqlext.NewColumnValue(tt.want), value)
		})
	}
}

// Only a nil source is SQL NULL. Every rejected source clears the earlier
// value, and no error quotes the rejected text.
func TestColumnValueTimeScanRejects(t *testing.T) {
	plusFive := time.FixedZone("", 5*3600)
	tests := []struct {
		name string
		src  any
	}{
		{"one nanosecond after midnight", time.Date(0, time.January, 1, 0, 0, 0, 1, time.UTC)},
		{"sub-microsecond fraction", time.Date(0, time.January, 1, 17, 43, 29, 123456789, time.UTC)},
		{"sub-microsecond fraction in a zone", time.Date(2024, time.February, 29, 23, 59, 59, 999999999, plusFive)},
		{"text one microsecond past 24:00:00", "24:00:00.000001"},
		{"second after the end of the day", "24:00:01"},
		{"minute after the end of the day", "24:01:00"},
		{"hour 25", "25:00:00"},
		{"minute 60", "17:60:29"},
		{"second 60", "17:43:60"},
		{"seven fractional digits", timeLeakClock + ".1234567"},
		{"rounding to the end of the day", "23:59:59.9999995"},
		{"trailing fractional zero", timeLeakClock + ".50"},
		{"zero fraction", timeLeakClock + ".0"},
		{"empty fraction", timeLeakClock + "."},
		{"comma fraction", timeLeakClock + ",5"},
		{"signed fraction", timeLeakClock + ".+5"},
		{"no seconds", "17:43"},
		{"one-digit hour", "7:43:29"},
		{"three-digit hour", "017:43:29"},
		{"utc offset", timeLeakClock + "+00"},
		{"utc offset with minutes", timeLeakClock + "+05:30"},
		{"zulu", timeLeakClock + "Z"},
		{"zone name", timeLeakClock + " UTC"},
		{"meridiem", timeLeakClock + " PM"},
		{"space before the hour", " " + timeLeakClock},
		{"space after the seconds", timeLeakClock + " "},
		{"plus-signed hour", "+" + timeLeakClock},
		{"minus-signed hour", "-" + timeLeakClock},
		{"signed minute", "17:+3:29"},
		{"iso prefix", "T" + timeLeakClock},
		{"dash separators", "17-43-29"},
		{"no separators", "174329"},
		{"timestamp text", "2024-02-29 " + timeLeakClock},
		{"interval text", "1 day " + timeLeakClock},
		{"special input allballs", "allballs"},
		{"arabic-indic minute digit", "17:4٣:29"},
		{"empty time string", ""},
		{"empty time bytes", []byte{}},
		{"typed nil time bytes", []byte(nil)},
		{"int64 time source", int64(174329)},
		{"float64 time source", 17.43},
		{"bool time source", false},
		{"date source", mustDate(t, 2024, time.February, 29)},
		{"interval source", postgres.Interval{Microseconds: 1}},
		{"exact Time pointer", new(postgres.Time)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTime(t, 1, 2, 3, 4))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.Time]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), "43", "errors must not quote the value")
		})
	}
}

// Time and time.Time are distinct members of ColumnType: a time.Time binding
// does not accept a Time.
func TestColumnValueTimeOfDayIsNotTimeTime(t *testing.T) {
	var value sqlext.ColumnValue[time.Time]
	require.ErrorIs(t, value.Scan(mustTime(t, 12, 0, 0, 0)), sqlext.ErrColumnType)
	assert.True(t, value.IsNull())
}

// SQL NULL and midnight, the zero Time, are different values: NULL is the
// zero ColumnValue and sends nil, midnight is present and sends its text.
func TestColumnValueTimeNullIsNotMidnight(t *testing.T) {
	value := sqlext.NewColumnValue(mustTime(t, 23, 59, 59, 999999))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.Time]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, postgres.Time{}, value.Value(), "Value of NULL is the zero Time; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())

	midnight := sqlext.NewColumnValue(postgres.Time{})
	assert.False(t, midnight.IsNull())
	assert.Equal(t, timeStartOfDayText, midnight.DriverValue())
	assert.NotEqual(t, value, midnight)
}

// DriverValue returns the text PostgreSQL prints, and Scan reads it back to
// the same Time.
func TestColumnValueTimeDriverValueRoundTrip(t *testing.T) {
	for _, v := range timeProbeValues {
		t.Run(v.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTime(t, v.hour, v.minute, v.second, v.microsecond))
			text := value.DriverValue()
			assert.Equal(t, v.text, text)
			var scanned sqlext.ColumnValue[postgres.Time]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for a time column, a time.Time on January
// 1 of year 0 in UTC, or nil for NULL; and the text of a time::text
// projection, in a []byte or a string.
func TestTypedRowTimeColumns(t *testing.T) {
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, timeColumn},
		Values: [][]driver.Value{
			{time.Date(0, time.January, 1, 23, 59, 59, 999999000, time.UTC), []byte(timeEndOfDayText)},
			{timeStartOfDayText, time.Date(0, time.January, 1, 7, 8, 9, 10203000, time.UTC)},
			{mustTime(t, 12, 34, 56, 500000), nil},
		},
	})
	var id postgres.Time
	var clock sqlext.ColumnValue[postgres.Time]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.Time) error { id = v; return nil }),
		sqlext.BindNullableColumn(timeColumn, func(v sqlext.ColumnValue[postgres.Time]) error { clock = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustTime(t, 23, 59, 59, 999999), id)
	assert.Equal(t, sqlext.NewColumnValue(mustTime(t, endOfDayHour, 0, 0, 0)), clock)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, postgres.Time{}, id)
	assert.Equal(t, sqlext.NewColumnValue(mustTime(t, 7, 8, 9, 10203)), clock)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, mustTime(t, 12, 34, 56, 500000), id)
	assert.True(t, clock.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowTimeErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"sub-microsecond time.Time": time.Date(0, time.January, 1, 12, 0, 0, 1, time.UTC),
		"after the end of the day":  []byte("24:00:00.5"),
		"timetz text":               []byte("12:00:00+00"),
		"empty time text":           "",
		"int64 time value":          int64(7),
		"lib/pq end of day":         libPQEndOfDay,
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{timeColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(timeColumn, func(sqlext.ColumnValue[postgres.Time]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "clock"`)
			assert.Zero(t, calls)
		})
	}
}
