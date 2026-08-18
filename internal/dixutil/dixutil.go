package dixutil

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"runtime"
	"sort"
	"strings"

	"github.com/pubgo/dix"
)

// Provide wraps dix.Provide and prints provider type/name when DI panics.
func Provide(di *dix.Dix, provider any) {
	defer reportPanic("provide", di, provider)
	dix.Provide(di, provider)
}

// Inject wraps dix.Inject and prints target type when DI panics.
func Inject[T any](di *dix.Dix, target T) T {
	defer reportPanic("inject", di, target)
	return dix.Inject(di, target)
}

func reportPanic(action string, di *dix.Dix, target any) {
	r := recover()
	if r == nil {
		return
	}

	_, _ = fmt.Fprint(os.Stderr, buildDiagnostic(action, di, target, r))

	panic(r)
}

func buildDiagnostic(action string, di *dix.Dix, target any, panicValue any) string {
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
		writeBusinessHints(&out, di, typ, val, panicValue)

		if typ.Kind() == reflect.Func {
			writeFuncDetails(&out, typ, val)
		}
		writeStructDetails(&out, typ, val)
		writeDependencyGraph(&out, typ)
	}

	writeCallers(&out)
	writeBusinessCallers(&out)
	writeDIProviderGraph(&out, di)
	return out.String()
}

func writeDIProviderGraph(out *bytes.Buffer, di *dix.Dix) {
	if di == nil {
		return
	}

	defer func() {
		_ = recover()
	}()

	g := di.Graph()
	if g == nil {
		return
	}

	providers := strings.TrimSpace(g.Providers)
	if providers == "" {
		return
	}

	_, _ = fmt.Fprintln(out, "  di_provider_graph_dot:")
	for _, line := range strings.Split(providers, "\n") {
		_, _ = fmt.Fprintf(out, "    %s\n", line)
	}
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

func writeStructDetails(out *bytes.Buffer, typ reflect.Type, val reflect.Value) {
	typ = unwrapPtrType(typ)
	val = unwrapPtrValue(val)
	if typ.Kind() != reflect.Struct || !val.IsValid() || val.Kind() != reflect.Struct {
		return
	}

	_, _ = fmt.Fprintln(out, "  struct_fields:")
	for i := range typ.NumField() {
		f := typ.Field(i)
		fv := val.Field(i)
		_, _ = fmt.Fprintf(
			out,
			"    - %d: %s %s exported=%t anonymous=%t settable=%t zero=%t nil=%t value=%s\n",
			i,
			f.Name,
			f.Type,
			f.IsExported(),
			f.Anonymous,
			fv.CanSet(),
			safeIsZero(fv),
			safeIsNil(fv),
			formatFieldValue(fv),
		)
	}
}

func writeBusinessHints(out *bytes.Buffer, di *dix.Dix, typ reflect.Type, val reflect.Value, panicValue any) {
	aName := typ.String()
	if typ.Kind() == reflect.Ptr {
		aName = typ.Elem().String()
	}
	_, _ = fmt.Fprintf(out, "  a_name: %s\n", aName)
	_, _ = fmt.Fprintf(out, "  a_component: %s\n", aName)

	structType := unwrapPtrType(typ)
	if structType.Kind() != reflect.Struct {
		return
	}

	structVal := unwrapPtrValue(val)
	panicText := fmt.Sprintf("%v", panicValue)
	type depCandidate struct {
		field  string
		typeS  string
		reason string
		bizTag string
		score  int
	}
	var candidates []depCandidate
	for i := range structType.NumField() {
		f := structType.Field(i)
		reason := ""

		if !f.IsExported() {
			reason = "unexported field, reflect cannot set"
		} else if structVal.IsValid() && structVal.Kind() == reflect.Struct {
			fv := structVal.Field(i)
			if safeIsZero(fv) && isDependencyLikeKind(fv.Kind()) {
				reason = "zero value, possible missing provider"
			}
		}

		if reason == "" {
			continue
		}
		businessTag := typeBusinessTag(f.Type)
		candidates = append(candidates, depCandidate{
			field:  f.Name,
			typeS:  f.Type.String(),
			reason: reason,
			bizTag: businessTag,
			score:  dependencyScore(f.Name, f.Type.String(), reason),
		})
	}

	if len(candidates) == 0 {
		return
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].score > candidates[j].score
	})

	best := candidates[0]
	if best.bizTag != "" {
		_, _ = fmt.Fprintf(out, "  likely_failed_dependency: %s %s (reason=%s, biz=%s)\n", best.field, best.typeS, best.reason, best.bizTag)
	} else {
		_, _ = fmt.Fprintf(out, "  likely_failed_dependency: %s %s (reason=%s)\n", best.field, best.typeS, best.reason)
	}
	writeLikelyErrorChain(out, aName, best)
	writeFailureChainFromDI(out, di, aName, best.typeS)

	_, _ = fmt.Fprintln(out, "  b_candidates:")
	limit := len(candidates)
	if limit > 8 {
		limit = 8
	}
	for i := 0; i < limit; i++ {
		if candidates[i].bizTag != "" {
			_, _ = fmt.Fprintf(out, "    - %s %s (%s, biz=%s)\n", candidates[i].field, candidates[i].typeS, candidates[i].reason, candidates[i].bizTag)
			continue
		}
		_, _ = fmt.Fprintf(out, "    - %s %s (%s)\n", candidates[i].field, candidates[i].typeS, candidates[i].reason)
	}
	if len(candidates) > limit {
		_, _ = fmt.Fprintf(out, "    - ... and %d more\n", len(candidates)-limit)
	}

	if strings.Contains(panicText, "reflect.Value.Set") {
		_, _ = fmt.Fprintln(out, "  hint: this panic commonly means a target field is unexported or not settable")
	}
}

func dependencyScore(fieldName, typeName, reason string) int {
	field := strings.ToLower(fieldName)
	typeS := strings.ToLower(typeName)
	reasonS := strings.ToLower(reason)
	score := 0

	if strings.Contains(reasonS, "unexported") {
		score += 30
	}
	if strings.Contains(reasonS, "missing provider") {
		score += 20
	}

	for _, key := range []string{"logger", "log", "mfa", "service", "repo", "client", "config", "conf"} {
		if strings.Contains(field, key) {
			score += 15
		}
		if strings.Contains(typeS, key) {
			score += 10
		}
	}

	return score
}

func writeLikelyErrorChain(out *bytes.Buffer, component string, c struct {
	field  string
	typeS  string
	reason string
	bizTag string
	score  int
}) {
	_, _ = fmt.Fprintln(out, "  likely_error_chain:")
	_, _ = fmt.Fprintf(out, "    - %s\n", component)
	if c.bizTag != "" {
		_, _ = fmt.Fprintf(out, "    - %s (%s, biz=%s)\n", c.field, c.typeS, c.bizTag)
	} else {
		_, _ = fmt.Fprintf(out, "    - %s (%s)\n", c.field, c.typeS)
	}
	_, _ = fmt.Fprintf(out, "    - reason: %s\n", c.reason)
}

func writeFailureChainFromDI(out *bytes.Buffer, di *dix.Dix, aType, bType string) {
	if di == nil {
		return
	}

	defer func() {
		_ = recover()
	}()

	g := di.Graph()
	if g == nil || strings.TrimSpace(g.Providers) == "" {
		return
	}

	deps := buildTypeDependencyGraphFromDot(g.Providers)
	if len(deps) == 0 {
		return
	}

	aNode := resolveGraphTypeNode(deps, aType)
	bNode := resolveGraphTypeNode(deps, bType)
	if aNode == "" || bNode == "" {
		return
	}

	pathAB, ok := findDepPath(deps, aNode, bNode, 8)
	if !ok {
		return
	}

	pathBC := longestDepPathFrom(deps, bNode, 6)
	rev := reverseCopy(pathBC)
	if len(rev) > 0 && rev[len(rev)-1] == bNode {
		rev = rev[:len(rev)-1]
	}

	chain := append(rev, pathAB...)
	chain = dedupConsecutive(chain)
	if len(chain) < 2 {
		return
	}

	_, _ = fmt.Fprintln(out, "  failure_chain:")
	_, _ = fmt.Fprintf(out, "    - %s\n", strings.Join(chain, " -> "))
}

func buildTypeDependencyGraphFromDot(dot string) map[string][]string {
	type edge struct{ from, to string }
	var edges []edge

	for _, line := range strings.Split(dot, "\n") {
		line = strings.TrimSpace(line)
		if !strings.Contains(line, "->") || !strings.Contains(line, "\"") {
			continue
		}
		parts := strings.Split(line, "\"")
		if len(parts) < 4 {
			continue
		}
		edges = append(edges, edge{from: parts[1], to: parts[3]})
	}

	toFuncs := map[string][]string{}
	fromFuncs := map[string][]string{}
	for _, e := range edges {
		if !looksFuncNode(e.from) && looksFuncNode(e.to) {
			toFuncs[e.to] = appendUniqueString(toFuncs[e.to], e.from)
		}
		if looksFuncNode(e.from) && !looksFuncNode(e.to) {
			fromFuncs[e.from] = appendUniqueString(fromFuncs[e.from], e.to)
		}
	}

	deps := map[string][]string{}
	for fn, inputs := range toFuncs {
		outs := fromFuncs[fn]
		for _, out := range outs {
			for _, in := range inputs {
				deps[out] = appendUniqueString(deps[out], in)
			}
		}
	}

	for k := range deps {
		sort.Strings(deps[k])
	}
	return deps
}

func looksFuncNode(s string) bool {
	if s == "" {
		return false
	}
	if strings.Contains(s, "(") && strings.Contains(s, ")") {
		return true
	}
	return strings.Contains(s, "/") || strings.Contains(s, ":")
}

func resolveGraphTypeNode(graph map[string][]string, raw string) string {
	if raw == "" {
		return ""
	}

	if _, ok := graph[raw]; ok {
		return raw
	}

	norm := normalizeTypeName(raw)
	for k := range graph {
		if normalizeTypeName(k) == norm {
			return k
		}
	}

	for k, deps := range graph {
		for _, d := range deps {
			if normalizeTypeName(d) == norm {
				return d
			}
		}
		if normalizeTypeName(k) == norm {
			return k
		}
	}
	return ""
}

func normalizeTypeName(s string) string {
	s = strings.TrimSpace(s)
	for strings.HasPrefix(s, "*") {
		s = strings.TrimPrefix(s, "*")
	}
	return s
}

func findDepPath(graph map[string][]string, start, target string, maxDepth int) ([]string, bool) {
	if start == "" || target == "" {
		return nil, false
	}
	if normalizeTypeName(start) == normalizeTypeName(target) {
		return []string{start}, true
	}

	visited := map[string]bool{}
	var dfs func(cur string, depth int) ([]string, bool)
	dfs = func(cur string, depth int) ([]string, bool) {
		if depth > maxDepth {
			return nil, false
		}
		visited[cur] = true
		for _, nxt := range graph[cur] {
			if normalizeTypeName(nxt) == normalizeTypeName(target) {
				return []string{cur, nxt}, true
			}
			if visited[nxt] {
				continue
			}
			if sub, ok := dfs(nxt, depth+1); ok {
				return append([]string{cur}, sub...), true
			}
		}
		return nil, false
	}

	return dfs(start, 0)
}

func longestDepPathFrom(graph map[string][]string, start string, maxDepth int) []string {
	best := []string{start}
	visited := map[string]bool{}

	var dfs func(cur string, depth int, path []string)
	dfs = func(cur string, depth int, path []string) {
		if depth > maxDepth {
			return
		}
		if len(path) > len(best) {
			best = append([]string(nil), path...)
		}
		visited[cur] = true
		for _, nxt := range graph[cur] {
			if visited[nxt] {
				continue
			}
			dfs(nxt, depth+1, append(path, nxt))
		}
		visited[cur] = false
	}

	dfs(start, 0, []string{start})
	return best
}

func reverseCopy(in []string) []string {
	out := make([]string, len(in))
	for i := range in {
		out[len(in)-1-i] = in[i]
	}
	return out
}

func dedupConsecutive(in []string) []string {
	if len(in) == 0 {
		return in
	}
	out := []string{in[0]}
	for i := 1; i < len(in); i++ {
		if normalizeTypeName(in[i]) == normalizeTypeName(out[len(out)-1]) {
			continue
		}
		out = append(out, in[i])
	}
	return out
}

func appendUniqueString(ss []string, s string) []string {
	for _, item := range ss {
		if item == s {
			return ss
		}
	}
	return append(ss, s)
}

func writeDependencyGraph(out *bytes.Buffer, typ reflect.Type) {
	root := unwrapPtrType(typ)
	if root == nil {
		return
	}

	type edge struct {
		from string
		to   string
		via  string
	}

	const maxDepth = 3
	const maxEdges = 60
	visited := map[string]bool{}
	var edges []edge

	var walk func(t reflect.Type, depth int)
	walk = func(t reflect.Type, depth int) {
		if t == nil || depth > maxDepth || len(edges) >= maxEdges {
			return
		}
		t = unwrapPtrType(t)
		if t == nil {
			return
		}

		key := fmt.Sprintf("%s@%d", t.String(), depth)
		if visited[key] {
			return
		}
		visited[key] = true

		switch t.Kind() {
		case reflect.Struct:
			for i := 0; i < t.NumField() && len(edges) < maxEdges; i++ {
				f := t.Field(i)
				ft := normalizeDependencyType(f.Type)
				if ft == nil {
					continue
				}
				edges = append(edges, edge{from: t.String(), to: ft.String(), via: f.Name})
				walk(ft, depth+1)
			}
		case reflect.Func:
			for i := 0; i < t.NumIn() && len(edges) < maxEdges; i++ {
				it := normalizeDependencyType(t.In(i))
				if it == nil {
					continue
				}
				edges = append(edges, edge{from: t.String(), to: it.String(), via: fmt.Sprintf("arg%d", i)})
				walk(it, depth+1)
			}
		}
	}

	walk(root, 0)
	if len(edges) == 0 {
		return
	}

	_, _ = fmt.Fprintln(out, "  dependency_graph:")
	for _, e := range edges {
		_, _ = fmt.Fprintf(out, "    - %s --%s--> %s\n", e.from, e.via, e.to)
	}
	if len(edges) >= maxEdges {
		_, _ = fmt.Fprintf(out, "    - ... truncated, max edges=%d\n", maxEdges)
	}
}

func normalizeDependencyType(t reflect.Type) reflect.Type {
	if t == nil {
		return nil
	}

	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}

	switch t.Kind() {
	case reflect.Struct, reflect.Interface, reflect.Func:
		return t
	default:
		return nil
	}
}

func unwrapPtrType(typ reflect.Type) reflect.Type {
	for typ.Kind() == reflect.Ptr {
		typ = typ.Elem()
	}
	return typ
}

func unwrapPtrValue(v reflect.Value) reflect.Value {
	for v.IsValid() && v.Kind() == reflect.Ptr {
		if v.IsNil() {
			return reflect.Value{}
		}
		v = v.Elem()
	}
	return v
}

func safeIsZero(v reflect.Value) bool {
	defer func() {
		_ = recover()
	}()
	return v.IsZero()
}

func safeIsNil(v reflect.Value) bool {
	defer func() {
		_ = recover()
	}()
	switch v.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return v.IsNil()
	default:
		return false
	}
}

func formatFieldValue(v reflect.Value) string {
	defer func() {
		_ = recover()
	}()

	if !v.IsValid() {
		return "<invalid>"
	}

	kind := v.Kind()
	if kind == reflect.Ptr {
		if v.IsNil() {
			return "<nil ptr>"
		}
		return "*" + v.Elem().Type().String()
	}

	if !v.CanInterface() {
		switch kind {
		case reflect.Slice, reflect.Array:
			return fmt.Sprintf("<%s len=%d>", v.Type(), v.Len())
		case reflect.Map:
			return fmt.Sprintf("<%s len=%d>", v.Type(), v.Len())
		case reflect.String:
			return fmt.Sprintf("<string len=%d>", v.Len())
		default:
			return "<unexported>"
		}
	}

	switch x := v.Interface().(type) {
	case string:
		if len(x) > 128 {
			return fmt.Sprintf("%q...(len=%d)", x[:128], len(x))
		}
		return fmt.Sprintf("%q", x)
	default:
		return fmt.Sprintf("%#v", x)
	}
}

func isDependencyLikeKind(kind reflect.Kind) bool {
	switch kind {
	case reflect.Interface, reflect.Pointer, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return true
	default:
		return false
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

func writeBusinessCallers(out *bytes.Buffer) {
	pcs := make([]uintptr, 96)
	n := runtime.Callers(3, pcs)
	frames := runtime.CallersFrames(pcs[:n])

	var callers []string
	for {
		frame, more := frames.Next()
		if isBusinessFrame(frame.Function) {
			callers = append(callers, fmt.Sprintf("%s (%s:%d)", frame.Function, frame.File, frame.Line))
			if len(callers) >= 8 {
				break
			}
		}

		if !more {
			break
		}
	}

	if len(callers) == 0 {
		return
	}

	_, _ = fmt.Fprintln(out, "  business_callers:")
	for _, caller := range callers {
		_, _ = fmt.Fprintf(out, "    - %s\n", caller)
	}
}

func isBusinessFrame(fn string) bool {
	if fn == "" {
		return false
	}
	if strings.Contains(fn, "runtime.") ||
		strings.Contains(fn, "reflect.") ||
		strings.Contains(fn, "github.com/pubgo/dix") ||
		strings.Contains(fn, "github.com/urfave/cli") ||
		strings.Contains(fn, "github.com/pubgo/funk") ||
		strings.Contains(fn, "internal/dixutil") {
		return false
	}

	return strings.Contains(fn, "service") ||
		strings.Contains(fn, "mfa") ||
		strings.Contains(fn, "bootstrap") ||
		strings.Contains(fn, "cmds/") ||
		strings.Contains(fn, "github.com/aginetwork7/")
}

func typeBusinessTag(t reflect.Type) string {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t == nil {
		return ""
	}

	parts := strings.Split(t.String(), ".")
	if len(parts) > 0 {
		name := strings.ToLower(parts[len(parts)-1])
		if strings.Contains(name, "service") || strings.Contains(name, "mfa") {
			return name
		}
	}

	pkg := strings.ToLower(t.PkgPath())
	for _, key := range []string{"mfaservice", "service", "biz", "domain"} {
		if strings.Contains(pkg, key) {
			return key
		}
	}
	return ""
}
