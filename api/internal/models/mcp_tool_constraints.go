package models

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/cel-go/cel"
)

// Condition operators for argument-level tool rules.
const (
	ToolCondEquals     = "equals"
	ToolCondNotEquals  = "not_equals"
	ToolCondIn         = "in"
	ToolCondNotIn      = "not_in"
	ToolCondPrefix     = "prefix"
	ToolCondRegex      = "regex"
	ToolCondNotRegex   = "not_regex"
	ToolCondExists     = "exists"
	ToolCondNotExists  = "not_exists"
	maxToolConditions  = 20
	maxToolCondValue   = 1024
	maxToolCondValues  = 200
	maxToolParamDepth  = 8
	maxToolParamLen    = 256
	maxToolCELLen      = 4096
	maxToolMessageLen  = 512
	toolCELCostLimit   = 100_000
	toolCELEvalTimeout = 50 * time.Millisecond
)

// MCPToolCondition constrains one argument of a tool call. Param is a dot path
// into the call's arguments ("index", "filters.env").
type MCPToolCondition struct {
	Param  string   `json:"param"`
	Op     string   `json:"op"`
	Value  string   `json:"value,omitempty"`
	Values []string `json:"values,omitempty"`
}

// hasConstraints reports whether the rule looks at the call's arguments.
func (r *MCPToolRule) hasConstraints() bool {
	return len(r.Conditions) > 0 || strings.TrimSpace(r.CEL) != ""
}

func validateCondition(c MCPToolCondition) error {
	param := strings.TrimSpace(c.Param)
	if param == "" {
		return fmt.Errorf("param is required")
	}
	if len(param) > maxToolParamLen {
		return fmt.Errorf("param too long")
	}
	parts := strings.Split(param, ".")
	if len(parts) > maxToolParamDepth {
		return fmt.Errorf("param %q is nested deeper than %d levels", param, maxToolParamDepth)
	}
	for _, p := range parts {
		if p == "" {
			return fmt.Errorf("param %q has an empty path segment", param)
		}
	}
	if len(c.Value) > maxToolCondValue {
		return fmt.Errorf("value too long (max %d)", maxToolCondValue)
	}
	if len(c.Values) > maxToolCondValues {
		return fmt.Errorf("too many values (max %d)", maxToolCondValues)
	}
	for _, v := range c.Values {
		if len(v) > maxToolCondValue {
			return fmt.Errorf("value too long (max %d)", maxToolCondValue)
		}
	}
	switch c.Op {
	case ToolCondEquals, ToolCondNotEquals, ToolCondPrefix:
		if c.Value == "" && c.Op == ToolCondPrefix {
			return fmt.Errorf("op %q needs a value", c.Op)
		}
	case ToolCondRegex, ToolCondNotRegex:
		if c.Value == "" {
			return fmt.Errorf("op %q needs a value", c.Op)
		}
		if _, err := compiledRegex(c.Value); err != nil {
			return fmt.Errorf("invalid regex %q: %v", c.Value, err)
		}
	case ToolCondIn, ToolCondNotIn:
		if len(c.Values) == 0 {
			return fmt.Errorf("op %q needs values", c.Op)
		}
	case ToolCondExists, ToolCondNotExists:
	default:
		return fmt.Errorf("unknown op %q (one of equals, not_equals, in, not_in, prefix, regex, not_regex, exists, not_exists)", c.Op)
	}
	return nil
}

// lookupParam walks a dot path through the arguments.
func lookupParam(args map[string]interface{}, param string) (interface{}, bool) {
	return lookupPath(args, strings.Split(param, "."))
}

func lookupPath(args map[string]interface{}, path []string) (interface{}, bool) {
	var cur interface{} = args
	for _, part := range path {
		m, ok := cur.(map[string]interface{})
		if !ok {
			return nil, false
		}
		cur, ok = m[part]
		if !ok {
			return nil, false
		}
	}
	return cur, true
}

// argText is the text a condition compares: strings as-is, anything else as
// its JSON encoding (42, true, ["a"]).
func argText(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// nestedTexts collects every scalar the upstream could read at a dot path when
// the caller sends lists or objects where the policy expects a scalar: the
// leaves of the value itself, and values reached through lists on the way. A
// string holding a JSON list or object is walked too, because some upstreams
// (FastMCP among them) decode it before running the tool.
func nestedTexts(v interface{}, path []string) []string {
	var out []string
	var walk func(v interface{}, path []string, nested bool, decodes int)
	walk = func(v interface{}, path []string, nested bool, decodes int) {
		switch x := v.(type) {
		case []interface{}:
			for _, e := range x {
				walk(e, path, true, decodes)
			}
		case map[string]interface{}:
			if len(path) > 0 {
				if e, ok := x[path[0]]; ok {
					walk(e, path[1:], nested, decodes)
				}
				return
			}
			for _, e := range x {
				walk(e, nil, true, decodes)
			}
		default:
			if len(path) == 0 && nested {
				out = append(out, argText(v))
			}
			if s, ok := v.(string); ok && decodes > 0 {
				if decoded, ok := decodeJSONContainer(s); ok {
					walk(decoded, path, true, decodes-1)
				}
			}
		}
	}
	walk(v, path, false, maxNestedJSONDecodes)
	return out
}

// maxNestedJSONDecodes bounds how many levels of JSON-in-a-string are decoded.
const maxNestedJSONDecodes = 3

// decodeJSONContainer parses s when it is a JSON list or object.
func decodeJSONContainer(s string) (interface{}, bool) {
	s = strings.TrimSpace(s)
	if s == "" || (s[0] != '[' && s[0] != '{') {
		return nil, false
	}
	var v interface{}
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return nil, false
	}
	return v, true
}

// holds evaluates one condition for a rule with the given effect. A missing
// param makes positive operators false and negative ones (not_equals, not_in,
// not_regex, not_exists) true.
//
// A list or object is compared by its JSON text, but wrapping a value must not
// get a call past a rule, so its nested values count too, always against the
// caller: a deny rule matches if any of them does, and a negative operator in
// an allow rule holds only if it holds for all of them.
func (c MCPToolCondition) holds(args map[string]interface{}, effect string) bool {
	param := strings.TrimSpace(c.Param)
	v, found := lookupParam(args, param)
	nested := nestedTexts(args, strings.Split(param, "."))
	deny := effect == ToolRuleDeny
	switch c.Op {
	case ToolCondExists:
		return found || (deny && len(nested) > 0)
	case ToolCondNotExists:
		return !found && (deny || len(nested) == 0)
	}

	negative := c.Op == ToolCondNotEquals || c.Op == ToolCondNotIn || c.Op == ToolCondNotRegex
	direct := negative
	if found {
		direct = c.matches(argText(v))
	}
	switch {
	case deny:
		return direct || slices.ContainsFunc(nested, c.matches)
	case negative:
		return direct && !slices.ContainsFunc(nested, func(s string) bool { return !c.matches(s) })
	default:
		return direct
	}
}

// matches applies a comparison operator to one text.
func (c MCPToolCondition) matches(text string) bool {
	switch c.Op {
	case ToolCondEquals:
		return text == c.Value
	case ToolCondNotEquals:
		return text != c.Value
	case ToolCondPrefix:
		return strings.HasPrefix(text, c.Value)
	case ToolCondIn:
		return slices.Contains(c.Values, text)
	case ToolCondNotIn:
		return !slices.Contains(c.Values, text)
	case ToolCondRegex, ToolCondNotRegex:
		re, err := compiledRegex(c.Value)
		if err != nil {
			return false
		}
		return re.MatchString(text) == (c.Op == ToolCondRegex)
	}
	return false
}

// describe renders a condition for denial reasons.
func (c MCPToolCondition) describe() string {
	switch c.Op {
	case ToolCondIn, ToolCondNotIn:
		return fmt.Sprintf("%s %s [%s]", c.Param, c.Op, strings.Join(c.Values, ", "))
	case ToolCondExists, ToolCondNotExists:
		return fmt.Sprintf("%s %s", c.Param, c.Op)
	}
	return fmt.Sprintf("%s %s %q", c.Param, c.Op, c.Value)
}

// constraintsHold evaluates every condition and the CEL expression. failed
// names the first check that did not hold. evalErr is set when the CEL
// expression could not be evaluated (missing key, cost limit, timeout, non-bool
// result): callers must then deny, whatever the rule's effect, so a broken or
// unguarded expression never fails open.
func (r *MCPToolRule) constraintsHold(req ToolRequest) (holds bool, failed string, evalErr error) {
	for _, c := range r.Conditions {
		if !c.holds(req.Args, r.Effect) {
			return false, c.describe(), nil
		}
	}
	if expr := strings.TrimSpace(r.CEL); expr != "" {
		ok, err := evalCEL(expr, req)
		if err != nil {
			return false, "cel expression", err
		}
		if !ok {
			return false, "cel expression", nil
		}
	}
	return true, "", nil
}

// ---- compiled caches ------------------------------------------------------
//
// Regexes and CEL programs are compiled once per distinct expression and
// reused by every evaluation of every policy that carries them. The caches are
// bounded: admins write a handful of expressions, so hitting the cap means
// churn, and starting over is cheap.

const maxCompiledEntries = 2048

type compiledCache[T any] struct {
	mu sync.RWMutex
	m  map[string]T
}

func (c *compiledCache[T]) get(key string, build func() (T, error)) (T, error) {
	c.mu.RLock()
	v, ok := c.m[key]
	c.mu.RUnlock()
	if ok {
		return v, nil
	}
	v, err := build()
	if err != nil {
		return v, err
	}
	c.mu.Lock()
	if c.m == nil || len(c.m) >= maxCompiledEntries {
		c.m = make(map[string]T)
	}
	c.m[key] = v
	c.mu.Unlock()
	return v, nil
}

var (
	regexCache compiledCache[*regexp.Regexp]
	celCache   compiledCache[*toolCEL]
	celEnvOnce sync.Once
	celEnv     *cel.Env
	celEnvErr  error
)

func compiledRegex(expr string) (*regexp.Regexp, error) {
	return regexCache.get(expr, func() (*regexp.Regexp, error) { return regexp.Compile(expr) })
}

// toolCELEnv declares what a rule expression can see: args (the call's
// arguments), tool, server, and user {email, groups}.
func toolCELEnv() (*cel.Env, error) {
	celEnvOnce.Do(func() {
		celEnv, celEnvErr = cel.NewEnv(
			cel.Variable("args", cel.MapType(cel.StringType, cel.DynType)),
			cel.Variable("tool", cel.StringType),
			cel.Variable("server", cel.StringType),
			cel.Variable("user", cel.MapType(cel.StringType, cel.DynType)),
		)
	})
	return celEnv, celEnvErr
}

// CompileToolCEL type-checks a rule expression; it must yield a bool.
func CompileToolCEL(expr string) (*toolCEL, error) {
	return celCache.get(expr, func() (*toolCEL, error) {
		env, err := toolCELEnv()
		if err != nil {
			return nil, err
		}
		ast, iss := env.Compile(expr)
		if iss != nil && iss.Err() != nil {
			return nil, iss.Err()
		}
		if ast.OutputType() != cel.BoolType {
			return nil, fmt.Errorf("expression must evaluate to a bool, got %s", ast.OutputType())
		}
		prg, err := env.Program(ast,
			cel.CostLimit(toolCELCostLimit),
			cel.InterruptCheckFrequency(100),
			cel.CustomDecoratorV2(strictCELCall),
		)
		if err != nil {
			return nil, err
		}
		return &toolCEL{prg: prg, guards: hasGuards(ast)}, nil
	})
}

// evalCEL runs a rule expression. Any error (compile, cost, timeout, a missing
// key in args, a non-bool result) is returned so the caller can fail closed.
func evalCEL(expr string, req ToolRequest) (bool, error) {
	compiled, err := CompileToolCEL(expr)
	if err != nil {
		return false, err
	}
	args := req.Args
	if args == nil {
		args = map[string]interface{}{}
	}
	if err := compiled.checkGuards(args); err != nil {
		return false, err
	}
	groups := req.Groups
	if groups == nil {
		groups = []string{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), toolCELEvalTimeout)
	defer cancel()
	out, _, err := compiled.prg.ContextEval(ctx, map[string]interface{}{
		"args":   args,
		"tool":   req.Tool,
		"server": req.Server,
		"user":   map[string]interface{}{"email": req.Email, "groups": groups},
	})
	if err != nil {
		return false, err
	}
	b, ok := out.Value().(bool)
	if !ok {
		return false, fmt.Errorf("cel expression returned %T, want bool", out.Value())
	}
	return b, nil
}
