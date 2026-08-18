package dixutil

import (
	"fmt"
	"os"
	"reflect"
	"runtime"

	"github.com/pubgo/dix/v2"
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

	typeName := "<nil>"
	funcName := ""
	if t := reflect.TypeOf(target); t != nil {
		typeName = t.String()
	}
	if v := reflect.ValueOf(target); v.IsValid() && v.Kind() == reflect.Func {
		if fn := runtime.FuncForPC(v.Pointer()); fn != nil {
			funcName = fn.Name()
		}
	}

	if funcName != "" {
		_, _ = fmt.Fprintf(os.Stderr, "lava: dix %s failed, type=%s, func=%s, panic=%v\n", action, typeName, funcName, r)
	} else {
		_, _ = fmt.Fprintf(os.Stderr, "lava: dix %s failed, type=%s, panic=%v\n", action, typeName, r)
	}

	panic(r)
}
