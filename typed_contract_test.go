package sqlext_test

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The package in testdata/contract must not compile: every declaration in it
// uses a type that the ColumnType constraint, or BindJSONColumn's constraint
// on its destination, rejects. testdata is never matched by ./..., so only
// this test builds it. go test puts its own GOROOT/bin first on PATH, so "go"
// is the toolchain running the test.
func TestTypedCompileContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-mod=readonly", "-gcflags=-e", "./testdata/contract")
	cmd.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")

	output, err := cmd.CombinedOutput()

	require.NoError(t, ctx.Err(), string(output))
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit, string(output))
	require.Equal(t, 1, exit.ExitCode(), string(output))
	// The ": " prefix keeps "int" from matching the line for "uint".
	rejected := []string{
		"int", "uint", "uintptr", "complex64", "complex128", "*int64", "map[string]string", "struct{}",
		"CustomID", "Port", "Score", "OrderID", "[16]byte", "Amount", "*sqlext.Numeric", "Network", "*netip.Prefix",
		"netip.Addr", "Block", "*postgres.CIDR", "Delay", "*postgres.Interval", "Day", "*postgres.Date", "TimeOfDay", "*postgres.Time",
		"ScheduledAt", "*postgres.Timestamp", "ReceivedAt", "*postgres.TimestampTZ", "Period", "*postgres.DateRange", "Span",
		"*postgres.TimestampRange", "postgres.RangeBound[postgres.Timestamp]", "During", "*postgres.TimestampTZRange",
		"postgres.RangeBound[postgres.TimestampTZ]", "Seats", "*postgres.Int4Range", "Serials", "*postgres.Int8Range",
		"Amounts", "*postgres.NumericRange", "postgres.RangeBound[sqlext.Numeric]",
		"Tags", "*postgres.TextArray", "[]string", "IDs", "*postgres.BigIntArray", "[]int64", "Refs", "*postgres.UUIDArray",
		"any",
		"Document", "FieldID", "FieldFlag",
	}
	for _, name := range rejected {
		require.Contains(t, string(output), ": "+name+" does not satisfy", string(output))
	}
	// The compiler names the element type of the []uuid.UUID fixture by its
	// package name up to Go 1.26 and by its quoted import path from Go 1.27,
	// so either exact form shows the rejection.
	uuidSlice := []string{
		": []uuid.UUID does not satisfy",
		`: []"github.com/google/uuid".UUID does not satisfy`,
	}
	require.True(t, strings.Contains(string(output), uuidSlice[0]) || strings.Contains(string(output), uuidSlice[1]),
		"want one of %q in:\n%s", uuidSlice, output)
	// BindJSONColumn infers T from the pointer, which must decode JSON itself.
	require.Contains(t, string(output), "P (type *int64) does not satisfy sqlext.jsonColumnPointer[T] (missing method UnmarshalJSON)",
		string(output))
	require.Contains(t, string(output), "P (type *sqlext.Numeric) does not satisfy sqlext.jsonColumnPointer[T] (missing method UnmarshalJSON)",
		string(output))
}
