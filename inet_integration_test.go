//go:build integration

package sqlext_test

import (
	"context"
	"database/sql"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createInetProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createInetProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_inet_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, addr inet)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

// The tags sort in the order of the expected rows.
const (
	ipv4HostTag     = "a ipv4 host"
	ipv4HostBitsTag = "b ipv4 host bits"
	ipv6HostTag     = "c ipv6 host"
	ipv6HostBitsTag = "d ipv6 host bits"
	ipv4MappedTag   = "e ipv4-mapped ipv6"
	nullInetTag     = "f sql null"
)

type inetProbeRow struct {
	Tag  string
	Addr sqlext.ColumnValue[netip.Prefix]
}

// Prefixes travel to PostgreSQL as the text DriverValue returns, through the
// named parameter cast @addr::inet, and come back as the text lib/pq returns
// for inet columns, which omits a full-length prefix. Host bits, the
// IPv4-mapped form and SQL NULL survive in both directions.
func TestPostgresInetRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createInetProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, addr) VALUES (@tag, @addr::inet)")
	values := map[string]sqlext.ColumnValue[netip.Prefix]{
		ipv4HostTag:     sqlext.NewColumnValue(ipv4Host),
		ipv4HostBitsTag: sqlext.NewColumnValue(ipv4HostBits),
		ipv6HostTag:     sqlext.NewColumnValue(ipv6Host),
		ipv6HostBitsTag: sqlext.NewColumnValue(ipv6HostBits),
		ipv4MappedTag:   sqlext.NewColumnValue(ipv4Mapped),
		nullInetTag:     {},
	}
	for tag, value := range values {
		_, err := sqlext.ExecContext(ctx, db, insert,
			sqlext.BindParameterValue("tag", tag), sqlext.BindParameterValue("addr", value.DriverValue()))
		require.NoError(t, err, tag)
	}

	type stored struct {
		tag     string
		isNull  bool
		host    string
		maskLen int64
		family  int64
	}
	var got []stored
	rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t,
		"SELECT tag, addr IS NULL, coalesce(host(addr), ''), coalesce(masklen(addr), -1), coalesce(family(addr), 0) FROM "+
			table+" ORDER BY tag"))
	require.NoError(t, err)
	// Rows close themselves, releasing the one connection, when Next returns
	// false; the deferred Close covers a failure inside the loop.
	defer func() { require.NoError(t, rows.Close()) }()
	for rows.Next() {
		var s stored
		require.NoError(t, rows.Scan(&s.tag, &s.isNull, &s.host, &s.maskLen, &s.family))
		got = append(got, s)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []stored{
		{tag: ipv4HostTag, host: ipv4HostText, maskLen: 32, family: 4},
		{tag: ipv4HostBitsTag, host: ipv4HostText, maskLen: 24, family: 4},
		{tag: ipv6HostTag, host: ipv6HostText, maskLen: 128, family: 6},
		{tag: ipv6HostBitsTag, host: ipv6HostText, maskLen: 64, family: 6},
		{tag: ipv4MappedTag, host: ipv4MappedText, maskLen: 128, family: 6},
		{tag: nullInetTag, isNull: true, maskLen: -1},
	}, got, "the server keeps host bits and the IPv4-mapped form, and stores the zero ColumnValue as SQL NULL")

	typed, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT tag, addr FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, typed.Close()) }()
	var record inetProbeRow
	scanner, err := sqlext.NewRowScanner(typed, sqlext.DefineColumnBinders(
		sqlext.BindColumn("tag", func(v string) error { record.Tag = v; return nil }),
		sqlext.BindNullableColumn("addr", func(v sqlext.ColumnValue[netip.Prefix]) error { record.Addr = v; return nil }),
	))
	require.NoError(t, err)
	var scanned []inetProbeRow
	for typed.Next() {
		record = inetProbeRow{Addr: sqlext.NewColumnValue(netip.MustParsePrefix("198.51.100.0/24"))}
		require.NoError(t, scanner.Scan())
		scanned = append(scanned, record)
	}
	require.NoError(t, typed.Err())
	require.Equal(t, []inetProbeRow{
		{Tag: ipv4HostTag, Addr: sqlext.NewColumnValue(ipv4Host)},
		{Tag: ipv4HostBitsTag, Addr: sqlext.NewColumnValue(ipv4HostBits)},
		{Tag: ipv6HostTag, Addr: sqlext.NewColumnValue(ipv6Host)},
		{Tag: ipv6HostBitsTag, Addr: sqlext.NewColumnValue(ipv6HostBits)},
		{Tag: ipv4MappedTag, Addr: sqlext.NewColumnValue(ipv4Mapped)},
		{Tag: nullInetTag},
	}, scanned)
	assert.True(t, scanned[4].Addr.Value().Addr().Is4In6(), "the IPv4-mapped address is not unmapped")
	assert.True(t, scanned[5].Addr.IsNull(), "SQL NULL is observed as NULL")
}

// lib/pq returns inet columns as text in a []byte, without the prefix length
// for a host, which BindColumn reads back as a full-length prefix.
func TestPostgresInetColumnTypes(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	for _, tt := range []struct {
		arg  string
		text string
		want netip.Prefix
	}{
		{ipv4HostText + "/32", ipv4HostText, ipv4Host},
		{ipv4HostBitsText, ipv4HostBitsText, ipv4HostBits},
		{ipv6HostText, ipv6HostText, ipv6Host},
		{ipv6HostBitsText, ipv6HostBitsText, ipv6HostBits},
	} {
		var raw any
		require.NoError(t, db.QueryRowContext(ctx, "SELECT $1::inet", tt.arg).Scan(&raw), tt.arg)
		assert.Equal(t, []byte(tt.text), raw, tt.arg)

		var got netip.Prefix
		rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT @addr::inet AS addr"),
			sqlext.BindParameterValue("addr", tt.arg))
		require.NoError(t, err, tt.arg)
		scanner, err := sqlext.NewRowScanner(rows, sqlext.DefineColumnBinders(
			sqlext.BindColumn("addr", func(v netip.Prefix) error { got = v; return nil })))
		require.NoError(t, err, tt.arg)
		require.True(t, rows.Next(), tt.arg)
		require.NoError(t, scanner.Scan(), tt.arg)
		require.False(t, rows.Next(), tt.arg)
		require.NoError(t, rows.Err(), tt.arg)
		require.NoError(t, rows.Close(), tt.arg)
		assert.Equal(t, tt.want, got, tt.arg)
	}
}

// An invalid prefix is never sent as SQL NULL: DriverValue returns text that
// the documented ::inet cast rejects, so nothing is stored.
func TestPostgresInetInvalidPrefixRejected(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createInetProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, addr) VALUES (@tag, @addr::inet)")

	_, err := sqlext.ExecContext(ctx, db, insert,
		sqlext.BindParameterValue("tag", "invalid"),
		sqlext.BindParameterValue("addr", sqlext.NewColumnValue(netip.Prefix{}).DriverValue()))
	var pqErr *pq.Error
	require.ErrorAs(t, err, &pqErr)
	assert.Equal(t, pq.ErrorCode("22P02"), pqErr.Code, "invalid_text_representation")

	var count int64
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count))
	assert.Zero(t, count)
}
