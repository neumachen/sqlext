package sqlext_test

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/neumachen/sqlext"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const docColumn = "doc"

func TestBindJSONColumnRawMessage(t *testing.T) {
	var doc json.RawMessage
	column := sqlext.BindJSONColumn(docColumn, &doc)
	require.NoError(t, column.Scan([]byte(` {"b": [1, 2], "a": null} `)))
	assertRawBytes(t, `{"b": [1, 2], "a": null}`, doc, "json.Unmarshal strips surrounding whitespace")
	assert.Equal(t, sqlext.Column(docColumn), column.Column())
}

func TestBindJSONColumnTimeUsesUnmarshalJSON(t *testing.T) {
	var at time.Time
	column := sqlext.BindJSONColumn("at", &at)
	require.NoError(t, column.Scan([]byte(` "2026-09-29T14:00:00+02:00" `)))
	want := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	assert.True(t, want.Equal(at), "got %v", at)
	_, offset := at.Zone()
	assert.Equal(t, 2*60*60, offset, "time.Time.UnmarshalJSON keeps the offset")
}

// time.Time.UnmarshalJSON overwrites its receiver before reporting a parse
// error, so these cases also show that decoding never writes to dst directly.
func TestBindJSONColumnFailureLeavesDestination(t *testing.T) {
	previous := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	tests := []struct {
		name  string
		src   any
		check func(t *testing.T, err error)
	}{
		{"malformed", []byte(`{"at":`), func(t *testing.T, err error) {
			var syntax *json.SyntaxError
			assert.ErrorAs(t, err, &syntax)
		}},
		{"empty", []byte{}, func(t *testing.T, err error) {
			var syntax *json.SyntaxError
			assert.ErrorAs(t, err, &syntax)
		}},
		{"number is not a time", []byte(`42`), func(t *testing.T, err error) {
			// Older encoding/json returns the error of time.Time.UnmarshalJSON;
			// newer releases report a *json.UnmarshalTypeError.
			var mismatch *json.UnmarshalTypeError
			if !errors.As(err, &mismatch) {
				assert.ErrorContains(t, err, "Time.UnmarshalJSON")
			}
		}},
		{"unparsable time", []byte(`"yesterday"`), func(t *testing.T, err error) {
			var parse *time.ParseError
			assert.ErrorAs(t, err, &parse)
		}},
		{"string source", `"2026-09-29T12:00:00Z"`, func(t *testing.T, err error) {
			assert.ErrorIs(t, err, sqlext.ErrColumnType)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			at := previous
			err := sqlext.BindJSONColumn("at", &at).Scan(tt.src)
			require.ErrorContains(t, err, `column "at"`)
			tt.check(t, err)
			assert.Equal(t, previous, at)
		})
	}

	t.Run("raw message", func(t *testing.T) {
		doc := json.RawMessage(`"previous"`)
		want := slices.Clone(doc)
		err := sqlext.BindJSONColumn(docColumn, &doc).Scan([]byte(`[1,`))
		var syntax *json.SyntaxError
		require.ErrorAs(t, err, &syntax)
		assert.Equal(t, want, doc)
	})
}

func TestBindJSONColumnNullModes(t *testing.T) {
	previous := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)

	t.Run("SQL NULL leaves destinations unchanged", func(t *testing.T) {
		doc, at := json.RawMessage(`"previous"`), previous
		want := slices.Clone(doc)
		require.NoError(t, sqlext.BindJSONColumn(docColumn, &doc).Scan(nil))
		require.NoError(t, sqlext.BindJSONColumn("at", &at).Scan(nil))
		assert.Equal(t, want, doc)
		assert.Equal(t, previous, at)
	})
	t.Run("JSON null reaches UnmarshalJSON", func(t *testing.T) {
		doc, at := json.RawMessage(`"previous"`), previous
		require.NoError(t, sqlext.BindJSONColumn(docColumn, &doc).Scan([]byte(`null`)))
		require.NoError(t, sqlext.BindJSONColumn("at", &at).Scan([]byte(` null `)))
		assertRawBytes(t, `null`, doc)
		assert.Equal(t, time.Time{}, at, "time.Time ignores null, so the fresh zero value is assigned")
	})
}

func TestBindJSONColumnDoesNotReuseDestinationBytes(t *testing.T) {
	backing := []byte(`"previous value"`)
	doc := json.RawMessage(backing)
	require.NoError(t, sqlext.BindJSONColumn(docColumn, &doc).Scan([]byte(`[1]`)))
	assertRawBytes(t, `[1]`, doc)
	assert.Equal(t, []byte(`"previous value"`), backing, "the earlier value's backing array is untouched")
}

func TestBindJSONColumnNilDestination(t *testing.T) {
	column := sqlext.BindJSONColumn(docColumn, (*json.RawMessage)(nil))
	assert.Equal(t, sqlext.Column(docColumn), column.Column())
	require.ErrorIs(t, column.Scan([]byte(`{}`)), sqlext.ErrColumnMapping)
	require.ErrorIs(t, column.BindColumn(sqlext.MappedRow{docColumn: []byte(`{}`)}), sqlext.ErrColumnMapping)

	fixture := &scanFixture{columns: []string{docColumn}}
	scanner, err := newLocalScanner(openScanRows(t, fixture), sqlext.DefineColumnBinders(column))
	require.NoError(t, err, "bindings are matched by Scan")
	require.ErrorIs(t, scanner.Scan(), sqlext.ErrColumnMapping)
	assert.Zero(t, fixture.nextCalls)
}

func TestBindJSONColumnLegacyMappedRow(t *testing.T) {
	var doc json.RawMessage
	column := sqlext.BindJSONColumn(docColumn, &doc)
	require.NoError(t, column.BindColumn(sqlext.MappedRow{docColumn: []byte(`{"a":1}`)}))
	assertRawBytes(t, `{"a":1}`, doc)
	require.ErrorIs(t, column.BindColumn(sqlext.MappedRow{}), sqlext.ErrColumnMapping, "missing column")
}

type jsonRecord struct {
	ID  int64
	Doc json.RawMessage
	At  time.Time
}

func (r *jsonRecord) bindings() sqlext.ColumnBinders {
	return sqlext.DefineColumnBinders(
		sqlext.BindColumn(idColumn, func(v int64) error { r.ID = v; return nil }),
		sqlext.BindJSONColumn(docColumn, &r.Doc),
		sqlext.BindJSONColumn("at", &r.At),
	)
}

// The fixture reuses one buffer per column, as drivers may, so a retained
// json.RawMessage that aliased it would change when the next row is read.
func TestTypedRowJSONColumns(t *testing.T) {
	at := time.Date(2026, 9, 29, 12, 0, 0, 0, time.UTC)
	fixture := &scanFixture{
		columns: []string{idColumn, docColumn, "at"},
		values: [][]driver.Value{
			{int64(1), []byte(`{"a":1}`), []byte(`"2026-09-29T12:00:00Z"`)},
			{int64(2), []byte(`{"b":2}`), []byte(`"2026-09-30T12:00:00Z"`)},
			{int64(3), nil, nil},
			{int64(4), []byte(`null`), []byte(`null`)},
			{int64(5), []byte(`{"c":`), []byte(`"2026-10-01T12:00:00Z"`)},
		},
	}
	rows := openScanRows(t, fixture)
	var record jsonRecord
	scanner, err := newLocalScanner(rows, record.bindings())
	require.NoError(t, err)

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan())
	first := record
	assert.Equal(t, jsonRecord{ID: 1, Doc: json.RawMessage(`{"a":1}`), At: at}, first)

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan())
	assert.Equal(t, jsonRecord{ID: 2, Doc: json.RawMessage(`{"b":2}`), At: at.AddDate(0, 0, 1)}, record)
	assertRawBytes(t, `{"a":1}`, first.Doc, "earlier rows keep their own bytes")

	// Reusing the record without resetting it: SQL NULL keeps the previous
	// row's JSON values.
	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan())
	assert.Equal(t, jsonRecord{ID: 3, Doc: json.RawMessage(`{"b":2}`), At: at.AddDate(0, 0, 1)}, record)

	require.True(t, rows.Next())
	require.NoError(t, scanner.Scan())
	assert.Equal(t, jsonRecord{ID: 4, Doc: json.RawMessage(`null`)}, record)

	record = jsonRecord{Doc: json.RawMessage(`"kept"`), At: at}
	require.True(t, rows.Next())
	err = scanner.Scan()
	var syntax *json.SyntaxError
	require.ErrorAs(t, err, &syntax)
	require.ErrorContains(t, err, `column "doc"`)
	assertRawBytes(t, `"kept"`, record.Doc, "malformed JSON leaves the destination unchanged")
	assert.Equal(t, int64(5), record.ID, "earlier callbacks are not rolled back")

	require.False(t, rows.Next())
	require.NoError(t, rows.Err())
}
