package models

import (
	"fmt"
	"slices"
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
// evaluation error denies the call, whatever the rule's effect.
func strictCELCall(i interpreter.InterpretableV2) (interpreter.InterpretableV2, error) {
	call, ok := i.(interpreter.InterpretableCall)
	if !ok {
		return i, nil
	}
	var impl func(l, r ref.Val) ref.Val
	switch call.Function() {
	case operators.Equals:
		impl = strictEqual
	case operators.NotEquals:
		impl = func(l, r ref.Val) ref.Val {
			eq := strictEqual(l, r)
			if b, ok := eq.(types.Bool); ok {
				return !b
			}
			return eq
		}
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
	return types.NewErr("the compared value is nested in a list, an object or a JSON string")
}

func strictEqual(l, r ref.Val) ref.Val {
	eq := types.Equal(l, r)
	if eq != types.False {
		return eq
	}
	nl, nr := celNested(l), celNested(r)
	// Two lists or objects are compared as such.
	if (isCELScalar(r) && len(nr) == 0 && slices.Contains(nl, celText(r))) ||
		(isCELScalar(l) && len(nl) == 0 && slices.Contains(nr, celText(l))) {
		return errNestedValue()
	}
	return eq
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
	nested := celNested(elem)
	it := container.(traits.Iterable).Iterator() // list elements or map keys
	for it.HasNext() == types.True {
		candidate := it.Next()
		if isCELScalar(candidate) && slices.Contains(nested, celText(candidate)) {
			return errNestedValue()
		}
		if isCELScalar(elem) && len(nested) == 0 && slices.Contains(celNested(candidate), celText(elem)) {
			return errNestedValue()
		}
	}
	return in
}

// strictText wraps a string predicate. Lists and objects already fail with "no
// such overload"; this covers a list or object inside a JSON string.
func strictText(match func(l, r ref.Val) ref.Val) func(l, r ref.Val) ref.Val {
	return func(l, r ref.Val) ref.Val {
		out := match(l, r)
		if out != types.False {
			return out
		}
		for _, text := range celNested(l) {
			if match(types.String(text), r) == types.True {
				return errNestedValue()
			}
		}
		return out
	}
}

// toolCEL is a compiled rule expression.
type toolCEL struct {
	prg cel.Program
	// guards are the argument paths the expression tests with has(args.a.b).
	guards [][]string
}

// checkGuards fails when has(args.a.b) would answer "absent" for an argument
// that is there, but behind a list or a JSON string: a rule guarded with
// has() would be skipped.
func (c *toolCEL) checkGuards(args map[string]interface{}) error {
	for _, path := range c.guards {
		if _, found := lookupPath(args, path); !found && len(nestedTexts(args, path)) > 0 {
			return fmt.Errorf("args.%s is nested in a list or a JSON string", strings.Join(path, "."))
		}
	}
	return nil
}

// hasGuards collects the args paths tested with has().
func hasGuards(a *cel.Ast) [][]string {
	var guards [][]string
	ast.PreOrderVisit(a.NativeRep().Expr(), ast.NewExprVisitor(func(e ast.Expr) {
		if e.Kind() == ast.SelectKind && e.AsSelect().IsTestOnly() {
			if path, ok := argsPath(e); ok && len(path) > 0 {
				guards = append(guards, path)
			}
		}
	}))
	return guards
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

func celText(v ref.Val) string { return argText(celNative(v)) }

// celNested returns the scalars nested in v; none for a plain scalar.
func celNested(v ref.Val) []string { return nestedTexts(celNative(v), nil) }

func celNative(v ref.Val) interface{} {
	switch x := v.(type) {
	case traits.Mapper:
		out := map[string]interface{}{}
		for it := x.Iterator(); it.HasNext() == types.True; {
			k := it.Next()
			out[argText(k.Value())] = celNative(x.Get(k))
		}
		return out
	case traits.Lister:
		out := []interface{}{}
		for it := x.Iterator(); it.HasNext() == types.True; {
			out = append(out, celNative(it.Next()))
		}
		return out
	}
	return v.Value()
}
