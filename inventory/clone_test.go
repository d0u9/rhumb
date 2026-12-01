package inventory

import (
	"reflect"
	"testing"
)

// fill gives every slice, map and pointer reachable from v one element, so
// the sharing check below sees each of them, including fields added later.
func fill(v reflect.Value, depth int) {
	if depth > 8 || !v.CanSet() {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), depth+1)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), depth+1)
	case reflect.Map:
		key, elem := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(key, depth+1)
		fill(elem, depth+1)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(key, elem)
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i), depth+1)
		}
	case reflect.String:
		v.SetString("x")
	}
}

// shared reports the first path at which a and b share memory.
func shared(a, b reflect.Value, path string) string {
	switch a.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if a.IsNil() {
			return ""
		}
		if a.Kind() != reflect.Slice || a.Len() > 0 {
			if a.UnsafePointer() == b.UnsafePointer() {
				return path
			}
		}
		switch a.Kind() {
		case reflect.Pointer:
			return shared(a.Elem(), b.Elem(), path)
		case reflect.Slice:
			for i := range a.Len() {
				if p := shared(a.Index(i), b.Index(i), path+"[]"); p != "" {
					return p
				}
			}
		case reflect.Map:
			for it := a.MapRange(); it.Next(); {
				if p := shared(it.Value(), b.MapIndex(it.Key()), path+"{}"); p != "" {
					return p
				}
			}
		}
	case reflect.Struct:
		for i := range a.NumField() {
			if p := shared(a.Field(i), b.Field(i), path+"."+a.Type().Field(i).Name); p != "" {
				return p
			}
		}
	}
	return ""
}

func TestCloneSharesNothing(t *testing.T) {
	var r Root
	fill(reflect.ValueOf(&r).Elem(), 0)
	c := r.Clone()
	if !reflect.DeepEqual(&r, c) {
		t.Fatal("clone differs from the original")
	}
	if p := shared(reflect.ValueOf(r), reflect.ValueOf(*c), "Root"); p != "" {
		t.Fatalf("clone shares %s with the original", p)
	}
}
