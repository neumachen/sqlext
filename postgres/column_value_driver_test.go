package postgres_test

import (
	"context"
	"database/sql/driver"
	"math"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The cases go through sqlext.ExecContext and database/sql to the in-memory
// driver, so they check what a driver actually receives, not only what
// DriverValue returns. assert.Equal tells a nil interface (NULL) apart from
// text, which is valid data. The cases for the database/sql driver types,
// json.RawMessage and sqlext.Numeric are in package sqlext's test of the same
// name.
func TestColumnValueDriverValueArguments(t *testing.T) {
	zeroTime := time.Time{}
	tests := []struct {
		name string
		arg  driver.Value
		want driver.Value
	}{
		{"uuid is canonical text", sqlext.NewColumnValue(testUUID).DriverValue(), uuidText},
		{"scanned upper-case uuid is canonical text", scannedUUID(t, strings.ToUpper(uuidText)).DriverValue(), uuidText},
		{"uuid nil is text, not NULL", sqlext.NewColumnValue(uuid.Nil).DriverValue(), nilUUIDText},
		{"uuid NULL", sqlext.ColumnValue[uuid.UUID]{}.DriverValue(), nil},
		{"scanned NULL drops previous uuid", scannedNull(t, sqlext.NewColumnValue(testUUID)).DriverValue(), nil},
		{"inet ipv4 host has its full length", sqlext.NewColumnValue(ipv4Host).DriverValue(), ipv4HostText + "/32"},
		{"inet keeps ipv4 host bits", sqlext.NewColumnValue(ipv4HostBits).DriverValue(), ipv4HostBitsText},
		{"inet ipv6 host has its full length", sqlext.NewColumnValue(ipv6Host).DriverValue(), ipv6HostText + "/128"},
		{"inet keeps ipv6 host bits", sqlext.NewColumnValue(ipv6HostBits).DriverValue(), ipv6HostBitsText},
		{"inet keeps ipv4-mapped ipv6", sqlext.NewColumnValue(ipv4Mapped).DriverValue(), ipv4MappedText + "/128"},
		{"scanned bare host is text with its length", scannedInet(t, []byte(ipv6HostText)).DriverValue(), ipv6HostText + "/128"},
		{"invalid prefix is text, not NULL", sqlext.NewColumnValue(netip.Prefix{}).DriverValue(), "invalid Prefix"},
		{"inet NULL", sqlext.ColumnValue[netip.Prefix]{}.DriverValue(), nil},
		{"scanned NULL drops previous inet", scannedNull(t, sqlext.NewColumnValue(ipv4HostBits)).DriverValue(), nil},
		{"cidr ipv4 network", sqlext.NewColumnValue(mustCIDR(t, ipv4NetworkText)).DriverValue(), ipv4NetworkText},
		{"cidr ipv6 network", sqlext.NewColumnValue(mustCIDR(t, ipv6NetworkText)).DriverValue(), ipv6NetworkText},
		{"cidr host has its full length", sqlext.NewColumnValue(mustCIDR(t, ipv4HostText+"/32")).DriverValue(), ipv4HostText + "/32"},
		{"zero CIDR is text, not NULL", sqlext.NewColumnValue(postgres.CIDR{}).DriverValue(), "invalid Prefix"},
		{"cidr NULL", sqlext.ColumnValue[postgres.CIDR]{}.DriverValue(), nil},
		{"scanned NULL drops previous cidr", scannedNull(t, sqlext.NewColumnValue(mustCIDR(t, ipv4NetworkText))).DriverValue(), nil},
		{"interval is signed unit text", sqlext.NewColumnValue(mixedInterval).DriverValue(), mixedIntervalDriverText},
		{"zero Interval is text, not NULL", sqlext.NewColumnValue(postgres.Interval{}).DriverValue(), "+0 months +0 days +0 microseconds"},
		{"reserved Interval is invalid text, not NULL", sqlext.NewColumnValue(reservedMaxInterval).DriverValue(), invalidIntervalText},
		{"interval NULL", sqlext.ColumnValue[postgres.Interval]{}.DriverValue(), nil},
		{"scanned NULL drops previous interval", scannedNull(t, sqlext.NewColumnValue(mixedInterval)).DriverValue(), nil},
		{"date is iso text", sqlext.NewColumnValue(mustDate(t, 2024, time.February, 29)).DriverValue(), "2024-02-29"},
		{"bc date has a bc suffix", sqlext.NewColumnValue(mustDate(t, minDateYear, time.November, 24)).DriverValue(), minDateText},
		{
			"date year is not padded beyond four digits", sqlext.NewColumnValue(mustDate(t, maxDateYear, time.December, 31)).DriverValue(),
			maxDateText,
		},
		{"zero Date is invalid text, not NULL", sqlext.NewColumnValue(postgres.Date{}).DriverValue(), invalidDateText},
		{"date NULL", sqlext.ColumnValue[postgres.Date]{}.DriverValue(), nil},
		{"scanned NULL drops previous date", scannedNull(t, sqlext.NewColumnValue(mustDate(t, 2024, time.February, 29))).DriverValue(), nil},
		{"time trims fractional zeros", sqlext.NewColumnValue(mustTime(t, 12, 34, 56, 500000)).DriverValue(), "12:34:56.5"},
		{"time end of day", sqlext.NewColumnValue(mustTime(t, endOfDayHour, 0, 0, 0)).DriverValue(), timeEndOfDayText},
		{"zero Time is midnight text, not NULL", sqlext.NewColumnValue(postgres.Time{}).DriverValue(), timeStartOfDayText},
		{"time NULL", sqlext.ColumnValue[postgres.Time]{}.DriverValue(), nil},
		{"scanned NULL drops previous time", scannedNull(t, sqlext.NewColumnValue(mustTime(t, endOfDayHour, 0, 0, 0))).DriverValue(), nil},
		{"timestamp is iso text", sqlext.NewColumnValue(timestampProbe(t, 0)).DriverValue(), timestampProbeValues[0].text},
		{"bc timestamp has a bc suffix after the clock", sqlext.NewColumnValue(minTimestamp(t)).DriverValue(), minTimestampText},
		{"timestamp year is not padded beyond four digits", sqlext.NewColumnValue(maxTimestamp(t)).DriverValue(), maxTimestampText},
		{"zero Timestamp is invalid text, not NULL", sqlext.NewColumnValue(postgres.Timestamp{}).DriverValue(), invalidTimestampText},
		{"timestamp NULL", sqlext.ColumnValue[postgres.Timestamp]{}.DriverValue(), nil},
		{"scanned NULL drops previous timestamp", scannedNull(t, sqlext.NewColumnValue(maxTimestamp(t))).DriverValue(), nil},
		{"timestamptz is utc text with an offset", sqlext.NewColumnValue(timestampTZProbe(t, 0)).DriverValue(), timestampTZProbeValues[0].text},
		{"bc timestamptz has the offset before the bc suffix", sqlext.NewColumnValue(minTimestampTZ(t)).DriverValue(), minTimestampTZText},
		{"timestamptz year is not padded beyond four digits", sqlext.NewColumnValue(maxTimestampTZ(t)).DriverValue(), maxTimestampTZText},
		{"go zero time is a timestamptz, not NULL", sqlext.NewColumnValue(mustTimestampTZ(t, zeroTime)).DriverValue(), goZeroTimestampTZText},
		{"zero TimestampTZ is invalid text, not NULL", sqlext.NewColumnValue(postgres.TimestampTZ{}).DriverValue(), invalidTimestampTZText},
		{"timestamptz NULL", sqlext.ColumnValue[postgres.TimestampTZ]{}.DriverValue(), nil},
		{"scanned NULL drops previous timestamptz", scannedNull(t, sqlext.NewColumnValue(maxTimestampTZ(t))).DriverValue(), nil},
		{"daterange is canonical text", sqlext.NewColumnValue(dateRangeProbeValues[0].dateRange(t)).DriverValue(), dateRangeProbeValues[0].text},
		{"bc daterange bounds are quoted", sqlext.NewColumnValue(dateRangeProbeValues[6].dateRange(t)).DriverValue(), dateRangeProbeValues[6].text},
		{"unbounded daterange", sqlext.NewColumnValue(mustDateRange(t, nil, nil)).DriverValue(), "(,)"},
		{"zero DateRange is empty text, not NULL", sqlext.NewColumnValue(postgres.DateRange{}).DriverValue(), emptyDateRangeProbe().text},
		{"daterange NULL", sqlext.ColumnValue[postgres.DateRange]{}.DriverValue(), nil},
		{"scanned NULL drops previous daterange", scannedNull(t, sqlext.NewColumnValue(postgres.DateRange{})).DriverValue(), nil},
		{
			"tsrange keeps its brackets", sqlext.NewColumnValue(timestampRangeProbeByName("exclusive lower, inclusive upper").timestampRange(t)).DriverValue(),
			timestampRangeProbeByName("exclusive lower, inclusive upper").text,
		},
		{
			"bc tsrange bounds keep the suffix inside the quotes", sqlext.NewColumnValue(timestampRangeProbeByName("bc").timestampRange(t)).DriverValue(),
			timestampRangeProbeByName("bc").text,
		},
		{"unbounded tsrange", sqlext.NewColumnValue(mustTimestampRange(t, nil, nil)).DriverValue(), unboundedRangeText},
		{"zero TimestampRange is empty text, not NULL", sqlext.NewColumnValue(postgres.TimestampRange{}).DriverValue(), emptyTimestampRangeText},
		{"tsrange NULL", sqlext.ColumnValue[postgres.TimestampRange]{}.DriverValue(), nil},
		{"scanned NULL drops previous tsrange", scannedNull(t, sqlext.NewColumnValue(postgres.TimestampRange{})).DriverValue(), nil},
		{
			"tstzrange keeps its brackets and sends +00", sqlext.NewColumnValue(
				timestampTZRangeProbeByName(probeLowerOpen).timestampTZRange(t),
			).DriverValue(),
			timestampTZRangeProbeByName(probeLowerOpen).text,
		},
		{"bc tstzrange bounds put the suffix after the offset", sqlext.NewColumnValue(
			timestampTZRangeProbeByName(bcProbe).timestampTZRange(t),
		).DriverValue(), timestampTZRangeProbeByName(bcProbe).text},
		{
			"tstzrange bounds built east of utc are sent in utc", sqlext.NewColumnValue(mustTimestampTZRange(t,
				incl(2024, time.January, 1, 0, 0, 0, 0).tzBoundIn(t, time.FixedZone("", 14*3600)), nil)).DriverValue(),
			timestampTZRangeProbeByName(probeUnboundedAbove).text,
		},
		{"unbounded tstzrange", sqlext.NewColumnValue(mustTimestampTZRange(t, nil, nil)).DriverValue(), unboundedRangeText},
		{
			"zero TimestampTZRange is empty text, not NULL", sqlext.NewColumnValue(postgres.TimestampTZRange{}).DriverValue(),
			emptyTimestampRangeText,
		},
		{"tstzrange NULL", sqlext.ColumnValue[postgres.TimestampTZRange]{}.DriverValue(), nil},
		{"scanned NULL drops previous tstzrange", scannedNull(t, sqlext.NewColumnValue(postgres.TimestampTZRange{})).DriverValue(), nil},
		{
			"int4range is canonical text", sqlext.NewColumnValue(int4RangeKind.probeRange(t, int4RangeKind.probe(intRangeProbeFinite))).DriverValue(),
			int4RangeKind.probe(intRangeProbeFinite).text,
		},
		{"zero Int4Range is empty text, not NULL", sqlext.NewColumnValue(postgres.Int4Range{}).DriverValue(), emptyTimestampRangeText},
		{"int4range NULL", sqlext.ColumnValue[postgres.Int4Range]{}.DriverValue(), nil},
		{
			"int8range keeps the maximum unbounded above",
			sqlext.NewColumnValue(int8RangeKind.probeRange(t, int8RangeKind.probe(intRangeProbeMaximum))).DriverValue(),
			int8RangeKind.probe(intRangeProbeMaximum).text,
		},
		{"unbounded int8range", sqlext.NewColumnValue(int8RangeKind.mustRange(t, nil, nil)).DriverValue(), unboundedRangeText},
		{"zero Int8Range is empty text, not NULL", sqlext.NewColumnValue(postgres.Int8Range{}).DriverValue(), emptyTimestampRangeText},
		{"int8range NULL", sqlext.ColumnValue[postgres.Int8Range]{}.DriverValue(), nil},
		{"scanned NULL drops previous int8range", scannedNull(t, sqlext.NewColumnValue(postgres.Int8Range{})).DriverValue(), nil},
		{
			"numrange keeps every digit and scale", sqlext.NewColumnValue(
				numericRangeProbeByName("adjacent at 60 significant digits").numericRange(t),
			).DriverValue(),
			numericRangeProbeByName("adjacent at 60 significant digits").text,
		},
		{"numrange single number keeps both spellings", sqlext.NewColumnValue(
			numericRangeProbeByName("single number at different scales").numericRange(t),
		).DriverValue(), "[1.0,1.00]"},
		{"unbounded numrange", sqlext.NewColumnValue(mustNumericRange(t, nil, nil)).DriverValue(), unboundedRangeText},
		{"zero NumericRange is empty text, not NULL", sqlext.NewColumnValue(postgres.NumericRange{}).DriverValue(), emptyTimestampRangeText},
		{"numrange NULL", sqlext.ColumnValue[postgres.NumericRange]{}.DriverValue(), nil},
		{"scanned NULL drops previous numrange", scannedNull(t, sqlext.NewColumnValue(mustNumericRange(t, nil, nil))).DriverValue(), nil},
		{"text array is array text", sqlext.NewColumnValue(postgres.NewTextArray("a b", "")).DriverValue(), `{"a b",""}`},
		{"text array null element", sqlext.NewColumnValue(postgres.NewTextArrayWithNulls([]*string{nil})).DriverValue(), nullElementArrayText},
		{"zero TextArray is empty array text, not NULL", sqlext.NewColumnValue(postgres.TextArray{}).DriverValue(), emptyArrayText},
		{"text array NULL", sqlext.ColumnValue[postgres.TextArray]{}.DriverValue(), nil},
		{
			"bigint array keeps its range", sqlext.NewColumnValue(postgres.NewBigIntArray(math.MinInt64, math.MaxInt64)).DriverValue(),
			"{-9223372036854775808,9223372036854775807}",
		},
		{"zero BigIntArray is empty array text, not NULL", sqlext.NewColumnValue(postgres.BigIntArray{}).DriverValue(), emptyArrayText},
		{"bigint array NULL", sqlext.ColumnValue[postgres.BigIntArray]{}.DriverValue(), nil},
		{
			"uuid array is canonical text", sqlext.NewColumnValue(postgres.NewUUIDArray(testUUID, uuid.Nil)).DriverValue(),
			"{" + uuidText + "," + nilUUIDText + "}",
		},
		{"zero UUIDArray is empty array text, not NULL", sqlext.NewColumnValue(postgres.UUIDArray{}).DriverValue(), emptyArrayText},
		{"uuid array NULL", sqlext.ColumnValue[postgres.UUIDArray]{}.DriverValue(), nil},
		{"scanned NULL drops previous uuid array", scannedNull(t, sqlext.NewColumnValue(postgres.NewUUIDArray(testUUID))).DriverValue(), nil},
	}
	stmt := prepareStatement(t, "UPDATE t SET v = @v")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fixture := &scantest.Fixture{}
			db := scantest.OpenDB(t, fixture)
			_, err := sqlext.ExecContext(context.Background(), db, stmt, sqlext.BindParameterValue("v", tt.arg))
			require.NoError(t, err)
			require.Len(t, fixture.ExecArgs, 1)
			args := fixture.ExecArgs[0]
			require.Len(t, args, 1)
			assert.Equal(t, tt.want, args[0])
			assert.IsType(t, tt.want, args[0])
		})
	}
}

// scannedNull returns value after scanning SQL NULL into it. With private
// fields, a scan is the only way an earlier value can precede NULL.
func scannedNull[T sqlext.ColumnType](t *testing.T, value sqlext.ColumnValue[T]) sqlext.ColumnValue[T] {
	t.Helper()
	require.NoError(t, value.Scan(nil))
	return value
}
