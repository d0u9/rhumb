// Package deepcopy copies a value with everything it reaches, for the one deep
// copy that the owner of a type offers.
package deepcopy

import "reflect"

// Of is a copy of v that shares no slice, map or pointer with it. Unexported
// fields are copied by value, so a type that keeps a reference in one is not
// for this.
func Of[T any](v T) T {
	return value(reflect.ValueOf(&v).Elem()).Interface().(T)
}

// value copies v and everything it reaches.
func value(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		out := reflect.New(v.Type().Elem())
		out.Elem().Set(value(v.Elem()))
		return out
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		out := reflect.New(v.Type()).Elem()
		out.Set(value(v.Elem()))
		return out
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		out := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		for i := range v.Len() {
			out.Index(i).Set(value(v.Index(i)))
		}
		return out
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		out := reflect.MakeMapWithSize(v.Type(), v.Len())
		for it := v.MapRange(); it.Next(); {
			out.SetMapIndex(it.Key(), value(it.Value()))
		}
		return out
	case reflect.Struct:
		out := reflect.New(v.Type()).Elem()
		out.Set(v)
		for i := range v.NumField() {
			if out.Field(i).CanSet() {
				out.Field(i).Set(value(v.Field(i)))
			}
		}
		return out
	default:
		return v
	}
}
