package postgres_test

import (
	"database/sql/driver"
	"strings"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	timestampTZRangeColumn = "during"
	// tzJan and tzFeb are quoted ISO tstzrange bounds in UTC for rejected
	// text; they hold timestampRangeLeakYear, so an error that quoted its
	// input would contain it.
	tzJan = `"` + timestampRangeLeakYear + `-01-01 00:00:00+00"`
	tzFeb = `"` + timestampRangeLeakYear + `-02-01 00:00:00+00"`
	// minTimestampTZRangeBound and maxTimestampTZRangeBound are the finite
	// endpoints of timestamptz as PostgreSQL prints them in UTC.
	minTimestampTZRangeBound = "4714-11-24 00:00:00+00 BC"
	maxTimestampTZRangeBound = "294276-12-31 23:59:59.999999+00"
	// omittedLowerInfiniteUpperText is how PostgreSQL prints a range with an
	// omitted lower bound and the inclusive upper bound infinity.
	omittedLowerInfiniteUpperText = "(,infinity]"
	// The probe names other tests and the zone texts refer to.
	probeHalfOpen         = "inclusive lower, exclusive upper"
	probeLowerOpen        = "exclusive lower, inclusive upper"
	probeSingleInstant    = "single instant"
	probeMicrosecondApart = "exclusive bounds a microsecond apart"
	probeUnboundedAbove   = "inclusive lower, unbounded above"
	probeUnboundedBelow   = "unbounded below, inclusive upper"
	probeEmpty            = "empty range"
	probeHistorical       = "historical local mean time"
	probeWholeRange       = "whole range of timestamptz"
	probeFromMinimum      = "exclusive minimum, unbounded above"
	probeToMaximum        = "unbounded below, exclusive maximum"
	bcProbe               = "bc"
	acrossErasProbe       = "across eras"
	probeSummer           = "northern summer"
	// The session TimeZones the zone texts refer to.
	zoneUTC        = "UTC"
	zoneKathmandu  = "Asia/Kathmandu"
	zoneStJohns    = "America/St_Johns"
	zoneKiritimati = "Pacific/Kiritimati"
	// zoneGMTMinus12 is twelve hours west of UTC: POSIX signs are inverted.
	zoneGMTMinus12 = "Etc/GMT+12"
	zoneManila     = "Asia/Manila"
	zoneSitka      = "America/Sitka"
	zoneDublin     = "Europe/Dublin"
	// The POSIX-style zones print the largest offsets PostgreSQL 16 can
	// print: +168 in winter and, by the default daylight saving rule of one
	// hour more, +169 in summer; -168 in winter; and offsets in seconds,
	// which pass the check SET TimeZone makes in January only.
	zonePOSIXEast    = "FOO-167:59:60BAR,M3.2.0,M11.1.0"
	zonePOSIXWest    = "FOO+167:59:60BAR+99:30:30,M3.2.0,M11.1.0"
	zonePOSIXSeconds = "FOO-1BAR-1:00:30,M3.2.0,M11.1.0"
	// zonePOSIXSixteen and zonePOSIXHundred are past the 15:59:59 that
	// timestamptz input accepts, with two- and three-digit hours.
	zonePOSIXSixteen = "FOO-16"
	zonePOSIXHundred = "FOO-100"
)

// timestampTZRangeProbe is a range, with bounds given by their UTC fields, and
// the text PostgreSQL 16 prints for it in the ISO DateStyle in a session whose
// TimeZone is UTC, which is also the text DriverValue returns. A nil bound is
// omitted; empty marks the empty range.
type timestampTZRangeProbe struct {
	name         string
	empty        bool
	lower, upper *timestampRangeEndpoint
	text         string
}

func (t timestampTZRangeProbe) timestampTZRange(test *testing.T) postgres.TimestampTZRange {
	test.Helper()
	if t.empty {
		return postgres.TimestampTZRange{}
	}
	return mustTimestampTZRange(test, t.lower.tzBound(test), t.upper.tzBound(test))
}

// timestampTZRangeProbeByName returns the probe called name.
func timestampTZRangeProbeByName(name string) timestampTZRangeProbe {
	for _, v := range timestampTZRangeProbeValues {
		if v.name == name {
			return v
		}
	}
	panic("no timestamptz range probe " + name)
}

var timestampTZRangeProbeValues = []timestampTZRangeProbe{
	{
		name: probeHalfOpen, lower: incl(2024, time.January, 1, 0, 0, 0, 0), upper: excl(2024, time.February, 1, 0, 0, 0, 0),
		text: `["2024-01-01 00:00:00+00","2024-02-01 00:00:00+00")`,
	},
	{
		name: "inclusive bounds", lower: incl(2024, time.January, 1, 0, 0, 0, 0), upper: incl(2024, time.February, 1, 0, 0, 0, 0),
		text: `["2024-01-01 00:00:00+00","2024-02-01 00:00:00+00"]`,
	},
	{
		name: probeLowerOpen, lower: excl(2024, time.January, 1, 0, 0, 0, 0), upper: incl(2024, time.February, 1, 0, 0, 0, 0),
		text: `("2024-01-01 00:00:00+00","2024-02-01 00:00:00+00"]`,
	},
	{
		name: "exclusive bounds", lower: excl(2024, time.January, 1, 0, 0, 0, 0), upper: excl(2024, time.February, 1, 0, 0, 0, 0),
		text: `("2024-01-01 00:00:00+00","2024-02-01 00:00:00+00")`,
	},
	{
		name: probeSingleInstant, lower: incl(2024, time.February, 29, 12, 34, 56, 123456), upper: incl(2024, time.February, 29, 12, 34, 56, 123456),
		text: `["2024-02-29 12:34:56.123456+00","2024-02-29 12:34:56.123456+00"]`,
	},
	{
		name: probeMicrosecondApart, lower: excl(2024, time.January, 1, 0, 0, 0, 0), upper: excl(2024, time.January, 1, 0, 0, 0, 1),
		text: `("2024-01-01 00:00:00+00","2024-01-01 00:00:00.000001+00")`,
	},
	{
		name: "half a second bounds", lower: incl(2024, time.February, 29, 12, 34, 56, 500000), upper: excl(2024, time.February, 29, 12, 34, 56, 500001),
		text: `["2024-02-29 12:34:56.5+00","2024-02-29 12:34:56.500001+00")`,
	},
	{name: probeUnboundedBelow, upper: incl(2024, time.February, 1, 0, 0, 0, 0), text: `(,"2024-02-01 00:00:00+00"]`},
	{name: "unbounded below, exclusive upper", upper: excl(2024, time.February, 1, 0, 0, 0, 0), text: `(,"2024-02-01 00:00:00+00")`},
	{name: probeUnboundedAbove, lower: incl(2024, time.January, 1, 0, 0, 0, 0), text: `["2024-01-01 00:00:00+00",)`},
	{name: "exclusive lower instant, unbounded above", lower: excl(2024, time.January, 1, 0, 0, 0, 0), text: `("2024-01-01 00:00:00+00",)`},
	{name: "no bounds", text: unboundedRangeText},
	{name: probeEmpty, empty: true, text: emptyTimestampRangeText},
	{
		name: bcProbe, lower: incl(-43, time.March, 15, 12, 0, 0, 0), upper: excl(-43, time.March, 15, 13, 0, 0, 0),
		text: `["0044-03-15 12:00:00+00 BC","0044-03-15 13:00:00+00 BC")`,
	},
	{
		name: acrossErasProbe, lower: excl(0, time.December, 31, 23, 59, 59, 999999), upper: incl(1, time.January, 1, 0, 0, 0, 0),
		text: `("0001-12-31 23:59:59.999999+00 BC","0001-01-01 00:00:00+00"]`,
	},
	{
		name: probeHistorical, lower: incl(1800, time.January, 1, 0, 0, 0, 500000), upper: excl(1850, time.January, 1, 0, 0, 0, 0),
		text: `["1800-01-01 00:00:00.5+00","1850-01-01 00:00:00+00")`,
	},
	{
		name: probeWholeRange, lower: incl(minDateYear, time.November, 24, 0, 0, 0, 0),
		upper: incl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999),
		text:  `["` + minTimestampTZRangeBound + `","` + maxTimestampTZRangeBound + `"]`,
	},
	{
		name: probeFromMinimum, lower: excl(minDateYear, time.November, 24, 0, 0, 0, 0),
		text: `("` + minTimestampTZRangeBound + `",)`,
	},
	{
		name: probeToMaximum, upper: excl(maxTimestampYear, time.December, 31, 23, 59, 59, 999999),
		text: `(,"` + maxTimestampTZRangeBound + `")`,
	},
	{
		name: "upper bound in a five-digit year", lower: incl(9999, time.December, 31, 23, 59, 59, 999999), upper: excl(10000, time.January, 1, 0, 0, 0, 0),
		text: `["9999-12-31 23:59:59.999999+00","10000-01-01 00:00:00+00")`,
	},
	{
		name: probeSummer, lower: incl(2024, time.July, 1, 0, 0, 0, 500000), upper: excl(2024, time.August, 1, 0, 0, 0, 0),
		text: `["2024-07-01 00:00:00.5+00","2024-08-01 00:00:00+00")`,
	},
}

// timestampTZRangeZoneTexts are the texts PostgreSQL 16 prints in the ISO
// DateStyle for stored probe ranges in sessions with other TimeZones, as
// TestPostgresTimestampTZRangeSessionTimeZones checks against the server.
// Each bound is a wall clock at the zone's offset at that instant, which for
// historical instants is a local mean time with an offset in seconds, and in
// POSIX-style zones may have three-digit hours. At the endpoints the wall
// clock lies up to a week, and a year, outside the finite range, and near the
// start of the era the wall clock and the instant fall in different eras.
var timestampTZRangeZoneTexts = []struct{ zone, probe, text string }{
	{zoneKathmandu, probeHalfOpen, `["2024-01-01 05:45:00+05:45","2024-02-01 05:45:00+05:45")`},
	{zoneKathmandu, probeWholeRange, `["4714-11-24 05:41:16+05:41:16 BC","294277-01-01 05:44:59.999999+05:45"]`},
	{zoneKathmandu, acrossErasProbe, `("0001-01-01 05:41:15.999999+05:41:16","0001-01-01 05:41:16+05:41:16"]`},
	{zoneStJohns, probeSingleInstant, `["2024-02-29 09:04:56.123456-03:30","2024-02-29 09:04:56.123456-03:30"]`},
	{zoneStJohns, probeWholeRange, `["4714-11-23 20:29:08-03:30:52 BC","294276-12-31 20:29:59.999999-03:30"]`},
	{zoneStJohns, probeHistorical, `["1799-12-31 20:29:08.5-03:30:52","1849-12-31 20:29:08-03:30:52")`},
	{zoneKiritimati, probeSingleInstant, `["2024-03-01 02:34:56.123456+14","2024-03-01 02:34:56.123456+14"]`},
	{zoneKiritimati, probeWholeRange, `["4714-11-23 13:30:40-10:29:20 BC","294277-01-01 13:59:59.999999+14"]`},
	{zoneKiritimati, probeToMaximum, `(,"294277-01-01 13:59:59.999999+14")`},
	{zoneKiritimati, acrossErasProbe, `("0001-12-31 13:30:39.999999-10:29:20 BC","0001-12-31 13:30:40-10:29:20 BC"]`},
	{zoneGMTMinus12, probeHalfOpen, `["2023-12-31 12:00:00-12","2024-01-31 12:00:00-12")`},
	{zoneGMTMinus12, probeWholeRange, `["4714-11-23 12:00:00-12 BC","294276-12-31 11:59:59.999999-12"]`},
	{zoneGMTMinus12, probeFromMinimum, `("4714-11-23 12:00:00-12 BC",)`},
	{zoneManila, probeWholeRange, `["4714-11-23 08:03:52-15:56:08 BC","294277-01-01 07:59:59.999999+08"]`},
	{zoneManila, probeHistorical, `["1799-12-31 08:03:52.5-15:56:08","1850-01-01 08:03:52+08:03:52")`},
	{zoneManila, bcProbe, `["0044-03-14 20:03:52-15:56:08 BC","0044-03-14 21:03:52-15:56:08 BC")`},
	{zoneSitka, probeWholeRange, `["4714-11-24 14:58:47+14:58:47 BC","294276-12-31 14:59:59.999999-09"]`},
	{zoneSitka, acrossErasProbe, `("0001-01-01 14:58:46.999999+14:58:47","0001-01-01 14:58:47+14:58:47"]`},
	{zoneSitka, bcProbe, `["0044-03-16 02:58:47+14:58:47 BC","0044-03-16 03:58:47+14:58:47 BC")`},
	{zoneDublin, probeWholeRange, `["4714-11-23 23:34:39-00:25:21 BC","294276-12-31 23:59:59.999999+00"]`},
	{zoneDublin, probeHistorical, `["1799-12-31 23:34:39.5-00:25:21","1849-12-31 23:34:39-00:25:21")`},
	{zonePOSIXSixteen, probeHalfOpen, `["2024-01-01 16:00:00+16","2024-02-01 16:00:00+16")`},
	{zonePOSIXHundred, probeHalfOpen, `["2024-01-05 04:00:00+100","2024-02-05 04:00:00+100")`},
	{zonePOSIXEast, probeWholeRange, `["4714-12-01 00:00:00+168 BC","294277-01-07 23:59:59.999999+168"]`},
	{zonePOSIXEast, probeToMaximum, `(,"294277-01-07 23:59:59.999999+168")`},
	{zonePOSIXEast, probeSummer, `["2024-07-08 01:00:00.5+169","2024-08-08 01:00:00+169")`},
	{zonePOSIXEast, bcProbe, `["0044-03-22 13:00:00+169 BC","0044-03-22 14:00:00+169 BC")`},
	{zonePOSIXWest, probeWholeRange, `["4714-11-17 00:00:00-168 BC","294276-12-24 23:59:59.999999-168"]`},
	{zonePOSIXWest, probeFromMinimum, `("4714-11-17 00:00:00-168 BC",)`},
	{zonePOSIXWest, acrossErasProbe, `("0001-12-24 23:59:59.999999-168 BC","0001-12-25 00:00:00-168 BC"]`},
	{zonePOSIXWest, probeSummer, `["2024-06-26 20:29:30.5-99:30:30","2024-07-27 20:29:30-99:30:30")`},
	{zonePOSIXSeconds, probeSummer, `["2024-07-01 01:00:30.5+01:00:30","2024-08-01 01:00:30+01:00:30")`},
	{zonePOSIXSeconds, bcProbe, `["0044-03-15 13:00:30+01:00:30 BC","0044-03-15 14:00:30+01:00:30 BC")`},
}

// timestampTZRangeZoneText returns the text of the probe called probe as
// PostgreSQL prints it in zone.
func timestampTZRangeZoneText(zone, probe string) string {
	for _, z := range timestampTZRangeZoneTexts {
		if z.zone == zone && z.probe == probe {
			return z.text
		}
	}
	panic("no timestamptz range text for " + probe + " in " + zone)
}

func TestColumnValueTimestampTZRangeScanAccepts(t *testing.T) {
	for _, v := range timestampTZRangeProbeValues {
		want := v.timestampTZRange(t)
		for name, src := range map[string]any{"from TimestampTZRange": want, "from string": v.text, "from []byte": []byte(v.text)} {
			t.Run(v.name+" "+name, func(t *testing.T) {
				value := sqlext.NewColumnValue(mustTimestampTZRange(t, nil, nil))
				require.NoError(t, value.Scan(src))
				assert.False(t, value.IsNull())
				assert.Equal(t, sqlext.NewColumnValue(want), value)
			})
		}
	}
}

// The text of a range printed in any session TimeZone reads as the same
// TimestampTZRange: each bound is converted to UTC before the range of
// timestamptz is checked, so the endpoints are read exactly even where their
// wall clock lies outside that range.
func TestColumnValueTimestampTZRangeScanZoneTexts(t *testing.T) {
	for _, z := range timestampTZRangeZoneTexts {
		t.Run(z.zone+" "+z.probe, func(t *testing.T) {
			want := timestampTZRangeProbeByName(z.probe).timestampTZRange(t)
			var value sqlext.ColumnValue[postgres.TimestampTZRange]
			require.NoError(t, value.Scan([]byte(z.text)))
			assert.Equal(t, sqlext.NewColumnValue(want), value)
		})
	}
}

// Every offset form PostgreSQL prints is read, with and without " BC", and
// bounds at different offsets are compared as instants.
func TestColumnValueTimestampTZRangeScanOffsets(t *testing.T) {
	at := func(year int, month time.Month, day, hour, minute, second, microsecond int, inclusive bool) *timestampRangeEndpoint {
		return &timestampRangeEndpoint{year, month, day, hour, minute, second, microsecond, inclusive}
	}
	tests := []struct {
		name         string
		text         string
		lower, upper *timestampRangeEndpoint
	}{
		{"whole hours east", `["2024-01-01 09:00:00+09",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"whole hours west", `(,"2023-12-31 14:00:00-10"]`, nil, at(2024, time.January, 1, 0, 0, 0, 0, true)},
		{"minutes", `["2024-01-01 05:30:00.000001+05:30",)`, at(2024, time.January, 1, 0, 0, 0, 1, true), nil},
		{"seconds", `["2024-01-01 00:19:32+00:19:32",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"zero minutes before seconds", `["2024-01-01 05:00:30+05:00:30",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"half an hour west of utc", `["2023-12-31 23:30:00-00:30",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"largest timestamptz input offset east", `["2024-01-01 15:59:59+15:59:59",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"largest timestamptz input offset west", `["2023-12-31 08:00:01-15:59:59",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"sixteen hours", `["2024-01-01 16:00:00+16",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"two-digit hours with seconds", `["2023-12-29 20:29:30-99:30:30",)`, at(2024, time.January, 3, 0, 0, 0, 0, true), nil},
		{"three-digit hours", `["2024-01-05 04:00:00+100",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"three-digit hours with minutes", `["2024-01-05 04:05:00+100:05",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"three-digit hours with seconds", `["2024-01-07 23:59:59+167:59:59",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"largest offset east", `["2024-01-08 01:00:00+169",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"largest offset west", `["2023-12-24 23:00:00-169",)`, at(2024, time.January, 1, 0, 0, 0, 0, true), nil},
		{"maximum wall clock at +169", `(,"294277-01-08 00:59:59.999999+169"]`, nil, at(maxTimestampYear, time.December, 31, 23, 59, 59, 999999, true)},
		{"minimum wall clock at -169", `["4714-11-16 23:00:00-169 BC",)`, at(minDateYear, time.November, 24, 0, 0, 0, 0, true), nil},
		{
			"fraction and seconds offset, bc wall clock of an ad instant", `("0001-12-31 13:30:40.5-10:29:20 BC",)`,
			at(1, time.January, 1, 0, 0, 0, 500000, false), nil,
		},
		{"local leap day of a utc march", `["2024-02-29 23:00:00-01",)`, at(2024, time.March, 1, 0, 0, 0, 0, true), nil},
		{
			"same instant at two offsets, inclusive", `["2024-01-01 00:00:00+00","2024-01-01 05:45:00+05:45"]`,
			at(2024, time.January, 1, 0, 0, 0, 0, true), at(2024, time.January, 1, 0, 0, 0, 0, true),
		},
		{
			"later wall clock, earlier instant", `["2024-01-01 06:00:00+05:45","2024-01-01 05:00:00+00")`,
			at(2024, time.January, 1, 0, 15, 0, 0, true), at(2024, time.January, 1, 5, 0, 0, 0, false),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var value sqlext.ColumnValue[postgres.TimestampTZRange]
			require.NoError(t, value.Scan(tt.text))
			assert.Equal(t, sqlext.NewColumnValue(mustTimestampTZRange(t, tt.lower.tzBound(t), tt.upper.tzBound(t))), value)
		})
	}
}

// Only a nil source is SQL NULL. Text PostgreSQL accepts as input but never
// prints is rejected, not normalized, and so is every bound outside the
// finite range of timestamptz once converted to UTC. Every rejected source
// clears the earlier value, and no error quotes the rejected text.
func TestColumnValueTimestampTZRangeScanRejects(t *testing.T) {
	const y = timestampRangeLeakYear
	tests := []struct {
		name string
		src  any
	}{
		{"inclusive bracket on omitted upper", "[" + tzJan + ",]"},
		{"inclusive bracket on omitted lower", "[," + tzFeb + ")"},
		{"inclusive brackets without bounds", "[" + "," + "]"},
		{"equal instants, exclusive upper", "[" + tzJan + "," + tzJan + ")"},
		{"equal instants, exclusive lower", "(" + tzJan + "," + tzJan + "]"},
		{"equal exclusive instants", "(" + tzJan + "," + tzJan + ")"},
		{"equal instants at two offsets, exclusive upper", `["` + y + `-01-01 00:00:00+00","` + y + `-01-01 05:45:00+05:45")`},
		{"reversed instants", "[" + tzFeb + "," + tzJan + ")"},
		{"instants reversed by a microsecond", `["` + y + `-01-01 00:00:00.000001+00","` + y + `-01-01 00:00:00+00"]`},
		{"reversed as instants", `["` + y + `-01-01 05:46:00+00","` + y + `-01-01 05:46:00+05:45"]`},
		{"utc microsecond after the maximum", "[" + tzJan + `,"294277-01-01 00:00:00+00")`},
		{"utc microsecond before the minimum", `["4714-11-23 23:59:59.999999+00 BC",` + tzFeb + ")"},
		{"upper bound at the maximum wall clock west of utc", "[" + tzJan + `,"294276-12-31 23:59:59.999999-01")`},
		{"lower bound at the minimum wall clock east of utc", `["4714-11-24 00:00:00+01 BC",` + tzFeb + ")"},
		{"maximum wall clock a microsecond on at +14", "[" + tzJan + `,"294277-01-01 14:00:00+14")`},
		{"minimum wall clock a microsecond back at -12", `["4714-11-23 11:59:59.999999-12 BC",` + tzFeb + ")"},
		{"year beyond the wall clocks printed", "[" + tzJan + `,"9999999-01-01 00:00:00+00")`},
		{"both bounds infinite", infiniteTimestampRangeText},
		{"both bounds infinite and inclusive", inclusiveInfiniteTimestampRangeText},
		{"lower bound -infinity", "[-infinity," + tzFeb + ")"},
		{"upper bound infinity", "[" + tzJan + ",infinity)"},
		{"omitted lower, inclusive infinite upper", omittedLowerInfiniteUpperText},
		{"quoted infinity", `["-infinity",` + tzFeb + ")"},
		{"no offset, tsrange text", `["` + y + `-01-01 00:00:00","` + y + `-02-01 00:00:00")`},
		{"no offset on one bound", `["` + y + `-01-01 00:00:00",` + tzFeb + ")"},
		{"zero offset with minutes", `["` + y + `-01-01 00:00:00+00:00",` + tzFeb + ")"},
		{"negative zero offset", `["` + y + `-01-01 00:00:00-00",` + tzFeb + ")"},
		{"zero minutes printed", `["` + y + `-01-01 05:00:00+05:00",` + tzFeb + ")"},
		{"zero seconds printed", `["` + y + `-01-01 05:30:00+05:30:00",` + tzFeb + ")"},
		{"one-digit offset hours", `["` + y + `-01-01 05:00:00+5",` + tzFeb + ")"},
		{"compact offset", `["` + y + `-01-01 05:30:00+0530",` + tzFeb + ")"},
		{"hours beyond 169", `["` + y + `-01-08 02:00:00+170",` + tzFeb + ")"},
		{"a second beyond 169 hours", `["` + y + `-01-08 01:00:01+169:00:01",` + tzFeb + ")"},
		{"a minute beyond 169 hours", `["` + y + `-01-08 01:01:00+169:01",` + tzFeb + ")"},
		{"three-digit hours below 100", `["` + y + `-01-01 16:00:00+016",` + tzFeb + ")"},
		{"four-digit hours", `["` + y + `-01-01 16:00:00+0016",` + tzFeb + ")"},
		{"maximum wall clock a microsecond on at +169", "[" + tzJan + `,"294277-01-08 01:00:00+169")`},
		{"offset minutes out of range", `["` + y + `-01-01 05:00:00+04:60",` + tzFeb + ")"},
		{"offset seconds out of range", `["` + y + `-01-01 05:00:00+04:59:60",` + tzFeb + ")"},
		{"offset with four fields", `["` + y + `-01-01 05:00:00+04:59:59:01",` + tzFeb + ")"},
		{"double sign", `["` + y + `-01-01 05:00:00+-05",` + tzFeb + ")"},
		{"sign only", `["` + y + `-01-01 05:00:00+",` + tzFeb + ")"},
		{"z suffix", `["` + y + `-01-01 00:00:00Z",` + tzFeb + ")"},
		{"zone abbreviation", `["` + y + `-01-01 00:00:00 UTC",` + tzFeb + ")"},
		{"zone name instead of an offset", `["` + y + `-01-01 00:00:00 Europe/Berlin",` + tzFeb + ")"},
		{"space before the offset", `["` + y + `-01-01 00:00:00 +00",` + tzFeb + ")"},
		{"bc before the offset", `["0044-03-15 12:00:00 BC+00",` + tzFeb + ")"},
		{"bc twice", `["0044-03-15 12:00:00+00 BC BC",` + tzFeb + ")"},
		{"local year zero", `["0000-01-01 00:00:00+00",` + tzFeb + ")"},
		{"impossible local day", `["` + y + `-02-29 23:00:00-01",` + tzFeb + ")"},
		{"local month thirteen", `["` + y + `-13-01 00:00:00+00",` + tzFeb + ")"},
		{"clock at 24:00:00", `["` + y + `-01-01 24:00:00+00",` + tzFeb + ")"},
		{"fraction with a trailing zero", `["` + y + `-01-01 00:00:00.50+00",` + tzFeb + ")"},
		{"nanoseconds", `["` + y + `-01-01 00:00:00.123456789+00",` + tzFeb + ")"},
		{"t separator", `["` + y + `-01-01T00:00:00+00",` + tzFeb + ")"},
		{"unquoted bounds", "[" + y + "-01-01 00:00:00+00," + y + "-02-01 00:00:00+00)"},
		{"quote left open", `["` + y + "-01-01 00:00:00+00," + tzFeb + ")"},
		{"quoted bound without text", `["",` + tzFeb + ")"},
		{"quote escaped inside a bound", `["\"` + y + `-01-01 00:00:00+00",` + tzFeb + ")"},
		{"white space after the comma", "[" + tzJan + ", " + tzFeb + ")"},
		{"white space before the range", " [" + tzJan + "," + tzFeb + ")"},
		{"white space after the range", "[" + tzJan + "," + tzFeb + ") "},
		{"empty in upper case", strings.ToUpper(emptyTimestampRangeText)},
		{"no text in a string", ""},
		{"no text in bytes", []byte{}},
		{"nil bytes", []byte(nil)},
		{"no comma", "[" + tzJan + ")"},
		{"three bounds", "[" + tzJan + "," + tzFeb + "," + tzFeb + ")"},
		{"sql DateStyle", `["01/01/` + y + ` 00:00:00 UTC","02/01/` + y + ` 00:00:00 UTC")`},
		{"german DateStyle", `["01.01.` + y + ` 00:00:00 UTC","01.02.` + y + ` 00:00:00 UTC")`},
		{"postgres DateStyle", `["Mon 01 Jan 00:00:00 ` + y + ` UTC","Thu 01 Feb 00:00:00 ` + y + ` UTC")`},
		{"daterange bounds", "[" + y + "-01-01," + y + "-02-01)"},
		{"tstzrange multirange", "{[" + tzJan + "," + tzFeb + ")}"},
		{"bare timestamptz", y + "-01-01 00:00:00+00"},
		{"TimestampTZ source", mustTimestampTZ(t, time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC))},
		{"TimestampRange source", mustTimestampRange(t, nil, nil)},
		{"time.Time at an instant", time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC)},
		{"int64 instant-like value", int64(1704067200)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(mustTimestampTZRange(t, nil, nil))
			err := value.Scan(tt.src)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Equal(t, sqlext.ColumnValue[postgres.TimestampTZRange]{}, value, "a failed scan clears the earlier value")
			assert.NotContains(t, err.Error(), timestampRangeLeakYear, "errors must not quote the value")
		})
	}
}

// TimestampTZ, TimestampRange, string and TimestampTZRange are distinct
// members of ColumnType: none of the others accepts a TimestampTZRange, and
// TimestampRange does not read tstzrange text.
func TestColumnValueOtherTypesRejectTimestampTZRange(t *testing.T) {
	r := mustTimestampTZRange(t, incl(2024, time.January, 1, 0, 0, 0, 0).tzBound(t), nil)
	var ts sqlext.ColumnValue[postgres.TimestampTZ]
	require.ErrorIs(t, ts.Scan(r), sqlext.ErrColumnType)
	assert.True(t, ts.IsNull())
	var span sqlext.ColumnValue[postgres.TimestampRange]
	require.ErrorIs(t, span.Scan(r), sqlext.ErrColumnType)
	require.ErrorIs(t, span.Scan(sqlext.NewColumnValue(r).DriverValue()), sqlext.ErrColumnType)
	assert.True(t, span.IsNull())
	var text sqlext.ColumnValue[string]
	require.ErrorIs(t, text.Scan(r), sqlext.ErrColumnType)
	assert.True(t, text.IsNull())
}

// SQL NULL and the empty range are different values: NULL is the zero
// ColumnValue and sends nil, while the empty range is a present value and
// sends "empty".
func TestColumnValueTimestampTZRangeNullIsNotEmpty(t *testing.T) {
	value := sqlext.NewColumnValue(mustTimestampTZRange(t, nil, nil))
	require.NoError(t, value.Scan(nil))
	assert.True(t, value.IsNull())
	assert.Equal(t, sqlext.ColumnValue[postgres.TimestampTZRange]{}, value, "SQL NULL clears the earlier value")
	assert.Nil(t, value.DriverValue())

	emptyText := sqlext.NewColumnValue(postgres.TimestampTZRange{}).DriverValue()
	var empty sqlext.ColumnValue[postgres.TimestampTZRange]
	require.NoError(t, empty.Scan(emptyText))
	assert.False(t, empty.IsNull())
	assert.True(t, empty.Value().IsEmpty())
	assert.Equal(t, sqlext.NewColumnValue(postgres.TimestampTZRange{}), empty)
	assert.Equal(t, emptyTimestampRangeText, emptyText)
	assert.NotEqual(t, value, empty)
}

// DriverValue returns the text PostgreSQL prints in a UTC session, with the
// explicit offset "+00", and Scan reads it back to the same TimestampTZRange.
func TestColumnValueTimestampTZRangeDriverValueRoundTrip(t *testing.T) {
	for _, v := range timestampTZRangeProbeValues {
		t.Run(v.name, func(t *testing.T) {
			value := sqlext.NewColumnValue(v.timestampTZRange(t))
			text := value.DriverValue()
			assert.Equal(t, v.text, text)
			var scanned sqlext.ColumnValue[postgres.TimestampTZRange]
			require.NoError(t, scanned.Scan(text))
			assert.Equal(t, value, scanned)
		})
	}
}

// The rows hold what lib/pq returns for a tstzrange column, text in a
// []byte, or nil for NULL; the text of a tstzrange::text projection in a
// string; and an exact TimestampTZRange.
func TestTypedRowTimestampTZRangeColumns(t *testing.T) {
	bounded := timestampTZRangeProbeByName(probeHalfOpen)
	whole := timestampTZRangeProbeByName(probeWholeRange)
	unboundedBelow := timestampTZRangeProbeByName(probeUnboundedBelow)
	kiritimati := timestampTZRangeZoneText(zoneKiritimati, whole.name)
	rows := scantest.OpenRows(t, &scantest.Fixture{
		Columns: []string{idColumn, timestampTZRangeColumn},
		Values: [][]driver.Value{
			{[]byte(bounded.text), []byte(emptyTimestampRangeText)},
			{kiritimati, []byte(whole.text)},
			{unboundedBelow.timestampTZRange(t), nil},
		},
	})
	var id postgres.TimestampTZRange
	var during sqlext.ColumnValue[postgres.TimestampTZRange]
	bindings := []sqlext.ColumnScanner{
		sqlext.BindColumn(idColumn, func(v postgres.TimestampTZRange) error { id = v; return nil }),
		sqlext.BindNullableColumn(timestampTZRangeColumn, func(v sqlext.ColumnValue[postgres.TimestampTZRange]) error { during = v; return nil }),
	}

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, bounded.timestampTZRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(postgres.TimestampTZRange{}), during, "the empty range is a value, not NULL")

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, whole.timestampTZRange(t), id)
	assert.Equal(t, sqlext.NewColumnValue(whole.timestampTZRange(t)), during)

	require.True(t, rows.Next())
	require.NoError(t, scanBindings(rows, bindings))
	assert.Equal(t, unboundedBelow.timestampTZRange(t), id)
	assert.True(t, during.IsNull(), "the nullable binding observes NULL")
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}

func TestTypedRowTimestampTZRangeErrorSkipsSetter(t *testing.T) {
	for name, src := range map[string]driver.Value{
		"inclusive omitted bound bytes":   []byte(`["2024-01-01 00:00:00+00",]`),
		"infinity bounds bytes":           []byte("[-infinity,infinity)"),
		"equal exclusive instants":        []byte(`("2024-01-01 00:00:00+00","2024-01-01 05:45:00+05:45")`),
		"tsrange text":                    []byte(`["2024-01-01 00:00:00","2024-02-01 00:00:00")`),
		"no text":                         "",
		"timestamptz value":               time.Date(2024, time.January, 1, 0, 0, 0, 0, time.UTC),
		"int64 row value":                 int64(7),
		"upper instant after the maximum": []byte(`["2024-01-01 00:00:00+00","294277-01-01 14:00:00+14")`),
	} {
		t.Run(name, func(t *testing.T) {
			rows := scantest.OpenRows(t, &scantest.Fixture{Columns: []string{timestampTZRangeColumn}, Values: [][]driver.Value{{src}}})
			calls := 0
			bindings := []sqlext.ColumnScanner{
				sqlext.BindNullableColumn(timestampTZRangeColumn, func(sqlext.ColumnValue[postgres.TimestampTZRange]) error { calls++; return nil }),
			}
			require.True(t, rows.Next())
			err := scanBindings(rows, bindings)
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.Contains(t, err.Error(), `column "during"`)
			assert.Zero(t, calls)
		})
	}
}
