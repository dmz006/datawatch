// Get and List hand out copies: writing into one, at any depth, leaves the
// stored entry as it was.
package inference

import (
	"reflect"
	"testing"
)

// fill sets every exported field reachable from v to a non-empty value, so a
// field added later is covered too.
func fill(v reflect.Value) {
	switch v.Kind() {
	case reflect.String:
		v.SetString("a")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(1)
	case reflect.Float64:
		v.SetFloat(1)
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.Map:
		v.Set(reflect.MakeMap(v.Type()))
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(k)
		fill(e)
		v.SetMapIndex(k, e)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() && v.Field(i).Type().String() != "time.Time" {
				fill(v.Field(i))
			}
		}
	}
}

// scribble writes into everything v shares with another value: slice elements,
// map entries and pointed-to values.
func scribble(v reflect.Value, shared bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			scribble(v.Elem(), true)
		}
	case reflect.Slice:
		for i := 0; i < v.Len(); i++ {
			scribble(v.Index(i), true)
		}
	case reflect.Map:
		for _, k := range v.MapKeys() {
			v.SetMapIndex(k, reflect.Zero(v.Type().Elem()))
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() && v.Field(i).Type().String() != "time.Time" {
				scribble(v.Field(i), shared)
			}
		}
	case reflect.String:
		if shared {
			v.SetString("changed")
		}
	case reflect.Bool:
		if shared {
			v.SetBool(false)
		}
	case reflect.Int, reflect.Int64:
		if shared {
			v.SetInt(99)
		}
	case reflect.Float64:
		if shared {
			v.SetFloat(99)
		}
	}
}

func TestRegistryCopiesShareNothingWithTheStoredEntry(t *testing.T) {
	full := func() LLM {
		var l LLM
		fill(reflect.ValueOf(&l).Elem())
		l.Name, l.Tombstoned = "u", false
		return l
	}
	for name, read := range map[string]func(r *Registry) *LLM{
		"Get":  func(r *Registry) *LLM { l, _ := r.Get("u"); return l },
		"List": func(r *Registry) *LLM { return r.List()[0] },
	} {
		reg := NewRegistry()
		reg.LoadSnapshot([]LLM{full()})
		scribble(reflect.ValueOf(read(reg)).Elem(), false)
		if got, want := *read(reg), full(); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: writing into the copy changed the stored entry:\n got %+v\nwant %+v", name, got, want)
		}
	}
}
