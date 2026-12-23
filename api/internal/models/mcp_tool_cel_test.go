package models

import "testing"

// A CEL rule must not be skipped, nor a negated one pass, because the caller
// wrapped the compared value in a list, an object or a JSON string.
func TestToolCELNestedValues(t *testing.T) {
	const (
		plain  = `{"env":"prod","f":{"env":"prod"}}`
		list   = `{"env":["prod"],"f":{"env":["dev","prod"]}}`
		object = `{"env":{"eq":"prod"},"f":[{"env":"prod"}]}`
		text   = `{"env":"[\"prod\"]","f":"{\"env\":\"prod\"}"}`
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
		for _, a := range []string{plain, list, object, text} {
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
		"args.tags == ['a', 'b']":                       true,
		"args.tags == ['a']":                            false,
		"args.tags != ['a']":                            true,
		"'a' in args.tags":                              true,
		"'c' in args.tags":                              false,
		"args.tags.all(x, x in ['a', 'b', 'c'])":        true,
		"args.tags.exists(x, x == 'b')":                 true,
		"args.env == 'prod'":                            false,
		"args.env != 'prod'":                            true,
		"args.q.contains('match') && args.q != 'other'": true,
		"args.q.startsWith('nope')":                     false,
		"size(args.tags) == 2 && args.n == 3":           true,
		"args.n in [1, 2, 3]":                           true,
		"'k' in args.m && args.m == {'k': 'v'}":         true,
		"type(args.tags) == list":                       true,
	} {
		if got, err := evalCEL(expr, req); err != nil || got != want {
			t.Errorf("%s = %v, %v; want %v", expr, got, err, want)
		}
	}
}
