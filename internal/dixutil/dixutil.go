package dixutil

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"strings"

	"github.com/pubgo/dix"
)

// Provide wraps dix.Provide and prints provider type/name when DI panics.
func Provide(di *dix.Dix, provider any) {
	defer reportPanic("provide", provider)
	dix.Provide(di, provider)
}

// Inject wraps dix.Inject and prints target type when DI panics.
func Inject[T any](di *dix.Dix, target T) T {
	defer reportPanic("inject", target)
	return dix.Inject(di, target)
}

func reportPanic(action string, target any) {
	r := recover()
	if r == nil {
		return
	}

	_, _ = fmt.Fprint(os.Stderr, buildDiagnostic(action, target, r))

	panic(r)
}

func buildDiagnostic(action string, target any, panicValue any) string {
	var out bytes.Buffer
	typ := reflect.TypeOf(target)
	val := reflect.ValueOf(target)

	_, _ = fmt.Fprintf(&out, "lava: dix %s failed\n", action)
	_, _ = fmt.Fprintf(&out, "  panic: %v\n", panicValue)
	_, _ = fmt.Fprintf(&out, "  panic_type: %T\n", panicValue)

	if typ == nil {
		_, _ = fmt.Fprintln(&out, "  target_type: <nil>")
	} else {
		_, _ = fmt.Fprintf(&out, "  target_type: %s\n", typ.String())
		_, _ = fmt.Fprintf(&out, "  target_kind: %s\n", typ.Kind())
		if typ.PkgPath() != "" {
			_, _ = fmt.Fprintf(&out, "  target_pkg: %s\n", typ.PkgPath())
		}

		if typ.Kind() == reflect.Func {
			writeFuncDetails(&out, typ, val)
		}
		writeStructDetails(&out, typ)
	}

	writeCallers(&out)
	return out.String()
}

func writeFuncDetails(out *bytes.Buffer, typ reflect.Type, val reflect.Value) {
	if val.IsValid() {
		if fn := runtime.FuncForPC(val.Pointer()); fn != nil {
			_, _ = fmt.Fprintf(out, "  target_func: %s\n", fn.Name())
		}
	}

	var in []string
	for i := range typ.NumIn() {
		in = append(in, typ.In(i).String())
	}
	var outTypes []string
	for i := range typ.NumOut() {
		outTypes = append(outTypes, typ.Out(i).String())
	}
	_, _ = fmt.Fprintf(out, "  func_signature: (%s) -> (%s)\n", strings.Join(in, ", "), strings.Join(outTypes, ", "))
}

func writeStructDetails(out *bytes.Buffer, typ reflect.Type) {
	for typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	if typ.Kind() != reflect.Struct {
		return
	}

	_, _ = fmt.Fprintln(out, "  struct_fields:")
	for i := range typ.NumField() {
		f := typ.Field(i)
		_, _ = fmt.Fprintf(out, "    - %d: %s %s exported=%t anonymous=%t\n", i, f.Name, f.Type, f.IsExported(), f.Anonymous)
	}
}

func writeCallers(out *bytes.Buffer) {
	pcs := make([]uintptr, 32)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])

	_, _ = fmt.Fprintln(out, "  call_stack:")
	depth := 0
	for {
		frame, more := frames.Next()
		if shouldSkipFrame(frame.Function) {
			if !more {
				break
			}
			continue
		}

		_, _ = fmt.Fprintf(out, "    - %s (%s:%d)\n", frame.Function, frame.File, frame.Line)
		depth++
		if depth >= 12 {
			break
		}

		if !more {
			break
		}
	}
}

func shouldSkipFrame(fn string) bool {
	return strings.Contains(fn, "runtime.") || strings.Contains(fn, "internal/dixutil")
}
