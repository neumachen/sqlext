package sqlext

import (
	"errors"
	"fmt"
	"sync"
)

// ParameterPositions records where each named parameter of a statement
// returned by PrepareStatement occurs: for every name, the zero-based indexes
// of its placeholders in BoundParameterValues, so index i is placeholder
// $(i+1). A repeated name has one index per occurrence.
type ParameterPositions struct {
	parameterPositions map[string][]int
	totalPositions     int
}

// getPositions returns the placeholder indexes of parameter, or nil for a name
// that does not occur.
func (p ParameterPositions) getPositions(parameter string) []int {
	return p.parameterPositions[parameter]
}

// insert records one occurrence of parameter at placeholder index position.
func (p *ParameterPositions) insert(parameter string, position int) {
	if p.parameterPositions == nil {
		p.parameterPositions = make(map[string][]int)
	}

	v, ok := p.parameterPositions[parameter]
	if !ok {
		v = make([]int, 0, 1)
	}

	p.parameterPositions[parameter] = append(v, position)
	p.totalPositions++
}

// ErrUnknownParameter is returned when a value is bound to a name that does
// not occur as a named parameter in a statement returned by PrepareStatement,
// including a statement without named parameters. Names match exactly, so a
// misspelled name is reported instead of leaving the intended parameter NULL.
// The returned error wraps ErrUnknownParameter and names the parameter.
var ErrUnknownParameter = errors.New("sqlext: unknown parameter")

// BoundParameterValues holds the arguments of a rewritten statement in
// placeholder order: the value at index i is sent for $(i+1). It is a defined
// slice type, not an alias. A nil element is sent as SQL NULL.
type BoundParameterValues []any

// PreparedStatement is an SQL statement whose named parameters have been
// rewritten to positional placeholders, together with the values bound to
// them. Despite its name it is not a server-side prepared statement:
// PrepareStatement rewrites the text without contacting the database, and
// Exec, Query and QueryRow send the rewritten SQL directly.
//
// For a statement returned by PrepareStatement, values bound directly with
// BindParameterValue or BindParameterValues are defaults: Exec, Query, QueryRow
// and their Context variants send them on every call until
// ResetParametersValues clears them, whether the calls succeed or fail. Binders
// passed to those functions override the defaults for that call only. Binding
// a name that does not occur in the statement, directly or per call, returns
// an error wrapping ErrUnknownParameter and binds nothing. Such a
// statement may be shared between goroutines: direct binds, reads, resets and
// executions are synchronized, and each execution works on its own copy of the
// defaults. The copies are shallow; see ExecContext.
//
// Other implementations are used as before: binders are applied to the
// statement itself and ResetParametersValues is called after every execution.
// sqlext adds no synchronization for them, so whether they may be shared
// between goroutines depends on the implementation.
type PreparedStatement interface {
	// UnpreparedStatement returns the SQL as given, before rewriting.
	UnpreparedStatement() string
	// Revised returns the rewritten SQL, with positional placeholders in
	// place of named parameters.
	Revised() string
	// ResetParametersValues clears all bound values, so unbound parameters
	// are sent as NULL.
	ResetParametersValues()
	// ParameterPositions returns the placeholder positions of the named
	// parameters.
	ParameterPositions() *ParameterPositions
	// BoundParameterValues returns the bound values in placeholder order.
	BoundParameterValues() BoundParameterValues
	// BindParameterValue binds bindValue to every occurrence of the named
	// parameter bindParameter, given without its '@' prefix.
	BindParameterValue(bindParameter string, bindValue any) error
	// BindParameterValues applies binderFuncs to the statement in order.
	BindParameterValues(binderFuncs ...BindParameterValueFunc) error
}

// preparedStatement is the PreparedStatement returned by PrepareStatement.
//
// originalStatement, revisedStatement and namedParamPositions are set by
// PrepareStatement and never written again, so they are read without the
// lock. boundNamedParamValues holds the defaults and is only accessed with mu
// held. Methods use pointer receivers so the mutex is never copied.
type preparedStatement struct {
	mu                    sync.RWMutex
	boundNamedParamValues BoundParameterValues
	namedParamPositions   *ParameterPositions
	revisedStatement      string
	originalStatement     string
}

// getTotalIndices returns the total number of parameter positions in the statement.
func (p *preparedStatement) getTotalIndices() int {
	if p.namedParamPositions == nil {
		return 0
	}
	return p.namedParamPositions.totalPositions
}

// ResetParametersValues clears the default values. Executions that already
// took their copy of the defaults are not affected.
func (p *preparedStatement) ResetParametersValues() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if count := p.getTotalIndices(); count > 0 {
		p.boundNamedParamValues = make(BoundParameterValues, count)
	}
}

// UnpreparedStatement returns the SQL as given, before rewriting.
func (p *preparedStatement) UnpreparedStatement() string {
	return p.originalStatement
}

// Revised returns the rewritten SQL, with positional placeholders in place of
// named parameters.
func (p *preparedStatement) Revised() string {
	return p.revisedStatement
}

// BoundParameterValues returns a shallow copy of the default values, so that
// callers can read it while other goroutines bind or execute. Writing to the
// returned slice does not change the statement.
func (p *preparedStatement) BoundParameterValues() BoundParameterValues {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return copyBoundValues(p.boundNamedParamValues)
}

// ParameterPositions returns the placeholder positions of the named
// parameters, or nil when the statement has none.
//
// It returns a pointer to a copy, so a caller that overwrites the returned
// struct cannot change the positions that binding uses or race with it. The
// copy is shallow: the map inside is shared, which is safe because it is
// private and never modified after PrepareStatement.
func (p *preparedStatement) ParameterPositions() *ParameterPositions {
	if p.namedParamPositions == nil {
		return nil
	}

	if len(p.namedParamPositions.parameterPositions) < 1 {
		return nil
	}

	positions := *p.namedParamPositions
	return &positions
}

// BindParameterValue binds a default value to a named parameter in the SQL
// statement. The value is kept until it is bound again or the values are reset.
// A name that does not occur in the statement returns an error wrapping
// ErrUnknownParameter and leaves the defaults unchanged.
func (p *preparedStatement) BindParameterValue(parameterName string, bindValue any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return bindAtPositions(p.boundNamedParamValues, p.namedParamPositions, parameterName, bindValue)
}

// newExecution returns the private state of one execution, starting from a
// copy of the current defaults taken under the lock.
func (p *preparedStatement) newExecution() *executionStatement {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return &executionStatement{
		statement: p,
		values:    copyBoundValues(p.boundNamedParamValues),
	}
}

// executionStatement is what the binders of one Exec, Query or QueryRow call
// receive for a statement from PrepareStatement. It writes to values, which
// only this execution sees, so per-call binders never change the shared
// defaults and run without holding the statement's lock. That also lets a
// binder call the shared statement's methods without deadlocking.
type executionStatement struct {
	statement *preparedStatement
	values    BoundParameterValues
}

// UnpreparedStatement returns the SQL as given, before rewriting.
func (e *executionStatement) UnpreparedStatement() string {
	return e.statement.UnpreparedStatement()
}

// Revised returns the rewritten SQL.
func (e *executionStatement) Revised() string {
	return e.statement.Revised()
}

// ResetParametersValues clears the values of this execution only, including
// the defaults it started from; the statement's defaults are kept.
func (e *executionStatement) ResetParametersValues() {
	if len(e.values) > 0 {
		e.values = make(BoundParameterValues, len(e.values))
	}
}

// ParameterPositions returns a copy of the named parameter positions for the
// SQL statement; see preparedStatement.ParameterPositions.
func (e *executionStatement) ParameterPositions() *ParameterPositions {
	return e.statement.ParameterPositions()
}

// BoundParameterValues returns a shallow copy of the values of this execution.
func (e *executionStatement) BoundParameterValues() BoundParameterValues {
	return copyBoundValues(e.values)
}

// BindParameterValue binds a value for this execution only. A name that does
// not occur in the statement returns an error wrapping ErrUnknownParameter.
func (e *executionStatement) BindParameterValue(parameterName string, bindValue any) error {
	return bindAtPositions(e.values, e.statement.namedParamPositions, parameterName, bindValue)
}

// BindParameterValues applies the binders to this execution only.
func (e *executionStatement) BindParameterValues(binderFuncs ...BindParameterValueFunc) error {
	return applyBinders(e, binderFuncs)
}

// arguments returns the values to send to the executor. They are copied so
// that a binder that kept the executionStatement cannot change them while the
// executor uses them.
func (e *executionStatement) arguments() []any {
	return copyBoundValues(e.values)
}

// bindAtPositions stores bindValue at every position of parameterName. Every
// name in the statement has at least one position, so a name without
// positions, or any name when the statement has no named parameters, is
// unknown; it is rejected rather than ignored so that a misspelled name cannot
// silently send NULL or a stale default in place of the intended value.
func bindAtPositions(values BoundParameterValues, positions *ParameterPositions, parameterName string, bindValue any) error {
	var at []int
	if positions != nil {
		at = positions.getPositions(parameterName)
	}
	if len(at) == 0 {
		return fmt.Errorf("%w %q: the statement has no parameter with this name", ErrUnknownParameter, parameterName)
	}
	for _, i := range at {
		values[i] = bindValue
	}
	return nil
}

// copyBoundValues returns a shallow copy of values, or nil when there are
// none, matching what BoundParameterValues has always returned for a
// statement without parameters.
func copyBoundValues(values []any) BoundParameterValues {
	if len(values) == 0 {
		return nil
	}
	out := make(BoundParameterValues, len(values))
	copy(out, values)
	return out
}

// applyBinders runs binderFuncs on p in order, skipping nil ones, and stops at
// the first error.
func applyBinders(p PreparedStatement, binderFuncs []BindParameterValueFunc) error {
	for i := range binderFuncs {
		if binderFuncs[i] == nil {
			continue
		}
		if err := binderFuncs[i](p); err != nil {
			return err
		}
	}

	return nil
}

// BindParameterValueFunc binds parameter values on p. For a statement returned
// by PrepareStatement, a binder passed to Exec, Query or QueryRow, or their
// Context variants, binds values for that call only, and one passed to the
// statement's BindParameterValues binds defaults. Other PreparedStatement
// implementations are bound in place; see ExecContext.
type BindParameterValueFunc func(p PreparedStatement) error

// BindParameterValueFuncs is a list of parameter binders, applied in order.
type BindParameterValueFuncs []BindParameterValueFunc

// NewBindParameterValueFuncs returns a copy of the given binders, or nil when
// none are given.
func NewBindParameterValueFuncs(bindParameterValueFuncs ...BindParameterValueFunc) BindParameterValueFuncs {
	count := len(bindParameterValueFuncs)
	if count == 0 {
		return nil
	}
	newBindParameterValueFuncs := make(BindParameterValueFuncs, count)
	copy(newBindParameterValueFuncs, bindParameterValueFuncs)
	return newBindParameterValueFuncs
}

// BindParameterValue returns a BindParameterValueFunc that binds bindValue to
// every occurrence of the named parameter bindParameter, given without its '@'
// prefix, as in BindParameterValue("name", "John") for @name.
func BindParameterValue(bindParameter string, bindValue any) BindParameterValueFunc {
	return func(p PreparedStatement) error {
		return p.BindParameterValue(bindParameter, bindValue)
	}
}

// BindParameterValues applies the binders to the statement, so the values they
// bind become defaults. The binders run without the statement's lock and each
// bind is synchronized on its own, so an execution in another goroutine can
// copy the defaults while only some of the binders have run. An error stops
// the remaining binders; values bound before it are kept.
func (p *preparedStatement) BindParameterValues(binderFuncs ...BindParameterValueFunc) error {
	return applyBinders(p, binderFuncs)
}

var (
	_ PreparedStatement = (*preparedStatement)(nil)
	_ PreparedStatement = (*executionStatement)(nil)
)
