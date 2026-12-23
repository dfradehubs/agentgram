package models

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/overloads"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/common/types/ref"
	"github.com/google/cel-go/common/types/traits"
	"github.com/google/cel-go/interpreter"
)

// CEL compares values of different types as "not equal" rather than failing, so
// args.env == 'prod' is false for ["prod"], and args.env.startsWith('prod') is
// false for the JSON text "[\"prod\"]", even when the upstream unwraps them. A
// deny rule would be skipped and a negated allow rule would pass.
//
// strictCELCall replaces the comparison functions with versions that return an
// error when they do not match but a value nested in the argument would. An
// evaluation error denies the call, whatever the rule's effect. sized comes
// from sizeOperands.
func strictCELCall(i interpreter.InterpretableV2, sized map[int64]bool) (interpreter.InterpretableV2, error) {
	call, ok := i.(interpreter.InterpretableCall)
	if !ok {
		return i, nil
	}
	if call.Function() == overloads.Size && len(call.Args()) == 1 {
		size := strictSize
		if sized[call.ID()] {
			size = sizeOf
		}
		return interpreter.NewCall(call.ID(), call.Function(), call.OverloadID(), call.Args(), func(args ...ref.Val) ref.Val {
			return size(args[0])
		}), nil
	}
	if cmp, ok := sizeComparisons[call.Function()]; ok && sized[call.ID()] {
		return interpreter.NewCall(call.ID(), call.Function(), call.OverloadID(), call.Args(), func(args ...ref.Val) ref.Val {
			return compareSizes(cmp, args[0], args[1])
		}), nil
	}
	var impl func(l, r ref.Val) ref.Val
	switch call.Function() {
	case operators.Equals:
		impl = strictEqual
	case operators.NotEquals:
		impl = strictNotEqual
	case operators.In:
		impl = strictIn
	case overloads.StartsWith:
		impl = strictText(types.StringStartsWith)
	case overloads.EndsWith:
		impl = strictText(types.StringEndsWith)
	case overloads.Contains:
		impl = strictText(types.StringContains)
	case overloads.Matches:
		impl = strictText(func(l, r ref.Val) ref.Val {
			m, ok := l.(traits.Matcher)
			if !ok {
				return types.MaybeNoSuchOverloadErr(l)
			}
			return m.Match(r)
		})
	default:
		return i, nil
	}
	if len(call.Args()) != 2 {
		return i, nil
	}
	return interpreter.NewCall(call.ID(), call.Function(), call.OverloadID(), call.Args(), func(args ...ref.Val) ref.Val {
		return impl(args[0], args[1])
	}), nil
}

func errNestedValue() ref.Val {
	return types.NewErr("the compared value may be nested in a list, an object or a JSON string")
}

func strictEqual(l, r ref.Val) ref.Val {
	eq := types.Equal(l, r)
	if eq != types.False {
		return eq
	}
	if mayHide(l, r) || mayHide(r, l) {
		return errNestedValue()
	}
	return eq
}

func strictNotEqual(l, r ref.Val) ref.Val {
	eq := strictEqual(l, r)
	if b, ok := eq.(types.Bool); ok {
		return !b
	}
	return eq
}

// mayHide reports whether an upstream could read want out of v, two values
// that CEL considers different.
func mayHide(v, want ref.Val) bool {
	if !isCELScalar(want) {
		// Two lists or objects are compared as such, but JSON text is not.
		s, ok := v.(types.String)
		if !ok {
			return false
		}
		if len(s) > maxNestedJSONBytes && looksLikeJSONContainer(string(s)) {
			return true
		}
		_, isJSON, tooDeep := decodeJSONContainer(string(s))
		return isJSON || tooDeep
	}
	if isCELScalar(v) {
		if v.Type() != want.Type() && sameScalarText(celText(v), celText(want)) {
			return true // "true" and true, "5" and 5: upstreams coerce them
		}
		if s, ok := v.(types.String); !ok || !looksLikeJSONContainer(string(s)) {
			return false
		}
	}
	in := celNested(v)
	return in.opaque || slices.Contains(in.texts, celText(want))
}

func sameScalarText(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	x, errX := strconv.ParseFloat(strings.TrimSpace(a), 64)
	y, errY := strconv.ParseFloat(strings.TrimSpace(b), 64)
	return errX == nil && errY == nil && x == y
}

func strictIn(elem, container ref.Val) ref.Val {
	c, ok := container.(traits.Container)
	if !ok {
		return types.MaybeNoSuchOverloadErr(container)
	}
	in := c.Contains(elem)
	if in != types.False {
		return in
	}
	if sz, ok := container.(traits.Sizer); ok {
		if n, ok := sz.Size().(types.Int); ok && n > maxNestedValues {
			return errNestedValue()
		}
	}
	// Collect elem's nested values once, whatever the size of the container.
	var hidden nestedValues
	if mayNest(elem) {
		if hidden = celNested(elem); hidden.opaque {
			return errNestedValue()
		}
	}
	decoded := 0
	it := container.(traits.Iterable).Iterator() // list elements or map keys
	for it.HasNext() == types.True {
		candidate := it.Next()
		if isCELScalar(candidate) && slices.Contains(hidden.texts, celText(candidate)) {
			return errNestedValue()
		}
		if !mayNest(candidate) {
			if mayHide(candidate, elem) {
				return errNestedValue()
			}
			continue
		}
		if s, ok := candidate.(types.String); ok {
			if decoded += len(s); decoded > maxNestedJSONBytes {
				return errNestedValue()
			}
		}
		if !isCELScalar(elem) || !isCELScalar(candidate) {
			if mayHide(candidate, elem) || mayHide(elem, candidate) {
				return errNestedValue()
			}
		}
		// 'env' in [{"env": ...}]: a list of objects where an object is expected.
		if isCELScalar(elem) {
			in, text := celNested(candidate), celText(elem)
			if in.opaque || slices.Contains(in.texts, text) || slices.Contains(in.keys, text) {
				return errNestedValue()
			}
		}
	}
	return in
}

// mayNest reports whether v is a list, an object or a string that looks like one.
func mayNest(v ref.Val) bool {
	s, isString := v.(types.String)
	return !isCELScalar(v) || (isString && looksLikeJSONContainer(string(s)))
}

// strictText wraps a string predicate. Lists and objects already fail with "no
// such overload"; this covers a list or object inside a JSON string, whose
// nested values must all give the same answer as the whole text.
func strictText(match func(l, r ref.Val) ref.Val) func(l, r ref.Val) ref.Val {
	return func(l, r ref.Val) ref.Val {
		out := match(l, r)
		if s, ok := l.(types.String); types.IsUnknownOrError(out) || !ok || !looksLikeJSONContainer(string(s)) {
			return out
		}
		in := celNested(l)
		if in.opaque {
			return errNestedValue()
		}
		texts := in.texts
		if out == types.False {
			texts = append(texts, in.jsonTexts...)
		}
		for _, text := range texts {
			if match(types.String(text), r) != out {
				return errNestedValue()
			}
		}
		return out
	}
}

// size() of a JSON string counts its characters, while the upstream may see the
// elements of the list: size(args.ids) == 0 is false for "[]". A comparison
// with size() is therefore made with both sizes, and fails when they disagree.

// bothSizes is the size of a JSON string, and of the list or object in it.
type bothSizes struct {
	types.Int
	decoded types.Int
}

var sizeComparisons = map[string]func(l, r ref.Val) ref.Val{
	operators.Equals:        strictEqual,
	operators.NotEquals:     strictNotEqual,
	operators.Less:          orderedBy(func(c types.Int) bool { return c < 0 }),
	operators.LessEquals:    orderedBy(func(c types.Int) bool { return c <= 0 }),
	operators.Greater:       orderedBy(func(c types.Int) bool { return c > 0 }),
	operators.GreaterEquals: orderedBy(func(c types.Int) bool { return c >= 0 }),
}

func orderedBy(holds func(c types.Int) bool) func(l, r ref.Val) ref.Val {
	return func(l, r ref.Val) ref.Val {
		cmp, ok := l.(traits.Comparer)
		if !ok {
			return types.MaybeNoSuchOverloadErr(l)
		}
		c, ok := cmp.Compare(r).(types.Int)
		if !ok {
			return types.MaybeNoSuchOverloadErr(r) // such as NaN
		}
		return types.Bool(holds(c))
	}
}

// sizeOperands returns the ids of the comparisons with a size() operand, and of
// those size() calls.
func sizeOperands(a *cel.Ast) map[int64]bool {
	ids := map[int64]bool{}
	ast.PreOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() != ast.CallKind || sizeComparisons[e.AsCall().FunctionName()] == nil {
			return
		}
		for _, operand := range e.AsCall().Args() {
			if operand.Kind() == ast.CallKind && operand.AsCall().FunctionName() == overloads.Size {
				ids[e.ID()], ids[operand.ID()] = true, true
			}
		}
	}))
	return ids
}

// sizeOf is size(), or bothSizes for a JSON string.
func sizeOf(v ref.Val) ref.Val {
	sizer, ok := v.(traits.Sizer)
	if !ok {
		return types.MaybeNoSuchOverloadErr(v)
	}
	size := sizer.Size()
	s, isString := v.(types.String)
	n, isInt := size.(types.Int)
	if !isString || !isInt || !looksLikeJSONContainer(string(s)) {
		return size
	}
	if len(s) > maxNestedJSONBytes {
		return errNestedValue()
	}
	decoded, isJSON, tooDeep := decodeJSONContainer(string(s))
	if tooDeep {
		return errNestedValue()
	}
	if !isJSON {
		return size
	}
	switch x := decoded.(type) {
	case []interface{}:
		return bothSizes{Int: n, decoded: types.Int(len(x))}
	case map[string]interface{}:
		return bothSizes{Int: n, decoded: types.Int(len(x))}
	}
	return size
}

// strictSize is size() outside a direct comparison, where there is no telling
// whether the two sizes make a difference.
func strictSize(v ref.Val) ref.Val {
	size := sizeOf(v)
	if _, ambiguous := size.(bothSizes); ambiguous {
		return errNestedValue()
	}
	return size
}

func compareSizes(cmp func(l, r ref.Val) ref.Val, l, r ref.Val) ref.Val {
	var out ref.Val
	for _, x := range possibleSizes(l) {
		for _, y := range possibleSizes(r) {
			res := cmp(x, y)
			if types.IsUnknownOrError(res) {
				return res
			}
			if out != nil && out != res {
				return errNestedValue()
			}
			out = res
		}
	}
	return out
}

func possibleSizes(v ref.Val) []ref.Val {
	if b, ok := v.(bothSizes); ok {
		return []ref.Val{b.Int, b.decoded}
	}
	return []ref.Val{v}
}

// toolCEL is a compiled rule expression.
type toolCEL struct {
	prg cel.Program
	// guards are the argument paths the expression tests with has(args.a.b).
	guards [][]string
	// fields are the names tested with has() on anything else, such as a
	// comprehension variable.
	fields []string
}

// checkGuards fails when has(args.a.b) would answer "absent" for an argument
// that is there, but behind a list or a JSON string: a rule guarded with
// has() would be skipped.
func (c *toolCEL) checkGuards(args map[string]interface{}) error {
	for _, path := range c.guards {
		if _, found := lookupPath(args, path); found {
			continue
		}
		if in := nestedIn(args, path); in.opaque || len(in.texts) > 0 {
			return fmt.Errorf("args.%s may be nested in a list or a JSON string", strings.Join(path, "."))
		}
	}
	if len(c.fields) > 0 {
		in := nestedIn(args, nil)
		for _, field := range c.fields {
			if in.opaque || slices.Contains(in.jsonTexts, field) {
				return fmt.Errorf("%s may be nested in a JSON string", field)
			}
		}
	}
	return nil
}

// hasGuards collects what the expression tests with has().
func hasGuards(a *cel.Ast) (guards [][]string, fields []string) {
	shadowed := false // a comprehension variable is named args or user
	ast.PreOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() == ast.ComprehensionKind {
			c := e.AsComprehension()
			for _, name := range []string{c.IterVar(), c.IterVar2(), c.AccuVar()} {
				shadowed = shadowed || name == "args" || name == "user"
			}
		}
	}))
	ast.PreOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() == ast.SelectKind && e.AsSelect().IsTestOnly() {
			path, isArg := argsPath(e)
			if isArg {
				guards = append(guards, path)
			}
			// The caller has no say in user, unlike comprehension variables.
			op := e.AsSelect().Operand()
			isUser := op.Kind() == ast.IdentKind && op.AsIdent() == "user"
			if shadowed || (!isArg && !isUser) {
				fields = append(fields, e.AsSelect().FieldName())
			}
		}
	}))
	return guards, fields
}

// argsPath returns the path of args.a.b or args.a['b'], false for anything else.
func argsPath(e ast.Expr) ([]string, bool) {
	switch e.Kind() {
	case ast.IdentKind:
		return nil, e.AsIdent() == "args"
	case ast.SelectKind:
		path, ok := argsPath(e.AsSelect().Operand())
		return append(path, e.AsSelect().FieldName()), ok
	case ast.CallKind:
		call := e.AsCall()
		if call.FunctionName() != operators.Index || len(call.Args()) != 2 || call.Args()[1].Kind() != ast.LiteralKind {
			return nil, false
		}
		key, isString := call.Args()[1].AsLiteral().Value().(string)
		path, ok := argsPath(call.Args()[0])
		return append(path, key), ok && isString
	}
	return nil, false
}

func isCELScalar(v ref.Val) bool {
	switch v.(type) {
	case traits.Lister, traits.Mapper:
		return false
	}
	return true
}

// celText is the text of a scalar.
func celText(v ref.Val) string { return argText(celScalar(v)) }

// celScalar is v.Value(), except for null, whose Value is a protobuf enum.
func celScalar(v ref.Val) interface{} {
	if v.Type() == types.NullType {
		return nil
	}
	return v.Value()
}

// celNested returns the values nested in v, within the limits of a walk.
func celNested(v ref.Val) nestedValues {
	budget := maxNestedValues
	native, ok := celNative(v, &budget)
	if !ok {
		return nestedValues{opaque: true}
	}
	return nestedIn(native, nil)
}

// celNative converts v to plain Go values, giving up when budget runs out.
func celNative(v ref.Val, budget *int) (interface{}, bool) {
	if *budget--; *budget < 0 {
		return nil, false
	}
	switch x := v.(type) {
	case traits.Mapper:
		out := map[string]interface{}{}
		for it := x.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			e, ok := celNative(x.Get(k), budget)
			if !ok {
				return nil, false
			}
			out[celText(k)] = e
		}
		return out, true
	case traits.Lister:
		out := []interface{}{}
		for it := x.Iterator(); it.HasNext() == types.True; {
			e, ok := celNative(it.Next(), budget)
			if !ok {
				return nil, false
			}
			out = append(out, e)
		}
		return out, true
	}
	return celScalar(v), true
}
