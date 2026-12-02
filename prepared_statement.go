package sqlext

import (
	"errors"
	"fmt"
	"sync"
)

// ErrUnknownParameter is returned when a value is bound to a name that does
// not occur as a named parameter in the statement, including a statement
// without named parameters. Names match exactly, so a misspelled name is
// reported instead of leaving the intended parameter NULL. The returned error
// wraps ErrUnknownParameter and names the parameter.
var ErrUnknownParameter = errors.New("sqlext: unknown parameter")

// PreparedStatement is what Exec, Query, QueryRow and their Context variants
// execute: SQL with positional placeholders and the arguments for one call.
// PrepareStatement returns the built-in implementation, *Statement; other
// implementations may be passed to the same helpers.
//
// For each call a helper calls Revised once and checks that its result is a
// single statement, then calls ExecutionArgs once with the call's binders, and
// only then contacts the database with that SQL and those arguments. It calls
// no other method and never resets or otherwise changes the statement, so an
// implementation owns all of its state.
//
// An implementation must keep calls apart. ExecutionArgs should apply the
// binders, which the helpers pass on as given, nil entries included, to a
// snapshot private to that call, so that one call's overrides never reach
// another call or later calls, and it must return a slice that it neither keeps
// nor modifies afterwards: the slice belongs to the caller, which passes it to
// the executor. The values in the slice are not copied. If the statement is
// shared between goroutines, Revised and ExecutionArgs must be safe for
// concurrent use.
//
// The helpers return errors from ExecutionArgs unchanged, so an implementation
// chooses their wrapping; wrap with %w to keep causes such as binder errors or
// ErrUnknownParameter matchable with errors.Is and errors.As.
type PreparedStatement interface {
	// Revised returns the SQL to send, with positional placeholders.
	Revised() string
	// ExecutionArgs returns the arguments of one call in placeholder order,
	// so the value at index i is sent for $(i+1), after applying binderFuncs
	// for that call only.
	ExecutionArgs(binderFuncs ...BindParameterValueFunc) ([]any, error)
}

// Statement is an SQL statement whose named parameters have been rewritten to
// positional placeholders, together with the default values bound to them.
// Despite the name of PrepareStatement it is not a server-side prepared
// statement: PrepareStatement rewrites the text without contacting the
// database, and Exec, Query and QueryRow send the rewritten SQL directly.
//
// Values bound with BindParameterValue are defaults: Exec, Query, QueryRow and
// their Context variants send them on every call until ResetParametersValues
// clears them, whether the calls succeed or fail. Binders passed to those
// functions override the defaults for that call only. Binding a name that does
// not occur in the statement returns an error wrapping ErrUnknownParameter and
// binds nothing.
//
// A statement may be shared between goroutines: binds, reads, resets and
// executions are synchronized, and each execution works on its own copy of the
// defaults. The copies are shallow; see ExecContext.
//
// Create statements with PrepareStatement and use them through the pointer.
// The zero value has no SQL: its methods do not panic, but ExecutionArgs, and
// so the execution helpers, reject it with an error before contacting the
// database. A Statement must not be copied after first use.
type Statement struct {
	// revised, positions and prepared are set by PrepareStatement and never
	// written again, so they are read without the lock.
	revised string
	// positions maps every named parameter to the zero-based indexes of its
	// placeholders, so index i is placeholder $(i+1). A repeated name has one
	// index per occurrence; the map is nil when there are no named parameters.
	positions map[string][]int
	// prepared tells a statement from PrepareStatement apart from the zero
	// value, whose empty SQL must not reach the executor.
	prepared bool

	mu sync.RWMutex
	// defaults holds one value per placeholder and is only accessed with mu
	// held.
	defaults []any
}

// Revised returns the rewritten SQL, with positional placeholders in place of
// named parameters.
func (s *Statement) Revised() string {
	return s.revised
}

// BoundParameterValues returns a shallow copy of the default values in
// placeholder order, so the value at index i is sent for $(i+1); an unbound
// placeholder is nil. It returns nil when the statement has no named
// parameters. Writing to the returned slice does not change the statement.
func (s *Statement) BoundParameterValues() []any {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return copyValues(s.defaults)
}

// BindParameterValue binds value as the default for every occurrence of the
// named parameter name, given without its '@' prefix. The value is kept until
// it is bound again or the defaults are reset; nil is a value and is sent as
// NULL. A name that does not occur in the statement returns an error wrapping
// ErrUnknownParameter and leaves the defaults unchanged.
func (s *Statement) BindParameterValue(name string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bindAtPositions(s.defaults, s.positions, name, value)
}

// ResetParametersValues clears the default values, so unbound parameters are
// sent as NULL. Executions that already took their copy of the defaults are
// not affected.
func (s *Statement) ResetParametersValues() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.defaults)
}

// ExecutionArgs returns the arguments for one execution: a copy of the
// current defaults with binderFuncs applied to it in order, skipping nil ones,
// so the binders override the defaults for this call only and never change
// them. The binders receive a ParameterBinder private to this call, not the
// statement, and run without holding the statement's lock. The returned slice
// shares no storage with the statement or with that binder; the values in it
// are not copied.
//
// The first binder error is returned wrapped, matchable with errors.Is and
// errors.As, and no arguments are returned. The zero value is rejected with an
// error before any binder runs.
func (s *Statement) ExecutionArgs(binderFuncs ...BindParameterValueFunc) ([]any, error) {
	if !s.prepared {
		return nil, errUnpreparedStatement
	}
	binder := s.newCallBinder()
	if err := binder.apply(binderFuncs); err != nil {
		return nil, fmt.Errorf("bind parameter values: %w", err)
	}
	return binder.arguments(), nil
}

// newCallBinder returns the binder of one execution, starting from a copy of
// the current defaults taken under the lock.
func (s *Statement) newCallBinder() *callBinder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return &callBinder{
		positions: s.positions,
		values:    copyValues(s.defaults),
	}
}

// ParameterBinder binds a value to every occurrence of a named parameter,
// given without its '@' prefix. A name that does not occur in the statement
// returns an error wrapping ErrUnknownParameter.
//
// *Statement implements it by binding defaults. The binders passed to its
// ExecutionArgs, and so to Exec, Query, QueryRow and their Context variants
// with a *Statement, receive a different, call-private implementation
// instead; see BindParameterValueFunc.
type ParameterBinder interface {
	BindParameterValue(name string, value any) error
}

// BindParameterValueFunc binds parameter values through b. With a *Statement,
// a binder passed to Exec, Query, QueryRow or their Context variants receives a
// binder private to that call, so the values it binds override the statement's
// defaults for that call only and are never seen by other calls. Applied to a
// *Statement directly, as in fn(statement), it binds defaults. Other
// PreparedStatement implementations decide in ExecutionArgs what their binders
// receive.
type BindParameterValueFunc func(b ParameterBinder) error

// BindParameterValue returns a BindParameterValueFunc that binds value to
// every occurrence of the named parameter name, given without its '@' prefix,
// as in BindParameterValue("name", "John") for @name.
func BindParameterValue(name string, value any) BindParameterValueFunc {
	return func(b ParameterBinder) error {
		return b.BindParameterValue(name, value)
	}
}

// callBinder is what the binders of one ExecutionArgs call on a *Statement
// receive. It writes to values, which only this call sees, so per-call binders
// never change the shared defaults and run without holding the statement's
// lock; that also lets a binder use the shared statement without deadlocking.
// It deliberately offers nothing but binding: no SQL, no defaults and no
// reset.
type callBinder struct {
	// positions is shared with the statement, which never modifies it.
	positions map[string][]int
	values    []any
}

// BindParameterValue binds a value for this call only.
func (c *callBinder) BindParameterValue(name string, value any) error {
	return bindAtPositions(c.values, c.positions, name, value)
}

// apply runs binderFuncs in order, skipping nil ones, and stops at the first
// error.
func (c *callBinder) apply(binderFuncs []BindParameterValueFunc) error {
	for _, binderFunc := range binderFuncs {
		if binderFunc == nil {
			continue
		}
		if err := binderFunc(c); err != nil {
			return err
		}
	}
	return nil
}

// arguments returns the values to send to the executor. They are copied so
// that a binder that kept the callBinder cannot change them while the executor
// uses them.
func (c *callBinder) arguments() []any {
	return copyValues(c.values)
}

// bindAtPositions stores value at every position of name. Every name in the
// statement has at least one position, so a name without positions, or any
// name when the statement has no named parameters, is unknown; it is rejected
// rather than ignored so that a misspelled name cannot silently send NULL or a
// stale default in place of the intended value.
func bindAtPositions(values []any, positions map[string][]int, name string, value any) error {
	at := positions[name]
	if len(at) == 0 {
		return fmt.Errorf("%w %q: the statement has no parameter with this name", ErrUnknownParameter, name)
	}
	for _, i := range at {
		values[i] = value
	}
	return nil
}

// copyValues returns a shallow copy of values, or nil when there are none,
// matching what BoundParameterValues has always returned for a statement
// without parameters.
func copyValues(values []any) []any {
	if len(values) == 0 {
		return nil
	}
	out := make([]any, len(values))
	copy(out, values)
	return out
}

var (
	_ PreparedStatement = (*Statement)(nil)
	_ ParameterBinder   = (*Statement)(nil)
	_ ParameterBinder   = (*callBinder)(nil)
)
