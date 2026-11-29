package sqlext

import "reflect"

// isNil also reports a typed nil held in an interface, such as a nil
// *sql.DB passed as an executor, which a plain == nil check misses and whose
// methods would panic when called.
func isNil(v any) bool {
	if v == nil {
		return true
	}

	valueOf := reflect.ValueOf(v)

	switch valueOf.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return valueOf.IsNil()
	}

	return false
}
