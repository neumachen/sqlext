package sqlext_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/neumachen/sqlext"
	"github.com/neumachen/sqlext/internal/scantest"
)

func ExamplePrepareStatement() {
	stmt, err := sqlext.PrepareStatement("UPDATE customers SET status = @status WHERE id = @id")
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(stmt.Revised())

	// A value bound on the statement is a default that every call sends.
	if err = stmt.BindParameterValue("status", "active"); err != nil {
		fmt.Println(err)
		return
	}

	// The fixture records the arguments that each execution hands to the
	// driver, so the example needs no database.
	fixture := &scantest.Fixture{}
	db := sql.OpenDB(scantest.Connector(fixture))
	ctx := context.Background()

	// A binder passed to ExecContext overrides the default for that call only;
	// the second call sends the default again.
	_, err = sqlext.ExecContext(
		ctx, db, stmt,
		sqlext.BindParameterValue("status", "paused"),
		sqlext.BindParameterValue("id", 7),
	)
	if err == nil {
		_, err = sqlext.ExecContext(ctx, db, stmt, sqlext.BindParameterValue("id", 8))
	}
	if err = errors.Join(err, db.Close()); err != nil {
		fmt.Println(err)
		return
	}
	for i, args := range fixture.ExecArgs {
		fmt.Printf("call %d: status=%v id=%v\n", i+1, args[0], args[1])
	}
	// Output:
	// UPDATE customers SET status = $1 WHERE id = $2
	// call 1: status=paused id=7
	// call 2: status=active id=8
}
