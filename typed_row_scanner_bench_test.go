package sqlext_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"

	"github.com/neumachen/sqlext"
)

// Both benchmarks build their bindings before the timed loop and scan the same
// current row on every iteration: database/sql allows Scan to be repeated
// until the next call to Next. The fixture therefore holds one row however
// large b.N gets, and Next, whose cost is the same for both, is not measured.
var benchTypedRecordSink typedRecord

func openBenchScanRows(b *testing.B, fixture *scanFixture) *sql.Rows {
	b.Helper()
	db := sql.OpenDB(scanConnector{fixture: fixture})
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

func benchScanFixture() *scanFixture {
	return &scanFixture{
		columns: []string{idColumn, nameColumn, rawColumn},
		values:  [][]driver.Value{{int64(7), adaName, []byte("0123456789abcdef0123456789abcdef")}},
	}
}

// BenchmarkRowScannerResetAndScan is the hand-written loop TypedRowScanner
// replaces: reset the bound record, scan, copy the record out.
func BenchmarkRowScannerResetAndScan(b *testing.B) {
	fixture := benchScanFixture()
	rows := openBenchScanRows(b, fixture)
	var record typedRecord
	scanner, err := sqlext.NewRowScanner(rows, record.columnBinders())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		record = typedRecord{}
		if err := scanner.Scan(); err != nil {
			b.Fatal(err)
		}
		benchTypedRecordSink = record
	}
	if fixture.nextCalls != 1 {
		b.Fatalf("fixture advanced %d times, want 1", fixture.nextCalls)
	}
}

func BenchmarkTypedRowScannerScan(b *testing.B) {
	fixture := benchScanFixture()
	rows := openBenchScanRows(b, fixture)
	scanner, err := sqlext.NewTypedRowScanner(rows, (*typedRecord).columnBinders)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		record, err := scanner.Scan()
		if err != nil {
			b.Fatal(err)
		}
		benchTypedRecordSink = record
	}
	if fixture.nextCalls != 1 {
		b.Fatalf("fixture advanced %d times, want 1", fixture.nextCalls)
	}
}
