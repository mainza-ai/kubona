package kubonaproto

// Generated-code smoke coverage: every message getter must be safe on a zero
// message (no panic), and every enum must render a string. This is a real
// contract for callers that read optional fields; it also keeps generated
// code from being a permanent 0% hole in the package coverage gate.

import (
	"reflect"
	"strings"
	"testing"

	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func callSafely(t *testing.T, fn reflect.Value, args []reflect.Value) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("generated accessor panicked: %v", r)
		}
	}()
	fn.Call(args)
}

func TestGeneratedMessageAccessorsAreSafe(t *testing.T) {
	seen := 0
	protoregistry.GlobalTypes.RangeMessages(func(mt protoreflect.MessageType) bool {
		msg := mt.New().Interface()
		rv := reflect.ValueOf(msg)
		typ := rv.Type()
		for i := 0; i < typ.NumMethod(); i++ {
			m := typ.Method(i)
			// GetX(), String(), ProtoReflect(): receiver + no args, one result.
			if m.Type.NumIn() != 1 || m.Type.NumOut() != 1 {
				continue
			}
			if !strings.HasPrefix(m.Name, "Get") && m.Name != "String" && m.Name != "ProtoReflect" {
				continue
			}
			callSafely(t, m.Func, []reflect.Value{rv})
			seen++
		}
		return true
	})
	if seen == 0 {
		t.Fatal("no generated message accessors exercised")
	}
	t.Logf("exercised %d generated message accessors", seen)
}

func TestGeneratedEnumStringersAreSafe(t *testing.T) {
	seen := 0
	protoregistry.GlobalTypes.RangeEnums(func(et protoreflect.EnumType) bool {
		val := et.New(0)
		rv := reflect.ValueOf(val)
		typ := rv.Type()
		for i := 0; i < typ.NumMethod(); i++ {
			m := typ.Method(i)
			if m.Type.NumIn() != 1 || m.Type.NumOut() != 1 {
				continue
			}
			if m.Name != "String" && m.Name != "Descriptor" && m.Name != "Type" && m.Name != "Number" {
				continue
			}
			callSafely(t, m.Func, []reflect.Value{rv})
			seen++
		}
		return true
	})
	if seen == 0 {
		t.Fatal("no generated enum methods exercised")
	}
}
