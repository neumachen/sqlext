//go:build integration

package postgres_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/postgres"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// timestampTZRangeNullTag tags the probe row that holds SQL NULL.
	timestampTZRangeNullTag = "null tstzrange"
	// timestampTZRangeFactsColumns reads what PostgreSQL itself reports about
	// the tstzrange expression %[1]s: its range functions, and each bound as
	// the Julian day and microseconds since midnight of its UTC wall clock,
	// which the server computes as exact integers whatever the session's
	// TimeZone. The columns match timestampRangeFacts.
	timestampTZRangeFactsColumns = "isempty(%[1]s), lower_inf(%[1]s), upper_inf(%[1]s), lower_inc(%[1]s), upper_inc(%[1]s), " +
		"(lower(%[1]s) AT TIME ZONE 'UTC')::date - 'J0'::date, " +
		"(EXTRACT(EPOCH FROM (lower(%[1]s) AT TIME ZONE 'UTC')::time) * 1000000)::bigint, " +
		"(upper(%[1]s) AT TIME ZONE 'UTC')::date - 'J0'::date, " +
		"(EXTRACT(EPOCH FROM (upper(%[1]s) AT TIME ZONE 'UTC')::time) * 1000000)::bigint"
	// seededTimestampTZRangeFormat is the whole finite range of timestamptz, built
	// by the server from Julian days and whole microseconds in UTC rather
	// than from text this package formats.
	// The DateStyles the session tests switch to.
	sqlDateStyle                 = "SQL, MDY"
	germanDateStyle              = "German, DMY"
	postgresDateStyle            = "Postgres, DMY"
	isoYMDDateStyle              = "ISO, YMD"
	seededTimestampTZRangeFormat = "tstzrange(('J0'::date + '0 microseconds'::interval) AT TIME ZONE 'UTC', " +
		"(('J0'::date + %d) + '%d microseconds'::interval) AT TIME ZONE 'UTC', '[]')"
)

// timestampTZRangeZones are the session TimeZones of timestampTZRangeZoneTexts,
// and UTC, in a fixed order.
func timestampTZRangeZones() []string {
	zones := []string{zoneUTC}
	seen := map[string]bool{zoneUTC: true}
	for _, z := range timestampTZRangeZoneTexts {
		if !seen[z.zone] {
			seen[z.zone] = true
			zones = append(zones, z.zone)
		}
	}
	return zones
}

// facts computes what the server should report for t from its UTC fields,
// as for a tsrange probe.
func (t timestampTZRangeProbe) facts() timestampRangeFacts {
	return timestampRangeProbe{empty: t.empty, lower: t.lower, upper: t.upper}.facts()
}

// createTimestampTZRangeProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createTimestampTZRangeProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_tstzrange_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, during tstzrange)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// insertTimestampTZRangeProbeValues sends every probe value as the text
// DriverValue returns, through the named parameter cast @during::tstzrange,
// and one SQL NULL. It inserts in a session whose TimeZone is
// Pacific/Kiritimati, so that a bound read in the session's zone rather than
// at its explicit offset would be stored fourteen hours off.
func insertTimestampTZRangeProbeValues(t *testing.T, db *sql.DB, table string) {
	t.Helper()
	ctx := testContext(t)
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	_, err = tx.ExecContext(ctx, "SELECT set_config('TimeZone', 'Pacific/Kiritimati', true)")
	require.NoError(t, err)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, during) VALUES (@tag, @during::tstzrange)")
	for _, v := range timestampTZRangeProbeValues {
		_, err = sqlext.ExecContext(ctx, tx, insert, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue(timestampTZRangeColumn, sqlext.NewColumnValue(v.timestampTZRange(t)).DriverValue()))
		require.NoError(t, err, v.name)
	}
	_, err = sqlext.ExecContext(ctx, tx, insert, sqlext.BindParameterValue("tag", timestampTZRangeNullTag),
		sqlext.BindParameterValue(timestampTZRangeColumn, sqlext.ColumnValue[postgres.TimestampTZRange]{}.DriverValue()))
	require.NoError(t, err)
	require.NoError(t, tx.Commit())
}

// The server stores the range DriverValue sends, checked with its own range
// functions and the exact integers of each bound in UTC, so that the check
// depends neither on this package's text nor on the session's TimeZone. In a
// UTC session the server then prints exactly the text DriverValue sent.
// lib/pq returns a tstzrange column as text in a []byte, and NULL as nil,
// which differs from the stored empty range.
func TestPostgresTimestampTZRangeStoresArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampTZRangeProbeTable(t, db)
	insertTimestampTZRangeProbeValues(t, db, table)

	var style string
	require.NoError(t, db.QueryRowContext(testContext(t), "SHOW DateStyle").Scan(&style))
	require.Equal(t, "ISO, MDY", style, "the tests expect the default DateStyle")

	facts := queryTimestampRangeFacts(t, db,
		"SELECT tag, "+fmt.Sprintf(timestampTZRangeFactsColumns, "during")+" FROM "+table+" WHERE during IS NOT NULL")
	want := map[string]timestampRangeFacts{}
	for _, v := range timestampTZRangeProbeValues {
		want[v.name] = v.facts()
	}
	assert.Equal(t, want, facts)

	isNull := queryDateTable(t, db, "SELECT tag, during IS NULL FROM "+table)
	wantNull := map[string]any{timestampTZRangeNullTag: true}
	for _, v := range timestampTZRangeProbeValues {
		wantNull[v.name] = false
	}
	assert.Equal(t, wantNull, isNull, "only NULL is stored as NULL; the empty range is not")

	tx := beginTimestampTZSession(t, db, zoneUTC)
	raw := map[string]any{}
	rows, err := sqlext.QueryContext(testContext(t), tx, prepareStatement(t, "SELECT tag, during FROM "+table))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	for rows.Next() {
		var tag string
		var value any
		require.NoError(t, rows.Scan(&tag, &value))
		raw[tag] = value
	}
	require.NoError(t, rows.Err())
	assert.Len(t, raw, len(timestampTZRangeProbeValues)+1)
	assert.Contains(t, raw, timestampTZRangeNullTag)
	assert.Nil(t, raw[timestampTZRangeNullTag], "lib/pq returns NULL as nil")
	for _, v := range timestampTZRangeProbeValues {
		assert.Equal(t, []byte(v.text), raw[v.name], "%s: lib/pq returns the server's text as []byte", v.name)
	}
}

type timestampTZRangeProbeRow struct {
	Tag      string
	During   sqlext.ColumnValue[postgres.TimestampTZRange]
	Plain    postgres.TimestampTZRange
	PlainSet bool
	Text     sqlext.ColumnValue[postgres.TimestampTZRange]
}

// The same stored ranges are read in sessions with distinct TimeZones,
// including offsets that are not whole hours, historical local mean times
// with offsets in seconds, and POSIX-style zones whose offsets reach 169
// hours, beyond what timestamptz input accepts. The server prints each bound
// as a wall clock in the session's zone, which at the endpoints lies up to a
// week, and a year, outside the finite range, exactly as
// timestampTZRangeZoneTexts records; and the typed RowScanner reads the
// native column and a tstzrange::text projection back into the
// TimestampTZRange that was sent, equal in every session. The server confirms
// that the stored range equals the one DriverValue sends. BindNullableField
// tells NULL from the empty range, and BindField skips its setter for NULL
// only.
func TestPostgresTimestampTZRangeSessionTimeZones(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createTimestampTZRangeProbeTable(t, db)
	insertTimestampTZRangeProbeValues(t, db, table)
	want := map[string]timestampTZRangeProbeRow{timestampTZRangeNullTag: {Tag: timestampTZRangeNullTag}}
	for _, v := range timestampTZRangeProbeValues {
		r := v.timestampTZRange(t)
		want[v.name] = timestampTZRangeProbeRow{Tag: v.name, During: sqlext.NewColumnValue(r), Plain: r, PlainSet: true, Text: sqlext.NewColumnValue(r)}
	}
	read := map[string]map[string]timestampTZRangeProbeRow{}
	for _, zone := range timestampTZRangeZones() {
		t.Run(zone, func(t *testing.T) {
			tx := beginTimestampTZSession(t, db, zone)
			ctx := testContext(t)
			for _, z := range timestampTZRangeZoneTexts {
				if z.zone != zone {
					continue
				}
				var raw any
				var text string
				require.NoError(t, tx.QueryRowContext(ctx, "SELECT during, during::text FROM "+table+" WHERE tag = $1", z.probe).Scan(&raw, &text))
				assert.Equal(t, []byte(z.text), raw, "%s: lib/pq returns the text printed in the session's zone", z.probe)
				assert.Equal(t, z.text, text, z.probe)
			}
			got := scanTimestampTZRangeTable(t, tx, table)
			assert.Equal(t, want, got)
			assert.True(t, got[timestampTZRangeNullTag].During.IsNull(), "SQL NULL is observed as NULL")
			assert.False(t, got[timestampTZRangeNullTag].PlainSet, "BindField skips its setter for SQL NULL")
			empty := got[timestampTZRangeProbeByName(probeEmpty).name]
			assert.False(t, empty.During.IsNull(), "the empty range is not NULL")
			assert.True(t, empty.During.Value().IsEmpty())
			assert.True(t, empty.PlainSet, "BindField calls its setter for the empty range")
			assertStoredTimestampTZRangesEqualSent(t, tx, table)
			read[zone] = got
		})
	}
	for zone, got := range read {
		assert.Equal(t, read[zoneUTC], got, "%s reads the same ranges as UTC", zone)
	}
}

func scanTimestampTZRangeTable(t *testing.T, tx *sql.Tx, table string) map[string]timestampTZRangeProbeRow {
	t.Helper()
	rows, err := sqlext.QueryContext(testContext(t), tx, prepareStatement(t,
		"SELECT tag, during, during AS plain, during::text AS text FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("tag", func(r *timestampTZRangeProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField(timestampTZRangeColumn, func(r *timestampTZRangeProbeRow, v sqlext.ColumnValue[postgres.TimestampTZRange]) error {
			r.During = v
			return nil
		}),
		sqlext.BindField("plain", func(r *timestampTZRangeProbeRow, v postgres.TimestampTZRange) error {
			r.Plain = v
			r.PlainSet = true
			return nil
		}),
		sqlext.BindNullableField("text", func(r *timestampTZRangeProbeRow, v sqlext.ColumnValue[postgres.TimestampTZRange]) error {
			r.Text = v
			return nil
		}),
	)
	require.NoError(t, err)
	got := map[string]timestampTZRangeProbeRow{}
	for rows.Next() {
		var record timestampTZRangeProbeRow
		require.NoError(t, scanner.Scan(&record))
		got[record.Tag] = record
	}
	require.NoError(t, rows.Err())
	return got
}

// assertStoredTimestampTZRangesEqualSent asks the server, in the session of
// tx, whether each stored range equals the one DriverValue sends for it.
func assertStoredTimestampTZRangesEqualSent(t *testing.T, tx *sql.Tx, table string) {
	t.Helper()
	query := prepareStatement(t, "SELECT during = @want::tstzrange FROM "+table+" WHERE tag = @tag")
	for _, v := range timestampTZRangeProbeValues {
		var equal bool
		row, err := sqlext.QueryRowContext(testContext(t), tx, query, sqlext.BindParameterValue("tag", v.name),
			sqlext.BindParameterValue("want", sqlext.NewColumnValue(v.timestampTZRange(t)).DriverValue()))
		require.NoError(t, err, v.name)
		require.NoError(t, row.Scan(&equal), v.name)
		assert.True(t, equal, "%s: the server compares the stored range to the one DriverValue sends", v.name)
	}
}

// The whole finite range of timestamptz, seeded by the server from Julian days
// and microseconds rather than from text this package formats, is read
// exactly in every session, although the wall clocks the server prints at
// extreme offsets lie outside that range. One microsecond beyond either
// endpoint, written at an offset that keeps the wall clock inside the range,
// is out of range on the server, as it is for Scan.
func TestPostgresTimestampTZRangeServerEndpoints(t *testing.T) {
	db := openDisposablePostgres(t)
	whole := timestampTZRangeProbeByName(probeWholeRange).timestampTZRange(t)
	seed := fmt.Sprintf(seededTimestampTZRangeFormat, maxTimestampJulianDay, lastMicrosecondOfDay)
	for _, zone := range timestampTZRangeZones() {
		t.Run(zone, func(t *testing.T) {
			tx := beginTimestampTZSession(t, db, zone)
			var native, text sqlext.ColumnValue[postgres.TimestampTZRange]
			var equal bool
			row, err := sqlext.QueryRowContext(testContext(t), tx, prepareStatement(t,
				"SELECT r, r::text, r = @want::tstzrange FROM (SELECT "+seed+" AS r) AS s"),
				sqlext.BindParameterValue("want", sqlext.NewColumnValue(whole).DriverValue()))
			require.NoError(t, err)
			require.NoError(t, row.Scan(&native, &text, &equal))
			assert.Equal(t, sqlext.NewColumnValue(whole), native)
			assert.Equal(t, sqlext.NewColumnValue(whole), text)
			assert.True(t, equal)
		})
	}

	tx := beginTimestampTZSession(t, db, zoneUTC)
	ctx := testContext(t)
	for _, text := range []string{
		`["4714-11-24 00:00:00+01 BC",)`,
		`["4714-11-23 11:59:59.999999-12 BC",)`,
		`(,"294276-12-31 23:59:59.999999-01")`,
		`(,"294277-01-01 14:00:00+14")`,
	} {
		var value sqlext.ColumnValue[postgres.TimestampTZRange]
		require.ErrorIs(t, value.Scan(text), sqlext.ErrColumnType, text)
		// An error aborts the transaction, so each query runs in a savepoint.
		_, err := tx.ExecContext(ctx, "SAVEPOINT out_of_range")
		require.NoError(t, err)
		var raw any
		err = tx.QueryRowContext(ctx, "SELECT $1::tstzrange", text).Scan(&raw)
		assertTimestampOutOfRange(t, err, text)
		_, err = tx.ExecContext(ctx, "ROLLBACK TO SAVEPOINT out_of_range")
		require.NoError(t, err)
	}
}

// PostgreSQL keeps the bounds and flags of a tstzrange as given, except that
// equal instants that are not both inclusive make the range empty and an
// omitted bound is always exclusive. Input it reads more loosely, such as
// unquoted bounds, white space, zone names, other offset forms and more than
// six fractional digits, it prints in the one form Scan reads. Scan reads
// each result, printed in a session at +05:45, as the TimestampTZRange
// NewTimestampTZRange builds, and the server confirms that it equals the
// range DriverValue sends.
func TestPostgresTimestampTZRangeServerNormalizes(t *testing.T) {
	db := openDisposablePostgres(t)
	tx := beginTimestampTZSession(t, db, zoneKathmandu)
	ctx := testContext(t)
	jan1 := incl(2024, time.January, 1, 0, 0, 0, 0)
	tests := []struct {
		name string
		expr string
		want postgres.TimestampTZRange
	}{
		{
			"inclusive equal instants at two offsets", `'["2024-01-01 00:00:00+00","2024-01-01 05:45:00+05:45"]'::tstzrange`,
			mustTimestampTZRange(t, jan1.tzBound(t), jan1.tzBound(t)),
		},
		{"equal instants, exclusive upper", "tstzrange('2024-01-01 00:00:00+00', '2024-01-01 01:00:00+01', '[)')", postgres.TimestampTZRange{}},
		{"equal instants, exclusive lower", "'(2024-01-01 00:00:00Z,2024-01-01 00:00:00+00:00]'::tstzrange", postgres.TimestampTZRange{}},
		{
			"exclusive bounds a microsecond apart stay non-empty", "'(2024-01-01 00:00:00+00,2024-01-01 00:00:00.000001+00)'::tstzrange",
			timestampTZRangeProbeByName(probeMicrosecondApart).timestampTZRange(t),
		},
		{"inclusive brackets on omitted bounds", "'[,]'::tstzrange", mustTimestampTZRange(t, nil, nil)},
		{"NULL bounds", "tstzrange(NULL, NULL, '[]')", mustTimestampTZRange(t, nil, nil)},
		{"omitted upper given an inclusive bracket", "'[2024-01-01 00:00:00+00,]'::tstzrange", mustTimestampTZRange(t, jan1.tzBound(t), nil)},
		{"EMPTY in upper case", "'EMPTY'::tstzrange", postgres.TimestampTZRange{}},
		{
			"white space, unquoted bounds and zone names", `' ( 2024-01-01 01:00:00 Europe/Berlin , "2024-02-01 00:00:00 UTC" ] '::tstzrange`,
			timestampTZRangeProbeByName(probeLowerOpen).timestampTZRange(t),
		},
		{
			"offsets with zero minutes and seconds", `'["2024-01-01 05:00:00+05:00:00","2024-02-01 00:00:00-00:00")'::tstzrange`,
			timestampTZRangeProbeByName(probeHalfOpen).timestampTZRange(t),
		},
		{
			"sub-microsecond input rounds", `'["2024-01-01 00:00:00.0000004+00","2024-01-01 00:00:00.0000006+00"]'::tstzrange`,
			mustTimestampTZRange(t, jan1.tzBound(t), incl(2024, time.January, 1, 0, 0, 0, 1).tzBound(t)),
		},
		{
			"bc instants with seconds offsets", `'["0044-03-14 20:03:52-15:56:08 BC","0044-03-16 03:58:47+14:58:47 BC")'::tstzrange`,
			timestampTZRangeProbeByName(bcProbe).timestampTZRange(t),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var native, text sqlext.ColumnValue[postgres.TimestampTZRange]
			var equal bool
			row, err := sqlext.QueryRowContext(ctx, tx, prepareStatement(t,
				"SELECT r, r::text, r = @want::tstzrange FROM (SELECT "+tt.expr+" AS r) AS s"),
				sqlext.BindParameterValue("want", sqlext.NewColumnValue(tt.want).DriverValue()))
			require.NoError(t, err)
			require.NoError(t, row.Scan(&native, &text, &equal))
			assert.Equal(t, sqlext.NewColumnValue(tt.want), native)
			assert.Equal(t, sqlext.NewColumnValue(tt.want), text)
			assert.True(t, equal, "the server compares the range to the one DriverValue sends")
		})
	}
}

// PostgreSQL rejects a lower bound after the upper bound, compared as
// instants, as NewTimestampTZRange does, even by a microsecond and whatever
// the flags or the wall clocks.
func TestPostgresTimestampTZRangeRejectsReversedBounds(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	for _, expr := range []string{
		"'[2024-01-02 00:00:00+00,2024-01-01 00:00:00+00]'::tstzrange",
		"tstzrange('2024-01-01 00:00:00.000001+00', '2024-01-01 00:00:00+00', '()')",
		`'["2024-01-01 05:46:00+00","2024-01-01 05:46:00+05:45"]'::tstzrange`,
	} {
		var raw any
		err := db.QueryRowContext(ctx, "SELECT "+expr).Scan(&raw)
		var pqErr *pq.Error
		require.ErrorAs(t, err, &pqErr, expr)
		assert.Equal(t, pq.ErrorCode("22000"), pqErr.Code, "%s: data_exception", expr)
	}
}

// PostgreSQL keeps the bounds infinity and -infinity apart from omitted
// bounds: lower_inf and upper_inf report false for them, and they keep their
// inclusive flag. lib/pq returns their text, which Scan rejects rather than
// reading as unbounded.
func TestPostgresTimestampTZRangeRejectsInfinity(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	tx := beginTimestampTZSession(t, db, zoneUTC)
	tests := []struct {
		expr               string
		text               string
		lowerInf, upperInf bool
	}{
		{"tstzrange('-infinity', 'infinity')", infiniteTimestampRangeText, false, false},
		{"'[-infinity,infinity]'::tstzrange", inclusiveInfiniteTimestampRangeText, false, false},
		{"tstzrange('-infinity', '2024-01-01 00:00:00+00')", `[-infinity,"2024-01-01 00:00:00+00")`, false, false},
		{"tstzrange('2024-01-01 00:00:00+00', 'infinity')", `["2024-01-01 00:00:00+00",infinity)`, false, false},
		{"tstzrange(NULL, 'infinity', '(]')", omittedLowerInfiniteUpperText, true, false},
	}
	for _, tt := range tests {
		t.Run(tt.text, func(t *testing.T) {
			var raw any
			var lowerInf, upperInf bool
			require.NoError(t, tx.QueryRowContext(ctx,
				"SELECT r, lower_inf(r), upper_inf(r) FROM (SELECT "+tt.expr+" AS r) AS s").Scan(&raw, &lowerInf, &upperInf))
			assert.Equal(t, []byte(tt.text), raw)
			assert.Equal(t, tt.lowerInf, lowerInf, "lower_inf")
			assert.Equal(t, tt.upperInf, upperInf, "upper_inf")
			value := sqlext.NewColumnValue(mustTimestampTZRange(t, nil, nil))
			require.ErrorIs(t, value.Scan(raw), sqlext.ErrColumnType)
			assert.True(t, value.IsNull())
		})
	}
}

// The bounds DriverValue sends carry the explicit offset +00 in the ISO form,
// so the server reads the same instants whatever the session's TimeZone and
// DateStyle.
func TestPostgresTimestampTZRangeArgumentIgnoresSessionSettings(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	query := prepareStatement(t, "SELECT "+fmt.Sprintf(timestampTZRangeFactsColumns, "r")+" FROM (SELECT @during::tstzrange AS r) AS s")
	styles := []string{sqlDateStyle, germanDateStyle, postgresDateStyle, isoYMDDateStyle}
	for n, zone := range timestampTZRangeZones() {
		style := styles[n%len(styles)]
		t.Run(zone+" "+style, func(t *testing.T) {
			tx := beginTimestampTZSession(t, db, zone)
			_, err := tx.ExecContext(ctx, "SELECT set_config('DateStyle', $1, true)", style)
			require.NoError(t, err)
			for _, v := range timestampTZRangeProbeValues {
				var got timestampRangeFacts
				row, err := sqlext.QueryRowContext(ctx, tx, query,
					sqlext.BindParameterValue(timestampTZRangeColumn, sqlext.NewColumnValue(v.timestampTZRange(t)).DriverValue()))
				require.NoError(t, err, v.name)
				require.NoError(t, row.Scan(got.dest()...), v.name)
				assert.Equal(t, v.facts(), got, v.name)
			}
		})
	}
}

// The ISO DateStyle prints numeric offsets whatever its date order, and Scan
// reads it; the SQL, German and Postgres DateStyles print zone abbreviations
// and other date orders, which Scan rejects rather than guessing an offset.
func TestPostgresTimestampTZRangeDateStyles(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	probe := timestampTZRangeProbeByName(probeHalfOpen)
	for _, tt := range []struct {
		style string
		text  string
		ok    bool
	}{
		{"ISO, DMY", timestampTZRangeZoneText(zoneKathmandu, probe.name), true},
		{isoYMDDateStyle, timestampTZRangeZoneText(zoneKathmandu, probe.name), true},
		{sqlDateStyle, `["01/01/2024 05:45:00 +0545","02/01/2024 05:45:00 +0545")`, false},
		{germanDateStyle, `["01.01.2024 05:45:00 +0545","01.02.2024 05:45:00 +0545")`, false},
		{postgresDateStyle, `["Mon 01 Jan 05:45:00 2024 +0545","Thu 01 Feb 05:45:00 2024 +0545")`, false},
	} {
		t.Run(tt.style, func(t *testing.T) {
			tx := beginTimestampTZSession(t, db, zoneKathmandu)
			_, err := tx.ExecContext(ctx, "SELECT set_config('DateStyle', $1, true)", tt.style)
			require.NoError(t, err)
			var raw any
			row, err := sqlext.QueryRowContext(ctx, tx, prepareStatement(t, "SELECT @during::tstzrange"),
				sqlext.BindParameterValue(timestampTZRangeColumn, sqlext.NewColumnValue(probe.timestampTZRange(t)).DriverValue()))
			require.NoError(t, err)
			require.NoError(t, row.Scan(&raw))
			assert.Equal(t, []byte(tt.text), raw)
			var value sqlext.ColumnValue[postgres.TimestampTZRange]
			err = value.Scan(raw)
			if tt.ok {
				require.NoError(t, err)
				assert.Equal(t, sqlext.NewColumnValue(probe.timestampTZRange(t)), value)
				return
			}
			require.ErrorIs(t, err, sqlext.ErrColumnType)
			assert.True(t, value.IsNull())
		})
	}
}
