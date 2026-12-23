package models

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// A CEL rule must not be skipped, nor a negated one pass, because the caller
// wrapped the compared value in a list, an object or a JSON string.
func TestToolCELNestedValues(t *testing.T) {
	const (
		plain  = `{"env":"prod","f":{"env":"prod"}}`
		list   = `{"env":["prod"],"f":{"env":["dev","prod"]}}`
		object = `{"env":{"eq":"prod"},"f":[{"env":"prod"}]}`
		// Valid JSON for Python and JavaScript, not for encoding/json.
		lenient = `{"env":"[\"prod\",1e999,NaN,-Infinity]","f":"{\"env\":\"prod\",\"x\":1e999}"}`
		escaped = `{"env":"[\"\\u0070rod\"]","f":"{\"\\u0065nv\":\"prod\"}"}`
		text    = `{"env":"[\"prod\"]","f":"{\"env\":\"prod\"}"}`
	)
	for _, expr := range []string{
		"args.env == 'prod'",
		"'prod' == args.env",
		"args.env in ['prod', 'pre']",
		"args.env in {'prod': true}",
		"args.env.startsWith('pro')",
		"args.env.endsWith('rod')",
		"args.env.contains('prod')",
		"args.env.matches('^prod$')",
		"args.f.env == 'prod'",
		"has(args.f.env) && args.f.env == 'prod'",
		"has(args['f'].env) && args.f.env == 'prod'",
		"tool == 'search' && args.env == 'prod'",
	} {
		for _, a := range []string{plain, list, object, text, lenient, escaped} {
			req := ToolRequest{Tool: "search", Args: args(t, a)}
			deny := &MCPToolPolicy{Rules: []MCPToolRule{{Pattern: "*", Effect: ToolRuleDeny, CEL: expr}}}
			if err := deny.Validate(); err != nil {
				t.Fatal(err)
			}
			if deny.Decide(req).Allowed {
				t.Errorf("deny when %s let %s through", expr, a)
			}
			allow := &MCPToolPolicy{Rules: []MCPToolRule{{Pattern: "*", Effect: ToolRuleAllow, CEL: "!(" + expr + ")"}}}
			if allow.Decide(req).Allowed {
				t.Errorf("allow only if !(%s) let %s through", expr, a)
			}
		}
	}

	// Lists, objects and JSON strings that do not hide the value still work.
	req := ToolRequest{Args: args(t, `{"tags":["a","b"],"env":["dev"],"q":"{\"match\":\"x\"}","n":3,"m":{"k":"v"}}`)}
	for expr, want := range map[string]bool{
		"args.tags == ['a', 'b']":                   true,
		"args.tags == ['a']":                        false,
		"args.tags != ['a']":                        true,
		"'a' in args.tags":                          true,
		"'c' in args.tags":                          false,
		"args.tags.all(x, x in ['a', 'b', 'c'])":    true,
		"args.tags.exists(x, x == 'b')":             true,
		"args.env == 'prod'":                        false,
		"args.env != 'prod'":                        true,
		"args.q.contains('x') && args.q != 'other'": true,
		"args.q.startsWith('nope')":                 false,
		"size(args.tags) == 2 && args.n == 3":       true,
		"args.n in [1, 2, 3]":                       true,
		"'k' in args.m && args.m == {'k': 'v'}":     true,
		"type(args.tags) == list":                   true,
	} {
		if got, err := evalCEL(expr, req); err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", expr, got, err, want)
		}
	}
}

func TestToolCELHiddenShapes(t *testing.T) {
	deep := strings.Repeat("[", 20000) + strings.Repeat("]", 20000)
	for _, tc := range []struct {
		expr string
		args map[string]interface{}
	}{
		{"args.q.contains('script')", map[string]interface{}{"q": `{"\u0073cript":{}}`}},
		{"args.q.matches('^script$')", map[string]interface{}{"q": `{"\u0073cript":{}}`}},
		{"args.force == true", map[string]interface{}{"force": "True"}},
		{"args.n == 5", map[string]interface{}{"n": "5.0"}},
		{"args.n in [5]", map[string]interface{}{"n": "5"}},
		{"args.ids == []", map[string]interface{}{"ids": "[]"}},
		{"args.ns == null", map[string]interface{}{"ns": "null"}},
		{"args.f in [{'a': 1}]", map[string]interface{}{"f": `{"a":1}`}},
		{"args.n in ['5']", map[string]interface{}{"n": 5.0}},
		{"args.items.exists(args, has(args.env) && args.env == 'prod')", map[string]interface{}{"items": []interface{}{`{"env":"prod"}`}}},
		{"args.items.exists(user, has(user.email) && user.email == 'a')", map[string]interface{}{"items": []interface{}{`{"email":"a"}`}}},
		{"args.ns == null", map[string]interface{}{"ns": []interface{}{nil}}},
		{"'env' in args.f", map[string]interface{}{"f": []interface{}{`{"env":"prod"}`}}},
		{"'env' in args.f", map[string]interface{}{"f": []interface{}{[]interface{}{map[string]interface{}{"env": "prod"}}}}},
		{"args.envs == ['prod']", map[string]interface{}{"envs": `["prod"]`}},
		{"'env' in args.f && args.f.env == 'prod'", map[string]interface{}{"f": []interface{}{map[string]interface{}{"env": "prod"}}}},
		{"args.items.exists(i, has(i.env) && i.env == 'prod')", map[string]interface{}{"items": []interface{}{`{"env":"prod"}`}}},
		{"args.env == 'prod'", map[string]interface{}{"env": `["prod",` + deep + `]`}},
		{"has(args.f.env) && args.f.env == 'prod'", map[string]interface{}{"f": `{"env":"prod","x":` + deep + `}`}},
	} {
		p := &MCPToolPolicy{Rules: []MCPToolRule{{Pattern: "*", Effect: ToolRuleDeny, CEL: tc.expr}}}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		if p.Decide(ToolRequest{Tool: "x", Args: tc.args}).Allowed {
			t.Errorf("deny when %s was skipped", tc.expr)
		}
	}
}

// Looking for nested values must not defeat the evaluation timeout.
func TestToolCELNestedValuesAreBounded(t *testing.T) {
	big := "[" + strings.Repeat("1,", 490_000) + "1]"
	list := make([]interface{}, 200_000)
	for i := range list {
		list[i] = "v"
	}
	object, keys := map[string]interface{}{}, map[string]interface{}{}
	for i := 0; i < 70_000; i++ {
		object[fmt.Sprintf("[%d]", i)] = 1.0
		if i < 4900 {
			keys[fmt.Sprintf("[%d]", i)] = 1.0
		}
	}
	groups := make([]string, 200)
	for i := range groups {
		groups[i] = "g"
	}
	for _, expr := range []string{
		"args.s == 'x'",
		"user.groups.exists(g, args.s.startsWith('logs-' + g))",
		"args.l.exists(x, args.s == x)",
		"args.l.exists(x, args.l == x)",
		"args.l.exists(x, x in ['a', 'b'])",
		"user.groups.exists(g, g in args.m)",
		"user.groups.exists(g, g in args.k)",
	} {
		start := time.Now()
		_, err := evalCEL(expr, ToolRequest{Args: map[string]interface{}{"s": big, "l": list, "m": object, "k": keys}, Groups: groups})
		if d := time.Since(start); d > time.Second {
			t.Errorf("%s took %v (%v)", expr, d, err)
		} else {
			t.Logf("%s took %v (%v)", expr, d, err)
		}
	}
}

func TestToolCELOrdinaryCalls(t *testing.T) {
	req := ToolRequest{Email: "ana@example.com", Args: map[string]interface{}{
		"offset": 0.0, "query": `{"email":"x","env":"y"}`, "tags": []interface{}{"a"},
	}}
	for _, expr := range []string{
		"args.offset != null",
		"has(user.email) && user.email != ''",
		"!('b' in args.tags)",
	} {
		if got, err := evalCEL(expr, req); err != nil || !got {
			t.Errorf("%s = %v, %v; want true", expr, got, err)
		}
	}
}

// Every rule inspects the arguments again, so one inspection must stay cheap
// whatever the caller sends. Just below the limits is the most expensive case:
// larger arguments are not decoded.
func TestToolPolicyInspectionIsBounded(t *testing.T) {
	big := "[" + strings.Repeat(`"0123456789",`, 4900) + "1]"
	if len(big) >= maxNestedJSONBytes || nestedIn(big, nil).opaque {
		t.Fatal("the argument must be inspected in full")
	}
	for name, rule := range map[string]MCPToolRule{
		"condition": {Pattern: "*", Effect: ToolRuleDeny, Conditions: []MCPToolCondition{{Param: "f", Op: ToolCondEquals, Value: "x"}}},
		"guard":     {Pattern: "*", Effect: ToolRuleDeny, CEL: "has(args.f.x) && args.f.x == 1"},
	} {
		p := &MCPToolPolicy{}
		for i := 0; i < 50; i++ {
			p.Rules = append(p.Rules, rule)
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		p.Decide(ToolRequest{Tool: "x", Args: map[string]interface{}{"f": big}})
		d := time.Since(start)
		t.Logf("%s: 50 rules took %v", name, d)
		if d > 2*time.Second {
			t.Errorf("%s: 50 rules took %v", name, d)
		}
	}
}

// Regression: an unanchored match on the JSON text of a list let its other
// values through.
func TestToolPolicyAllowNeedsEveryNestedValue(t *testing.T) {
	cond := func(op, value string) MCPToolRule {
		return MCPToolRule{Conditions: []MCPToolCondition{{Param: "index", Op: op, Value: value}}}
	}
	list := func(v ...interface{}) interface{} { return v }
	for name, tc := range map[string]struct {
		rule  MCPToolRule
		index interface{}
		want  bool
	}{
		"regex, string":          {cond(ToolCondRegex, "team-x"), "logs-team-x-a", true},
		"regex, list":            {cond(ToolCondRegex, "team-x"), list("logs-team-x", "logs-billing"), false},
		"regex, all match":       {cond(ToolCondRegex, "team-x"), list("logs-team-x", "logs-team-x-a"), true},
		"regex, object":          {cond(ToolCondRegex, "team-x"), map[string]interface{}{"a": "team-x", "b": "billing"}, false},
		"regex, JSON string":     {cond(ToolCondRegex, "team-x"), `["team-x","billing"]`, false},
		"equals, exact JSON":     {cond(ToolCondEquals, `["a"]`), `["a"]`, true},
		"contains, JSON string":  {MCPToolRule{CEL: "args.index.contains('team-x')"}, `["team-x","billing"]`, false},
		"matches, JSON string":   {MCPToolRule{CEL: "args.index.matches('team-x')"}, `["team-x","billing"]`, false},
		"startsWith, JSON":       {MCPToolRule{CEL: "args.index.startsWith('[')"}, `["billing"]`, false},
		"contains, plain string": {MCPToolRule{CEL: "args.index.contains('team-x')"}, "logs-team-x", true},
	} {
		tc.rule.Pattern, tc.rule.Effect = "*", ToolRuleAllow
		p := &MCPToolPolicy{Rules: []MCPToolRule{tc.rule}}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		if got := p.Decide(ToolRequest{Tool: "x", Args: map[string]interface{}{"index": tc.index}}).Allowed; got != tc.want {
			t.Errorf("%s: allowed = %v, want %v", name, got, tc.want)
		}
	}
}

// size() counts the characters of a JSON string, not the elements an upstream
// that decodes it would see.
func TestToolCELSizeOfJSONText(t *testing.T) {
	long := `"[` + strings.TrimSuffix(strings.Repeat("1,", 20), ",") + `]"`
	for _, tc := range []struct {
		expr, x string
		want    bool
		denied  bool // evaluation error
	}{
		// The two sizes disagree.
		{expr: "size(args.x) == 0", x: `"[]"`, denied: true},
		{expr: "args.x.size() == 0", x: `" [ ] "`, denied: true},
		{expr: "0 == size(args.x)", x: `"{}"`, denied: true},
		{expr: "size(args.x) != 2", x: `"[\"a\",\"b\"]"`, denied: true},
		{expr: "size(args.x) < 1", x: `"[]"`, denied: true},
		{expr: "size(args.x) <= 1", x: `"[1]"`, denied: true},
		{expr: "size(args.x) > 1", x: `"[1]"`, denied: true},
		{expr: "1 >= size(args.x)", x: `"[NaN]"`, denied: true},
		{expr: "size(args.x) + 1 == 1", x: `"[]"`, denied: true},
		{expr: "size(args.x) in [0]", x: `"[]"`, denied: true},
		{expr: "size(args.x) < 500", x: `"[` + strings.Repeat("1,", maxNestedJSONBytes) + `1]"`, denied: true},
		// They agree, or there is only one.
		{expr: "size(args.x) < 500", x: `"{\"match\":\"x\"}"`, want: true},
		{expr: "size(args.x) > 10", x: long, want: true},
		{expr: "size(args.x) == size(args.x)", x: `[]`, want: true},
		{expr: "size(args.x) == 0", x: `[]`, want: true},
		{expr: "size(args.x) == 0", x: `""`, want: true},
		{expr: "size(args.x) == 9", x: `"[note] hi"`, want: true},
		{expr: "size(args.x) + 1 == 3", x: `["a","b"]`, want: true},
		{expr: "size(args.x) >= 2 && size(args.x) <= 2 && size(args.x) != 3", x: `{"a":1,"b":2}`, want: true},
		{expr: "size(args.x) != 5", x: `"[1]"`, want: true},
		{expr: "size(args.x) == size(args.x) + 0", x: `[1]`, want: true},
		// Macros do not iterate over strings.
		{expr: "args.x.exists(n, n == 1)", x: `"[1]"`, denied: true},
		{expr: "args.x.all(n, n != 1)", x: `"[1]"`, denied: true},
		{expr: "size(args.x.filter(n, n == 1)) > 0", x: `"[1]"`, denied: true},
	} {
		got, err := evalCEL(tc.expr, ToolRequest{Args: args(t, `{"x":`+tc.x+`}`)})
		x := tc.x
		if len(x) > 40 {
			x = x[:40] + "..."
		}
		if (err != nil) != tc.denied || got != tc.want {
			t.Errorf("%s with %s = %v, %v; want %v, error %v", tc.expr, x, got, err, tc.want, tc.denied)
		}
	}
}
