//go:build integration

package sqlext_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// createJSONProbeTable creates a table with the probe prefix that
// sqlext.OpenDisposablePostgres accepts.
func createJSONProbeTable(t *testing.T, db *sql.DB) string {
	t.Helper()
	table := fmt.Sprintf("sqlext_exec_it_json_%d", time.Now().UnixNano())
	_, err := db.ExecContext(testContext(t), "CREATE TABLE "+table+" (tag text PRIMARY KEY, j json, jb jsonb)")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.ExecContext(context.Background(), "DROP TABLE "+table)
		assert.NoError(t, err)
	})
	return table
}

type jsonProbeRow struct {
	Tag string
	J   json.RawMessage
	JB  json.RawMessage
}

// json.RawMessage values travel to PostgreSQL as the text DriverValue returns,
// cast to json and jsonb, and come back as the []byte that BindJSONColumn
// decodes. json keeps the input text; jsonb returns its normalized form.
func TestPostgresJSONRoundTrip(t *testing.T) {
	db := openDisposablePostgres(t)
	table := createJSONProbeTable(t, db)
	ctx := testContext(t)
	insert := prepareStatement(t, "INSERT INTO "+table+" (tag, j, jb) VALUES (@tag, @j::json, @jb::jsonb)")
	for tag, value := range map[string]sqlext.ColumnValue[json.RawMessage]{
		"document":  sqlext.NewColumnValue(json.RawMessage(`{"b": [1, 2],  "a": "x"}`)),
		"json null": sqlext.NewColumnValue(json.RawMessage(`null`)),
		"sql null":  {},
	} {
		_, err := sqlext.ExecContext(ctx, db, insert, sqlext.BindParameterValue("tag", tag),
			sqlext.BindParameterValue("j", value.DriverValue()), sqlext.BindParameterValue("jb", value.DriverValue()))
		require.NoError(t, err, tag)
	}

	var sqlNulls, jsonNulls int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE jb IS NULL AND j IS NULL),
		count(*) FILTER (WHERE jsonb_typeof(jb) = 'null' AND json_typeof(j) = 'null') FROM `+table).Scan(&sqlNulls, &jsonNulls))
	assert.Equal(t, 1, sqlNulls, "the zero ColumnValue is stored as SQL NULL")
	assert.Equal(t, 1, jsonNulls, "the JSON literal null is stored as JSON")

	rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t, "SELECT tag, j, jb FROM "+table+" ORDER BY tag"))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()
	var record jsonProbeRow
	bindings := sqlext.DefineColumnBinders(
		sqlext.BindColumn("tag", func(v string) error { record.Tag = v; return nil }),
		sqlext.BindJSONColumn("j", &record.J),
		sqlext.BindJSONColumn("jb", &record.JB),
	)
	var got []jsonProbeRow
	for rows.Next() {
		record = jsonProbeRow{J: json.RawMessage(`"unset"`), JB: json.RawMessage(`"unset"`)}
		require.NoError(t, scanBindings(rows, bindings))
		got = append(got, record)
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, []jsonProbeRow{
		{Tag: "document", J: json.RawMessage(`{"b": [1, 2],  "a": "x"}`), JB: json.RawMessage(`{"a": "x", "b": [1, 2]}`)},
		{Tag: "json null", J: json.RawMessage(`null`), JB: json.RawMessage(`null`)},
		{Tag: "sql null", J: json.RawMessage(`"unset"`), JB: json.RawMessage(`"unset"`)},
	}, got, "SQL NULL leaves the destinations unchanged")
}

// lib/pq returns json and jsonb as []byte, which ColumnValue[json.RawMessage]
// rejects; BindJSONColumn converts it explicitly and decodes time.Time
// through its UnmarshalJSON method.
func TestPostgresJSONColumnTypes(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	for _, query := range []string{`SELECT '{"a":1}'::json`, `SELECT '{"a":1}'::jsonb`} {
		var raw any
		require.NoError(t, db.QueryRowContext(ctx, query).Scan(&raw), query)
		assert.IsType(t, []byte(nil), raw, query)

		var exact sqlext.ColumnValue[json.RawMessage]
		err := db.QueryRowContext(ctx, query).Scan(&exact)
		require.ErrorIs(t, err, sqlext.ErrColumnType, query)
	}

	previous := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	scanTime := func(t *testing.T, query string) (time.Time, error) {
		t.Helper()
		at := previous
		rows, err := db.QueryContext(ctx, query)
		require.NoError(t, err)
		defer func() { require.NoError(t, rows.Close()) }()
		bindings := sqlext.DefineColumnBinders(sqlext.BindJSONColumn("at", &at))
		require.True(t, rows.Next())
		err = scanBindings(rows, bindings)
		require.False(t, rows.Next())
		require.NoError(t, rows.Err())
		return at, err
	}

	at, err := scanTime(t, `SELECT to_jsonb('2026-09-29T14:00:00+02:00'::timestamptz) AS at`)
	require.NoError(t, err)
	assert.True(t, at.Equal(time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)), "got %v", at)

	at, err = scanTime(t, `SELECT '42'::jsonb AS at`)
	require.ErrorContains(t, err, `column "at"`)
	assert.Equal(t, previous, at, "incompatible JSON leaves the destination unchanged")

	at, err = scanTime(t, `SELECT NULL::jsonb AS at`)
	require.NoError(t, err)
	assert.Equal(t, previous, at, "SQL NULL leaves the destination unchanged")
}

type jsonbProfile struct {
	Name  string   `json:"name"`
	Tags  []string `json:"tags"`
	Score int      `json:"score"`
}

type jsonbProfileRecord struct {
	ID      int64
	Profile jsonbProfile
}

// A jsonb projection reaches a FieldBinding as the []byte lib/pq returns, and
// the setter decodes it with json.Unmarshal straight into the record being
// built. Every Scan starts from a new zero record, so SQL NULL clears a
// previously decoded document. json.Unmarshal reports an incompatible member
// only after filling the fields it could decode, and the ID setter has already
// run by then; Scan discards that record, so the destination stays unchanged.
func TestPostgresJSONBRowScanner(t *testing.T) {
	db := openDisposablePostgres(t)
	ctx := testContext(t)

	rows, err := sqlext.QueryContext(ctx, db, prepareStatement(t, `SELECT id, profile FROM (VALUES
		(1::bigint, '{"name": "ada", "tags": ["x", "y"], "score": 7}'::jsonb),
		(2, NULL::jsonb),
		(3, '{"name": "bad", "tags": ["z"], "score": "high"}'::jsonb),
		(4, '{"name": "grace", "score": 9}'::jsonb)
	) AS t (id, profile) ORDER BY id`))
	require.NoError(t, err)
	defer func() { require.NoError(t, rows.Close()) }()

	types, err := rows.ColumnTypes()
	require.NoError(t, err)
	require.Len(t, types, 2)
	assert.Equal(t, "JSONB", types[1].DatabaseTypeName())

	var idCalls []int64
	scanner, err := sqlext.NewRowScanner(rows,
		sqlext.BindField("id", func(r *jsonbProfileRecord, v int64) error {
			idCalls = append(idCalls, v)
			r.ID = v
			return nil
		}),
		sqlext.BindField("profile", func(r *jsonbProfileRecord, v []byte) error {
			return json.Unmarshal(v, &r.Profile)
		}),
	)
	require.NoError(t, err)

	var record jsonbProfileRecord
	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&record))
	assert.Equal(t, jsonbProfileRecord{ID: 1, Profile: jsonbProfile{Name: "ada", Tags: []string{"x", "y"}, Score: 7}}, record)

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&record))
	assert.Equal(t, jsonbProfileRecord{ID: 2}, record, "SQL NULL clears the previously decoded document")

	// Built twice so that the comparison cannot share the Tags slice.
	prepopulated := func() jsonbProfileRecord {
		return jsonbProfileRecord{ID: 99, Profile: jsonbProfile{Name: "kept", Tags: []string{"k"}, Score: 1}}
	}
	record = prepopulated()
	require.True(t, rows.Next())
	err = scanner.Scan(&record)
	require.ErrorContains(t, err, `column "profile" setter`)
	var typeErr *json.UnmarshalTypeError
	require.ErrorAs(t, err, &typeErr)
	assert.Equal(t, "score", typeErr.Field)
	require.NotErrorIs(t, err, sqlext.ErrColumnType)
	require.NotErrorIs(t, err, sqlext.ErrColumnMapping)
	assert.Equal(t, []int64{1, 2, 3}, idCalls, "the ID setter ran for the failing row")
	assert.Equal(t, prepopulated(), record, "a failing setter leaves the whole destination unchanged")

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan(&record))
	assert.Equal(t, jsonbProfileRecord{ID: 4, Profile: jsonbProfile{Name: "grace", Score: 9}}, record)

	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}
