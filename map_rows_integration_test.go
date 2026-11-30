//go:build integration

package sqlext_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/neumachen/sqlext"
)

// PostgreSQL accepts a select list that repeats an output name, as a join
// selecting id from two tables does. MapRow and MapRows must reject it rather
// than keep one of the values, with or without rows, and map the same columns
// once they have distinct aliases.
func TestPostgresMapDuplicateResultColumns(t *testing.T) {
	db := openDisposablePostgres(t)
	query := func(t *testing.T, sqlText string) *sql.Rows {
		t.Helper()
		rows, err := db.QueryContext(testContext(t), sqlText)
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, rows.Close()) })
		return rows
	}

	duplicates := []struct {
		name  string
		query string
	}{
		{name: "with rows", query: "SELECT a.id, b.id FROM (VALUES (1)) AS a(id), (VALUES (2)) AS b(id)"},
		{name: "empty result", query: "SELECT a.id, b.id FROM (VALUES (1)) AS a(id), (VALUES (2)) AS b(id) WHERE false"},
	}
	for _, mapper := range mappers {
		for _, tt := range duplicates {
			t.Run(mapper.name+"/"+tt.name, func(t *testing.T) {
				mapped, err := mapper.run(query(t, tt.query))

				require.ErrorIs(t, err, sqlext.ErrColumnMapping)
				require.ErrorContains(t, err, `"id" at positions 1 and 2`)
				assert.Nil(t, mapped)
			})
		}

		t.Run(mapper.name+"/distinct aliases", func(t *testing.T) {
			mapped, err := mapper.run(query(t,
				"SELECT a.id AS a_id, b.id AS b_id FROM (VALUES (1)) AS a(id), (VALUES (2)) AS b(id)"))

			require.NoError(t, err)
			assert.Equal(t, sqlext.MappedRows{{"a_id": int64(1), "b_id": int64(2)}}, mapped)
		})
	}

	t.Run("MapRow/no rows", func(t *testing.T) {
		mapped, err := sqlext.MapRow(query(t, "SELECT 1 AS id WHERE false"))

		require.ErrorIs(t, err, sql.ErrNoRows)
		assert.Nil(t, mapped)
	})
}
