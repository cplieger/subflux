package mediasource

import (
	"reflect"
	"slices"
	"testing"
)

// TestProbeEqualComparesEveryField: probes differing in any one field of
// Probe or its Capabilities are not equal, so a field added there without
// joining Probe.equal fails here.
func TestProbeEqualComparesEveryField(t *testing.T) {
	var walk func(typ reflect.Type, index []int, name string)
	walk = func(typ reflect.Type, index []int, name string) {
		for i := range typ.NumField() {
			f := typ.Field(i)
			at, path := append(slices.Clone(index), i), name+"."+f.Name
			if f.Type.Kind() == reflect.Struct {
				walk(f.Type, at, path)
				continue
			}
			var a, b Probe
			v := reflect.ValueOf(&b).Elem().FieldByIndex(at)
			switch v.Kind() {
			case reflect.String:
				v.SetString("x")
			case reflect.Bool:
				v.SetBool(true)
			case reflect.Map:
				m := reflect.MakeMap(v.Type())
				m.SetMapIndex(reflect.Zero(v.Type().Key()), reflect.Zero(v.Type().Elem()))
				v.Set(m)
			default:
				t.Fatalf("%s is a %s, which this test cannot vary", path, v.Kind())
			}
			if a.equal(&b) {
				t.Errorf("probes differing only in %s are equal; compare it in Probe.equal", path)
			}
		}
	}
	walk(reflect.TypeFor[Probe](), nil, "Probe")
}
