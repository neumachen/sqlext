//go:build integration

package sqlext_test

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createUUIDProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createUUIDProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_uuid_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, id uuid)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// The tags sort in the order of the expected rows.
const (
	zeroUUIDTag     = "all-zero uuid"
	ordinaryUUIDTag = "ordinary uuid"
	nullUUIDTag     = "sql null uuid"
)

type uuidProbeRow struct {
	Tag string
	ID  sqlext.ColumnValue[uuid.UUID]
}

// UUIDs travel to PostgreSQL as the canonical text DriverValue returns, cast
// to uuid, and come back as the text lib/pq returns for uuid columns. The
// all-zero UUID and SQL NULL stay apart in both directions.
func TestPostgresUUIDRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createUUIDProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, id) VALUES (@tag, @id::uuid)")
	values := map[string]sqlext.ColumnValue[uuid.UUID]{
		ordinaryUUIDTag: sqlext.NewColumnValue(testUUID),
		zeroUUIDTag:     sqlext.NewColumnValue(uuid.Nil),
		nullUUIDTag:     {},
	}
	for tag, value := range values {
		_, err := sqlext.ExecContext(ctx, db, insert,
			sqlext.BindParameterValue("tag", tag), sqlext.BindParameterValue("id", value.DriverValue()))
		require.NoError(t, err, tag)
	}

	type stored struct {
		tag    string
		isNull bool
		text   string
	}
	var got []stored
	rows, err := sqlext.QueryContext(ctx, db,
		prepareStatement(t, "SELECT tag, id IS NULL, coalesce(id::text, '') FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	// Rows close themselves, releasing the one connection, when Next returns
	// false; the deferred Close covers a failure inside the loop.
	defer func() { require.NoError(t, rows.Close()) }()
	for rows.Next() {
		var s stored
		require.NoError(t, rows.Scan(&s.tag, &s.isNull, &s.text))
		got = append(got, s)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []stored{
		{tag: zeroUUIDTag, text: nilUUIDText},
		{tag: ordinaryUUIDTag, text: uuidText},
		{tag: nullUUIDTag, isNull: true},
	}, got, "the server stores the all-zero UUID as a value and the zero ColumnValue as SQL NULL")

	typed, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT tag, id FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	var record uuidProbeRow
	scanner, err := sqlext.NewRowScanner(typed, sqlext.DefineColumnBinders(
		sqlext.BindColumn("tag", func(v string) error { record.Tag = v; return nil }),
		sqlext.BindNullableColumn("id", func(v sqlext.ColumnValue[uuid.UUID]) error { record.ID = v; return nil }),
	))
	require.NoError(t, err)
	var scanned []uuidProbeRow
	for typed.Next() {
		record = uuidProbeRow{ID: sqlext.NewColumnValue(uuid.New())}
		require.NoError(t, scanner.Scan())
		scanned = append(scanned, record)
	}
	require.NoError(t, typed.Err())
	require.Equal(t, []uuidProbeRow{
		{Tag: zeroUUIDTag, ID: sqlext.NewColumnValue(uuid.Nil)},
		{Tag: ordinaryUUIDTag, ID: sqlext.NewColumnValue(testUUID)},
		{Tag: nullUUIDTag},
	}, scanned)
	assert.False(t, scanned[0].ID.IsNull(), "the all-zero UUID is not NULL")
	assert.True(t, scanned[2].ID.IsNull(), "SQL NULL is observed as NULL")
}

// lib/pq returns uuid columns as text in a []byte, which ColumnValue parses,
// and bytea as raw bytes, which it rejects even when they are 16 bytes long.
func TestPostgresUUIDColumnTypes(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	var raw any
	require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::uuid", uuidText).Scan(&raw))
	assert.Equal(t, []byte(uuidText), raw)

	var got sqlext.ColumnValue[uuid.UUID]
	require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::uuid", uuidText).Scan(&got))
	assert.Equal(t, sqlext.NewColumnValue(testUUID), got)

	err := db.QueryRowContext(ctx, "SELECT decode(replace($1, '-', ''), 'hex')", uuidText).Scan(&got)
	require.ErrorIs(t, err, sqlext.ErrColumnType, "16 raw bytea bytes")
	assert.True(t, got.IsNull())
}
