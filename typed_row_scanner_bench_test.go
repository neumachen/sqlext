package sqlext_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"

	"github.com/neumachen/sqlext"
)

// Both benchmarks scan the same current row on every iteration: database/sql
// allows Scan to be repeated until the next call to Next. The fixture
// therefore holds one row however large b.N gets, and Next, whose cost is the
// same for both, is not measured. The baseline matches its bindings once,
// before the timed loop; TypedRowScanner builds and matches them in every
// Scan, which is the cost this comparison measures.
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

// BenchmarkBindOnceResetAndScan is the bind-once loop TypedRowScanner
// replaces, on the package's internal scanner: reset the bound record, scan,
// copy the record out.
func BenchmarkBindOnceResetAndScan(b *testing.B) {
	fixture := benchScanFixture()
	rows := openBenchScanRows(b, fixture)
	var record typedRecord
	scan, err := sqlext.NewBindOnceScanner(rows, record.columnBinders())
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		record = typedRecord{}
		if err := scan(); err != nil {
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
		if err := scanner.Scan(&benchTypedRecordSink); err != nil {
			b.Fatal(err)
		}
	}
	if fixture.nextCalls != 1 {
		b.Fatalf("fixture advanced %d times, want 1", fixture.nextCalls)
	}
}

// BenchmarkTypedRowScannerFieldsScan matches record-independent field
// bindings once, in the constructor, and builds each row in a new local record.
func BenchmarkTypedRowScannerFieldsScan(b *testing.B) {
	fixture := benchScanFixture()
	rows := openBenchScanRows(b, fixture)
	scanner, err := sqlext.NewTypedRowScannerWithFields(rows, typedRecordFields...)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := scanner.Scan(&benchTypedRecordSink); err != nil {
			b.Fatal(err)
		}
	}
	if fixture.nextCalls != 1 {
		b.Fatalf("fixture advanced %d times, want 1", fixture.nextCalls)
	}
}
