package postgres_test

import (
	"database/sql/driver"
	"math"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	intervalColumn = "delay"
	// mixedIntervalText is how PostgreSQL prints mixedInterval in the
	// postgres IntervalStyle: years and months share the sign of the months
	// component, while days and the clock carry their own.
	mixedIntervalText = "-1 years -2 mons +3 days -04:05:06.000007"
	// mixedIntervalDriverText is the text DriverValue sends for
	// mixedInterval: each component in its own unit, with its own sign.
	mixedIntervalDriverText = "-14 months +3 days -14706000007 microseconds"
	// overDayIntervalText is how PostgreSQL prints a day and 25 hours: the
	// clock is not folded into the days.
	overDayIntervalText = "1 day 25:00:00"
	// invalidIntervalText is what DriverValue sends for the two reserved
	// combinations; the ::interval cast rejects it.
	invalidIntervalText = "invalid Interval"
	// intervalLeakValue appears only in rejected text, so an error that
	// quoted its input would contain it.
	intervalLeakValue = "7340001"
	hour              = int64(time.Hour / time.Microsecond)
)

var mixedInterval = postgres.Interval{Months: -14, Days: 3, Microseconds: -(4*hour + 5*60e6 + 6e6 + 7)}

// PostgreSQL 17 and later store these two combinations as infinity and
// -infinity. The near values differ in one component and are finite on every
// version.
var (
	reservedMaxInterval = postgres.Interval{Months: math.MaxInt32, Days: math.MaxInt32, Microseconds: math.MaxInt64}
	reservedMinInterval = postgres.Interval{Months: math.MinInt32, Days: math.MinInt32, Microseconds: math.MinInt64}
	nearMaxInterval     = postgres.Interval{Months: math.MaxInt32, Days: math.MaxInt32, Microseconds: math.MaxInt64 - 1}
	nearMinInterval     = postgres.Interval{Months: math.MinInt32, Days: math.MinInt32 + 1, Microseconds: math.MinInt64}
)

func TestColumnValueIntervalScanAccepts(t *testing.T) {
	tests := []struct {
		name string
		src  any
		want postgres.Interval
	}{
		{"exact interval", postgres.Interval{Months: 1, Days: -2, Microseconds: 3}, postgres.Interval{Months: 1, Days: -2, Microseconds: 3}},
		{"exact zero interval", postgres.Interval{}, postgres.Interval{}},
		{"zero clock", "00:00:00", postgres.Interval{}},
		{"mixed signs string", mixedIntervalText, mixedInterval},
		{"mixed signs bytes", []byte(mixedIntervalText), mixedInterval},
		{"singular units", "1 year 1 mon 1 day 00:00:00.000001", postgres.Interval{Months: 13, Days: 1, Microseconds: 1}},
		{"plural units", "2 years 3 mons 4 days", postgres.Interval{Months: 27, Days: 4}},
		{"unit fields only", []byte("-3 days"), postgres.Interval{Days: -3}},
		{"positive clock after negative days", "-1 days +01:00:00", postgres.Interval{Days: -1, Microseconds: hour}},
		{"independently signed years and months", "+1 years -14 mons", postgres.Interval{Months: -2}},
		{"one microsecond", "00:00:00.000001", postgres.Interval{Microseconds: 1}},
		{"negative microsecond", "-00:00:00.000001", postgres.Interval{Microseconds: -1}},
		{"negative clock under an hour", "-00:59:59.999999", postgres.Interval{Microseconds: -(hour - 1)}},
		{"one fractional digit", "00:00:01.5", postgres.Interval{Microseconds: 1500000}},
		{"two fractional digits", "00:00:00.12", postgres.Interval{Microseconds: 120000}},
		{"six fractional digits", "00:00:00.123456", postgres.Interval{Microseconds: 123456}},
		{"clock over 24 hours", "123:00:00.5", postgres.Interval{Microseconds: 123*hour + 500000}},
		{"day and clock over 24 hours", overDayIntervalText, postgres.Interval{Days: 1, Microseconds: 25 * hour}},
		{"59 minutes and seconds", "00:59:59", postgres.Interval{Microseconds: 3599e6}},
		{"maximum months alone", "178956970 years 7 mons", postgres.Interval{Months: math.MaxInt32}},
		{"minimum months as mons", "-2147483648 mons", postgres.Interval{Months: math.MinInt32}},
		{"maximum days alone", "2147483647 days", postgres.Interval{Days: math.MaxInt32}},
		{"minimum days alone", []byte("-2147483648 days"), postgres.Interval{Days: math.MinInt32}},
		{"maximum microseconds alone", "2562047788:00:54.775807", postgres.Interval{Microseconds: math.MaxInt64}},
		{"minimum microseconds alone", []byte("-2562047788:00:54.775808"), postgres.Interval{Microseconds: math.MinInt64}},
		{"maximum but one microsecond", "178956970 years 7 mons 2147483647 days 2562047788:00:54.775806", nearMaxInterval},
		{"minimum but one day", []byte("-178956970 years -8 mons -2147483647 days -2562047788:00:54.775808"), nearMinInterval},
		{"exact maximum but one microsecond", nearMaxInterval, nearMaxInterval},
		{"exact minimum but one day", nearMinInterval, nearMinInterval},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(postgres.Interval{Months: 99, Days: 99, Microseconds: 99})
			require.NoError(t, value.Scan(tt.src))
			assert.False(t, value.IsNull())
			assert.Equal(t, tt.want, value.Value())
		})
	}
}

// Only a nil source is SQL NULL. Every rejected source clears the earlier
// value, and no error quotes the rejected text.
func TestColumnValueIntervalScanRejects(t *testing.T) {
	tests := []struct {
		name string
		src  any
	}{
		{"empty interval string", ""},
		{"empty interval bytes", []byte{}},
		{"typed nil interval bytes", []byte(nil)},
		{"infinity", "infinity"},
		{"negative infinity", []byte("-infinity")},
		{"postgres_verbose style", "@ " + intervalLeakValue + " days ago"},
		{"iso_8601 style", "P" + intervalLeakValue + "D"},
		{"sql_standard year-month", intervalLeakValue + "-2"},
		{"sql_standard day and time", intervalLeakValue + " 4:05:06"},
		{"sql_standard one hour digit", "-1:00:00"},
		{"seven fractional digits", "00:00:00.0000001"},
		{"empty fraction", "00:00:01."},
		{"second fraction", "00:00:01.5.5"},
		{"minutes over 59", "00:60:00"},
		{"seconds over 59", "00:00:60"},
		{"one minute digit", "00:5:00"},
		{"three second digits", "00:00:005"},
		{"missing seconds", "00:00"},
		{"unknown unit", intervalLeakValue + " weeks"},
		{"verbose unit", intervalLeakValue + " hours"},
		{"units out of order", "1 day " + intervalLeakValue + " years"},
		{"duplicate unit", intervalLeakValue + " days 2 days"},
		{"value without unit", intervalLeakValue},
		{"unit without value", "days"},
		{"clock before unit field", "00:00:00 " + intervalLeakValue + " days"},
		{"two clocks", "00:00:00 00:00:00"},
		{"double space", intervalLeakValue + "  days"},
		{"leading space before a field", " " + intervalLeakValue + " days"},
		{"trailing space after a unit", intervalLeakValue + " days "},
		{"tab separator", intervalLeakValue + "\tdays"},
		{"double sign", "--" + intervalLeakValue + " days"},
		{"sign without digits", "- days"},
		{"double clock sign", "+-00:00:01"},
		{"non-ascii digit", "١ day"},
		{"days over int32", "2147483648 days"},
		{"days under int32", "-2147483649 days"},
		{"months over int32", "178956970 years 8 mons"},
		{"months under int32", "-178956970 years -9 mons"},
		{"years over int32", "2147483648 years"},
		{"digits over uint64", "99999999999999999999 days"},
		{"clock over int64", "2562047788:00:54.775808"},
		{"clock under int64", "-2562047788:00:54.775809"},
		{"hours over uint64", "99999999999999999999:00:00"},
		{"int64 interval source", int64(1)},
		{"float64 source", float64(1)},
		{"duration source", time.Second},
		{"bool source", true},
		{"interval pointer", new(postgres.Interval)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mixedInterval)
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.Interval]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), intervalLeakValue, "errors must not quote the value")
		})
	}
}

func TestColumnValueIntervalNull(t *testing.T) {
	value := sqlext.NewColumnValue(mixedInterval)
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.Interval]{}, value, "SQL NULL clears the earlier value")
	assert.Equal(t, postgres.Interval{}, value.Value(), "Value of NULL is the zero Interval; IsNull tells them apart")
	assert.Nil(t, value.DriverValue())
}

// A zero-length interval is present, not NULL, whether built or scanned.
func TestColumnValueIntervalZeroIsNotNull(t *testing.T) {
	var scannedZero sqlext.ColumnValue[postgres.Interval]
	require.NoError(t, scannedZero.Scan([]byte("00:00:00")))
	for name, value := range map[string]sqlext.ColumnValue[postgres.Interval]{
		"built":   sqlext.NewColumnValue(postgres.Interval{}),
		"scanned": scannedZero,
	} {
		t.Run(name, func(t *testing.T) {
			assert.False(t, value.IsNull())
			assert.NotEqual(t, sqlext.ColumnValue[postgres.Interval]{}, value)
			assert.Equal(t, "+0 months +0 days +0 microseconds", value.DriverValue())
		})
	}
}

func TestColumnValueIntervalDriverValue(t *testing.T) {
	tests := []struct {
		name  string
		value postgres.Interval
		want  string
	}{
		{"mixed signs", mixedInterval, mixedIntervalDriverText},
		{"over 24 hours", postgres.Interval{Days: 1, Microseconds: 25 * hour}, "+0 months +1 days +90000000000 microseconds"},
		{"maximum but one microsecond", nearMaxInterval, "+2147483647 months +2147483647 days +9223372036854775806 microseconds"},
		{"minimum but one day", nearMinInterval, "-2147483648 months -2147483647 days -9223372036854775808 microseconds"},
		{"maximum microseconds alone", postgres.Interval{Microseconds: math.MaxInt64}, "+0 months +0 days +9223372036854775807 microseconds"},
		{"minimum microseconds alone", postgres.Interval{Microseconds: math.MinInt64}, "+0 months +0 days -9223372036854775808 microseconds"},
		{"reserved maximum is invalid text", reservedMaxInterval, invalidIntervalText},
		{"reserved minimum is invalid text", reservedMinInterval, invalidIntervalText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sqlext.NewColumnValue(tt.value).DriverValue())
		})
	}
}

// The two combinations PostgreSQL 17 and later reserve for infinity are
// rejected whether they arrive as an exact Interval or as the finite-looking
// text PostgreSQL 16 prints for them, in either spelling of the months.
func TestColumnValueIntervalScanRejectsReserved(t *testing.T) {
	tests := []struct {
		name string
		src  any
	}{
		{"exact reserved maximum", reservedMaxInterval},
		{"exact reserved minimum", reservedMinInterval},
		{"reserved maximum text", "178956970 years 7 mons 2147483647 days 2562047788:00:54.775807"},
		{"reserved minimum text", []byte("-178956970 years -8 mons -2147483648 days -2562047788:00:54.775808")},
		{"reserved maximum as mons", []byte("2147483647 mons 2147483647 days 2562047788:00:54.775807")},
		{"reserved minimum as mons", "-2147483648 mons -2147483648 days -2562047788:00:54.775808"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mixedInterval)
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.Interval]{}, value, "a failed scan clears the earlier value")
		})
	}
}

// A reserved Interval built with NewColumnValue is present, not NULL, and
// DriverValue sends text the ::interval cast rejects, never an infinity.
func TestColumnValueIntervalReservedIsInvalidNotNull(t *testing.T) {
	for _, iv := range []postgres.Interval{reservedMaxInterval, reservedMinInterval} {
		value := sqlext.NewColumnValue(iv)
		assert.False(t, value.IsNull())
		assert.Equal(t, iv, value.Value())
		assert.Equal(t, invalidIntervalText, value.DriverValue())
	}
}

type intervalRecord struct {
	Delay    sqlext.ColumnValue[postgres.Interval]
	Plain    postgres.Interval
	PlainSet bool
}

var intervalRecordFields = []sqlext.FieldBinding[intervalRecord]{
	sqlext.BindNullableField(intervalColumn, func(r *intervalRecord, v sqlext.ColumnValue[postgres.Interval]) error {
		r.Delay = v
		return nil
	}),
	sqlext.BindField(otherColumn, func(r *intervalRecord, v postgres.Interval) error {
		r.Plain = v
		r.PlainSet = true
		return nil
	}),
}

// The rows hold what lib/pq returns for an interval column: text in a
// []byte, or nil for NULL. The string row stands in for drivers that return
// text as a string. BindField skips its setter for NULL but not for a
// zero-length interval.
func TestRowScannerIntervalFields(t *testing.T) {
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{intervalColumn, otherColumn},
		Values: [][]driver.Value{
			{[]byte(mixedIntervalText), overDayIntervalText},
			{postgres.Interval{Days: 2}, []byte("00:00:00")},
			{nil, nil},
		},
	})
	scanner, err := sqlext.NewRowScanner(rows, intervalRecordFields...)
	require.NoError(t, err)

	var got []intervalRecord
	for rows.Next() {
		var record intervalRecord
		require.NoError(t, scanner.Scan(&record))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []intervalRecord{
		{Delay: sqlext.NewColumnValue(mixedInterval), Plain: postgres.Interval{Days: 1, Microseconds: 25 * hour}, PlainSet: true},
		{Delay: sqlext.NewColumnValue(postgres.Interval{Days: 2}), Plain: postgres.Interval{}, PlainSet: true},
		{},
	}, got)
	assert.True(t, got[2].Delay.IsNull(), "SQL NULL is observed as NULL")
}

func TestRowScannerIntervalErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"out of range":         []byte("2147483648 days"),
		"sql_standard":         []byte("1-2 3 4:05:06"),
		"int64 interval value": int64(7),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{intervalColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			scanner, err := sqlext.NewRowScanner(rows,
				sqlext.BindField(intervalColumn, func(*intervalRecord, postgres.Interval) error { calls++; return nil }))
			require.NoError(t, err)
			require.True(t, rows.Next())
			err = scanner.Scan(&intervalRecord{})
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "delay"`)
			assert.Zero(t, calls)
		})
	}
}
