//go:build integration

package sqlext_test

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createNumericProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts, holding the full uint64 range.
func createNumericProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_numeric_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, id numeric(20,0) NOT NULL)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// uint64 values travel to PostgreSQL as the base-10 text DriverValue returns,
// cast to numeric(20,0), and come back as numeric text that Scan parses.
func TestPostgresUint64RoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createNumericProbeTable(t, db)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, id) VALUES (@tag, @id::numeric(20,0))")
	selectID := prepareStatement(t, "SELECT id FROM "+table+" WHERE tag = @tag")
	values := map[string]uint64{"max": math.MaxUint64, "above int64": 1 << 63, "int64 max": math.MaxInt64, "zero": 0}

	for tag, want := range values {
		t.Run(tag, func(t *testing.T) {
			ctx := testContext(t)
			_, err := sqlext.ExecContext(ctx, db, insert,
				sqlext.BindParameterValue("tag", tag),
				sqlext.BindParameterValue("id", sqlext.NewColumnValue(want).DriverValue()))
			require.NoError(t, err)

			var exact bool
			require.NoError(t, db.QueryRowContext(ctx,
				"SELECT id = $1::numeric FROM "+table+" WHERE tag = $2", fmt.Sprint(want), tag).Scan(&exact))
			assert.True(t, exact, "the server stores the exact value")

			rows, err := sqlext.QueryContext(ctx, db, selectID, sqlext.BindParameterValue("tag", tag))
			require.NoError(t, err)
			defer func() { require.NoError(t, rows.Close()) }()
			calls := 0
			scanner, err := sqlext.NewRowScanner(rows,
				sqlext.BindField("id", func(got *uint64, v uint64) error { *got = v; calls++; return nil }))
			require.NoError(t, err)
			require.True(t, rows.Next())
			got := uint64(42)
			require.NoError(t, scanner.Scan(&got))
			assert.Equal(t, want, got, "typed field binding")
			assert.Equal(t, 1, calls)
			require.False(t, rows.Next())
			require.NoError(t, rows.Err())
		})
	}
}

// The DriverValue result works as a plain database/sql argument, and
// ColumnValue works as a plain sql.Scanner destination.
func TestPostgresUint64DirectDriverArgument(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	arg := sqlext.NewColumnValue(uint64(math.MaxUint64)).DriverValue()

	// The documented uint64 text input is what lib/pq returns for numeric.
	var raw any
	require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::numeric(20,0)", arg).Scan(&raw))
	assert.Equal(t, []byte("18446744073709551615"), raw)

	var got sqlext.ColumnValue[uint64]
	require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::numeric(20,0)", arg).Scan(&got))
	assert.Equal(t, sqlext.NewColumnValue(uint64(math.MaxUint64)), got)

	var exact bool
	require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::numeric(20,0) = 18446744073709551615::numeric", arg).Scan(&exact))
	assert.True(t, exact)

	require.NoError(t, db.QueryRowContext(ctx, "SELECT NULL::numeric(20,0)").Scan(&got))
	assert.True(t, got.IsNull())

	err := db.QueryRowContext(ctx, "SELECT 18446744073709551616::numeric").Scan(&got)
	require.ErrorIs(t, err, sqlext.ErrColumnType, "one above the uint64 range")
	err = db.QueryRowContext(ctx, "SELECT (-1)::bigint").Scan(&got)
	require.ErrorIs(t, err, sqlext.ErrColumnType, "negative bigint")
}

// smallint, integer and real reach the narrower Go types through the int64 and
// float64 values lib/pq returns for them, and DriverValue's widened values are
// accepted as parameters of those types.
func TestPostgresNarrowNumericColumns(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)
	stmt := prepareStatement(t, `SELECT @small::int2 AS small, @tiny::int2 AS tiny, @port::int4 AS port,
		@count::int8 AS count, @ratio::real AS ratio, 'NaN'::real AS nan, '-Infinity'::real AS ninf`)

	type narrowRow struct {
		small int16
		tiny  uint8
		port  uint16
		count uint32
		ratio float32
		nan   float32
		ninf  float32
	}
	rows, err := sqlext.QueryContext(ctx, db, stmt,
		sqlext.BindParameterValue("small", sqlext.NewColumnValue(int16(math.MinInt16)).DriverValue()),
		sqlext.BindParameterValue("tiny", sqlext.NewColumnValue(uint8(math.MaxUint8)).DriverValue()),
		sqlext.BindParameterValue("port", sqlext.NewColumnValue(uint16(math.MaxUint16)).DriverValue()),
		sqlext.BindParameterValue("count", sqlext.NewColumnValue(uint32(math.MaxUint32)).DriverValue()),
		sqlext.BindParameterValue("ratio", sqlext.NewColumnValue(float32(0.1)).DriverValue()))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		rows,
		sqlext.BindField("small", func(r *narrowRow, v int16) error { r.small = v; return nil }),
		sqlext.BindField("tiny", func(r *narrowRow, v uint8) error { r.tiny = v; return nil }),
		sqlext.BindField("port", func(r *narrowRow, v uint16) error { r.port = v; return nil }),
		sqlext.BindField("count", func(r *narrowRow, v uint32) error { r.count = v; return nil }),
		sqlext.BindField("ratio", func(r *narrowRow, v float32) error { r.ratio = v; return nil }),
		sqlext.BindField("nan", func(r *narrowRow, v float32) error { r.nan = v; return nil }),
		sqlext.BindField("ninf", func(r *narrowRow, v float32) error { r.ninf = v; return nil }),
	)
	require.NoError(t, err)
	require.True(t, rows.Next())
	var got narrowRow
	require.NoError(t, scanner.Scan(&got))
	require.False(t, rows.Next())
	require.NoError(t, rows.Err())

	assert.Equal(t, int16(math.MinInt16), got.small)
	assert.Equal(t, uint8(math.MaxUint8), got.tiny)
	assert.Equal(t, uint16(math.MaxUint16), got.port)
	assert.Equal(t, uint32(math.MaxUint32), got.count)
	assert.Equal(t, float32(0.1), got.ratio) //nolint:testifylint // real round-trips float32 exactly
	assert.True(t, math.IsNaN(float64(got.nan)))
	assert.True(t, math.IsInf(float64(got.ninf), -1))
}

func TestPostgresNarrowNumericOverflow(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	var small sqlext.ColumnValue[int16]
	err := db.QueryRowContext(ctx, "SELECT 32768::int4").Scan(&small)
	require.ErrorIs(t, err, sqlext.ErrColumnType)
	assert.True(t, small.IsNull())

	var ratio sqlext.ColumnValue[float32]
	err = db.QueryRowContext(ctx, "SELECT 1e39::float8").Scan(&ratio)
	require.ErrorIs(t, err, sqlext.ErrColumnType)
	assert.True(t, ratio.IsNull())
}
