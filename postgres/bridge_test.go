package postgres_test

import (
	"math"
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The Scan functions are called directly here, not through sqlext.ColumnValue,
// so that the sentinel they wrap is checked across the package boundary: it
// must be sqlext.ErrColumnType itself, not an equal copy. A rejected source
// must also leave *dst as it was.
func TestScanFunctionsRejectWithoutChangingDestination(t *testing.T) {
	day, err := postgres.NewDate(2024, time.February, 29)
	require.NoError(t, err)
	clock, err := postgres.NewTime(12, 34, 56, 0)
	require.NoError(t, err)
	ts, err := postgres.NewTimestamp(day, clock)
	require.NoError(t, err)
	tz, err := postgres.NewTimestampTZ(time.Date(2024, time.February, 29, 12, 34, 56, 0, time.UTC))
	require.NoError(t, err)
	period, err := postgres.NewDateRange(&day, nil)
	require.NoError(t, err)
	span, err := postgres.NewTimestampRange(&postgres.RangeBound[postgres.Timestamp]{Value: ts, Inclusive: true}, nil)
	require.NoError(t, err)
	window, err := postgres.NewTimestampTZRange(nil, &postgres.RangeBound[postgres.TimestampTZ]{Value: tz})
	require.NoError(t, err)
	seatLower, seatUpper := int32(1), int32(10)
	seats, err := postgres.NewInt4Range(&seatLower, &seatUpper)
	require.NoError(t, err)
	serialLower := int64(math.MaxInt64)
	serials, err := postgres.NewInt8Range(&serialLower, nil)
	require.NoError(t, err)
	amount, err := sqlext.ParseNumeric("0.1000000000000000000000000000000000000001")
	require.NoError(t, err)
	amounts, err := postgres.NewNumericRange(&postgres.RangeBound[sqlext.Numeric]{Value: amount, Inclusive: true}, nil)
	require.NoError(t, err)
	network, err := postgres.ParseCIDR("192.168.1.0/24")
	require.NoError(t, err)
	addr := netip.MustParsePrefix("192.168.1.5/24")
	delay := postgres.Interval{Months: 1, Days: 2, Microseconds: 3}
	tags := postgres.NewTextArray("a", "")
	ids := postgres.NewBigIntArray(1)
	refs := postgres.NewUUIDArrayWithNulls([]*uuid.UUID{nil})

	tests := []struct {
		name string
		scan func(src any) (any, error)
		want any
	}{
		{"ScanDate", scanFrom(postgres.ScanDate, day), day},
		{"ScanTime", scanFrom(postgres.ScanTime, clock), clock},
		{"ScanTimestamp", scanFrom(postgres.ScanTimestamp, ts), ts},
		{"ScanTimestampTZ", scanFrom(postgres.ScanTimestampTZ, tz), tz},
		{"ScanDateRange", scanFrom(postgres.ScanDateRange, period), period},
		{"ScanTimestampRange", scanFrom(postgres.ScanTimestampRange, span), span},
		{"ScanTimestampTZRange", scanFrom(postgres.ScanTimestampTZRange, window), window},
		{"ScanInt4Range", scanFrom(postgres.ScanInt4Range, seats), seats},
		{"ScanInt8Range", scanFrom(postgres.ScanInt8Range, serials), serials},
		{"ScanNumericRange", scanFrom(postgres.ScanNumericRange, amounts), amounts},
		{"ScanInterval", scanFrom(postgres.ScanInterval, delay), delay},
		{"ScanCIDR", scanFrom(postgres.ScanCIDR, network), network},
		{"ScanInet", scanFrom(postgres.ScanInet, addr), addr},
		{"ScanTextArray", scanFrom(postgres.ScanTextArray, tags), tags},
		{"ScanBigIntArray", scanFrom(postgres.ScanBigIntArray, ids), ids},
		{"ScanUUIDArray", scanFrom(postgres.ScanUUIDArray, refs), refs},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, src := range []any{nil, int64(1), "not a value"} {
				got, err := tt.scan(src)
				require.ErrorIs(t, err, sqlext.ErrColumnType, "%T", src)
				assert.Equal(t, tt.want, got, "%T", src)
			}
		})
	}
}

// scanFrom scans into a copy of initial, so each call starts from the same
// valid value, and returns the copy as Scan left it.
func scanFrom[T any](scan func(*T, any) error, initial T) func(any) (any, error) {
	return func(src any) (any, error) {
		dst := initial
		err := scan(&dst, src)
		return dst, err
	}
}

// Each Format function and ColumnValue.DriverValue for the same value must
// both return the expected argument text, so that sqlext sends exactly what
// package postgres formats.
func TestFormatFunctionsMatchDriverValue(t *testing.T) {
	day, err := postgres.NewDate(-43, time.March, 15)
	require.NoError(t, err)
	clock, err := postgres.NewTime(23, 59, 59, 500000)
	require.NoError(t, err)
	ts, err := postgres.NewTimestamp(day, clock)
	require.NoError(t, err)
	tz, err := postgres.NewTimestampTZ(time.Date(2024, time.February, 29, 12, 34, 56, 0, time.FixedZone("", 3600)))
	require.NoError(t, err)
	period, err := postgres.NewDateRange(&day, nil)
	require.NoError(t, err)
	span, err := postgres.NewTimestampRange(
		&postgres.RangeBound[postgres.Timestamp]{Value: ts}, &postgres.RangeBound[postgres.Timestamp]{Value: ts, Inclusive: true},
	)
	require.NoError(t, err)
	window, err := postgres.NewTimestampTZRange(&postgres.RangeBound[postgres.TimestampTZ]{Value: tz, Inclusive: true}, nil)
	require.NoError(t, err)
	seatUpper := int32(math.MinInt32)
	seats, err := postgres.NewInt4Range(nil, &seatUpper)
	require.NoError(t, err)
	serialLower, serialUpper := int64(math.MinInt64), int64(math.MaxInt64)
	serials, err := postgres.NewInt8Range(&serialLower, &serialUpper)
	require.NoError(t, err)
	amountLower, err := sqlext.ParseNumeric("-0.000")
	require.NoError(t, err)
	amountUpper, err := sqlext.ParseNumeric("123456789012345678901234567890.123456789012345678901234567890")
	require.NoError(t, err)
	amounts, err := postgres.NewNumericRange(&postgres.RangeBound[sqlext.Numeric]{Value: amountLower},
		&postgres.RangeBound[sqlext.Numeric]{Value: amountUpper, Inclusive: true})
	require.NoError(t, err)
	addr := netip.MustParsePrefix("192.168.1.5/24")
	delay := postgres.Interval{Months: -14, Days: 3, Microseconds: -14706000007}
	null, quoted := "NULL", `a "b"`
	tags := postgres.NewTextArrayWithNulls([]*string{nil, &null, &quoted})
	ids := postgres.NewBigIntArray(math.MinInt64, math.MaxInt64)
	refs := postgres.NewUUIDArray(uuid.Nil)

	tests := []struct {
		name   string
		format string
		driver any
		text   string
	}{
		{"FormatDate", postgres.FormatDate(day), sqlext.NewColumnValue(day).DriverValue(), "0044-03-15 BC"},
		{"FormatTime", postgres.FormatTime(clock), sqlext.NewColumnValue(clock).DriverValue(), "23:59:59.5"},
		{"FormatTimestamp", postgres.FormatTimestamp(ts), sqlext.NewColumnValue(ts).DriverValue(), "0044-03-15 23:59:59.5 BC"},
		{"FormatTimestampTZ", postgres.FormatTimestampTZ(tz), sqlext.NewColumnValue(tz).DriverValue(), "2024-02-29 11:34:56+00:00"},
		{"FormatDateRange", postgres.FormatDateRange(period), sqlext.NewColumnValue(period).DriverValue(), `["0044-03-15 BC",)`},
		{"FormatTimestampRange", postgres.FormatTimestampRange(span), sqlext.NewColumnValue(span).DriverValue(), "empty"},
		{
			"FormatTimestampTZRange", postgres.FormatTimestampTZRange(window), sqlext.NewColumnValue(window).DriverValue(),
			`["2024-02-29 11:34:56+00",)`,
		},
		{"FormatInt4Range", postgres.FormatInt4Range(seats), sqlext.NewColumnValue(seats).DriverValue(), "(,-2147483648)"},
		{
			"FormatInt8Range", postgres.FormatInt8Range(serials), sqlext.NewColumnValue(serials).DriverValue(),
			"[-9223372036854775808,9223372036854775807)",
		},
		{
			"FormatNumericRange", postgres.FormatNumericRange(amounts), sqlext.NewColumnValue(amounts).DriverValue(),
			"(-0.000,123456789012345678901234567890.123456789012345678901234567890]",
		},
		{
			"FormatInterval", postgres.FormatInterval(delay), sqlext.NewColumnValue(delay).DriverValue(),
			mixedIntervalDriverText,
		},
		{"FormatInet", postgres.FormatInet(addr), sqlext.NewColumnValue(addr).DriverValue(), "192.168.1.5/24"},
		{"FormatTextArray", postgres.FormatTextArray(tags), sqlext.NewColumnValue(tags).DriverValue(), `{NULL,"NULL","a \"b\""}`},
		{
			"FormatBigIntArray", postgres.FormatBigIntArray(ids), sqlext.NewColumnValue(ids).DriverValue(),
			"{-9223372036854775808,9223372036854775807}",
		},
		{
			"FormatUUIDArray", postgres.FormatUUIDArray(refs), sqlext.NewColumnValue(refs).DriverValue(),
			"{00000000-0000-0000-0000-000000000000}",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.text, tt.format)
			assert.Equal(t, tt.text, tt.driver)
		})
	}
}
