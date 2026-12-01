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

// createCIDRProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createCIDRProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_cidr_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, net cidr)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

type cidrProbeRow struct {
	Tag string
	Net sqlext.ColumnValue[postgres.CIDR]
}

// The tags sort in the order of the rows.
var cidrProbeValues = []struct {
	tag  string
	text string
}{
	{"a ipv4 network", ipv4NetworkText},
	{"b ipv4 default route", ipv4DefaultRouteText},
	{"c ipv4 host", ipv4HostText + "/32"},
	{"d ipv6 network", ipv6NetworkText},
	{"e ipv6 default route", ipv6DefaultRouteText},
	{"f ipv6 host", ipv6HostText + "/128"},
	{"g sql null", ""},
}

// Networks travel to PostgreSQL as the text DriverValue returns, through the
// named parameter cast @net::cidr, and come back as the text lib/pq returns
// for cidr columns, which always includes the prefix length. /0, full-length
// prefixes and SQL NULL survive in both directions.
func TestPostgresCIDRRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createCIDRProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, net) VALUES (@tag, @net::cidr)")
	want := make([]cidrProbeRow, 0, len(cidrProbeValues))
	for _, v := range cidrProbeValues {
		var value sqlext.ColumnValue[postgres.CIDR]
		if v.text != "" {
			value = sqlext.NewColumnValue(mustCIDR(t, v.text))
		}
		_, err := sqlext.ExecContext(ctx, db, insert,
			sqlext.BindParameterValue("tag", v.tag), sqlext.BindParameterValue("net", value.DriverValue()))
		require.NoError(t, err, v.tag)
		want = append(want, cidrProbeRow{Tag: v.tag, Net: value})
	}

	var raw []any
	rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT net FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	// Rows close themselves, releasing the connection, when Next returns
	// false; the deferred Close covers a failure inside the loop.
	defer func() { require.NoError(t, rows.Close()) }()
	for rows.Next() {
		var r any
		require.NoError(t, rows.Scan(&r))
		raw = append(raw, r)
	}
	require.NoError(t, rows.Err())
	wantRaw := make([]any, 0, len(cidrProbeValues))
	for _, v := range cidrProbeValues {
		if v.text == "" {
			wantRaw = append(wantRaw, nil)
			continue
		}
		wantRaw = append(wantRaw, []byte(v.text))
	}
	assert.Equal(t, wantRaw, raw, "lib/pq returns cidr as text with the prefix length, and NULL as nil")

	typed, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT tag, net FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	scanner, err := sqlext.NewRowScanner(
		typed,
		sqlext.BindField("tag", func(r *cidrProbeRow, v string) error { r.Tag = v; return nil }),
		sqlext.BindNullableField("net", func(r *cidrProbeRow, v sqlext.ColumnValue[postgres.CIDR]) error { r.Net = v; return nil }),
	)
	require.NoError(t, err)
	var scanned []cidrProbeRow
	for typed.Next() {
		record := cidrProbeRow{Net: sqlext.NewColumnValue(mustCIDR(t, "198.51.100.0/24"))}
		require.NoError(t, scanner.Scan(&record))
		scanned = append(scanned, record)
	}
	require.NoError(t, typed.Err())
	require.Equal(t, want, scanned)
	assert.True(t, scanned[len(scanned)-1].Net.IsNull(), "SQL NULL is observed as NULL")
}

// PostgreSQL itself rejects host bits for cidr, so the inet text of an
// address with host bits, which inet stores, is rejected by both the server's
// ::cidr cast and by Scan into a CIDR.
func TestPostgresCIDRRejectsHostBits(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	var raw any
	require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::inet", ipv4HostBitsText).Scan(&raw))
	assert.Equal(t, []byte(ipv4HostBitsText), raw, "inet keeps host bits")

	var cidr sqlext.ColumnValue[postgres.CIDR]
	require.ErrorIs(t, cidr.Scan(raw), sqlext.ErrColumnType)

	err := db.QueryRowContext(ctx, "SELECT $1::cidr", ipv4HostBitsText).Scan(&raw)
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr)
	assert.Equal(t, pq.ErrorCode("22P02"), pqErr.Code, "invalid_text_representation")
}

// The zero CIDR is never sent as SQL NULL: DriverValue returns text that the
// documented ::cidr cast rejects, so nothing is stored.
func TestPostgresCIDRInvalidZeroRejected(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createCIDRProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, net) VALUES (@tag, @net::cidr)")

	_, err := sqlext.ExecContext(ctx, db, insert,
		sqlext.BindParameterValue("tag", "invalid"),
		sqlext.BindParameterValue("net", sqlext.NewColumnValue(postgres.CIDR{}).DriverValue()))
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr)
	assert.Equal(t, pq.ErrorCode("22P02"), pqErr.Code, "invalid_text_representation")

	var count int64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count))
	assert.Zero(t, count)
}
