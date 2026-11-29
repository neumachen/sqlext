package sqlext

import "reflect"

// FieldSlotsClear reports whether every column slot of s is back at its zero
// value, so tests can check that no row data is retained between calls.
func FieldSlotsClear[T any](s *RowScanner[T]) bool {
	for _, slot := range s.slots {
		if !reflect.ValueOf(slot.dest).Elem().FieldByName("value").IsZero() {
			return false
		}
	}
	return len(s.slots) > 0
}
