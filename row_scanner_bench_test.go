package sqlext_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
)

// The benchmark scans the same current row on every iteration: database/sql
// allows Scan to be repeated until the next call to Next. The fixture
// therefore holds one row however large b.N gets, and Next is not measured.
// The bindings are matched once, by NewRowScanner, before the timed loop.
var benchTypedRecordSink typedRecord

func openBenchScanRows(b *testing.B, fixture *scantest.Fixture) *sql.Rows {
	b.Helper()
	db := sql.OpenDB(scantest.Connector(fixture))
	b.Cleanup(func() {
		if err := db.Close(); err != nil {
			b.Error(err)
		}
	})
	rows, err := db.QueryContext(context.Background(), "fixture")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() {
		if err := rows.Close(); err != nil {
			b.Error(err)
		}
	})
	if !rows.Next() {
		b.Fatal("fixture has no row", rows.Err())
	}
	return rows
}

func benchScanFixture() *scantest.Fixture {
	return &scantest.Fixture{
		Columns: []string{idColumn, nameColumn, rawColumn},
		Values:  [][]driver.Value{{int64(7), adaName, []byte("0123456789abcdef0123456789abcdef")}},
	}
}

func BenchmarkRowScannerScan(b *testing.B) {
	fixture := benchScanFixture()
	rows := openBenchScanRows(b, fixture)
	scanner, err := sqlext.NewRowScanner(rows, typedRecordFields...)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := scanner.Scan(&benchTypedRecordSink); err != nil {
			b.Fatal(err)
		}
	}
	if fixture.NextCalls != 1 {
		b.Fatalf("fixture advanced %d times, want 1", fixture.NextCalls)
	}
}
