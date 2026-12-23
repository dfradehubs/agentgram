package models

import (
	"encoding/json"
	"strings"
	"testing"
)

func args(t *testing.T, s string) map[string]interface{} {
	t.Helper()
	var m map[string]interface{}
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("args %s: %v", s, err)
	}
	return m
}

// Every operator, with present, missing, nested and non-string values.
func TestToolConditionOperators(t *testing.T) {
	a := args(t, `{"index":"logs-team-x-app","limit":42,"strict":true,"filters":{"env":"stg","tags":["a"]}}`)
	tests := []struct {
		name string
		c    MCPToolCondition
		want bool
	}{
		{"equals", MCPToolCondition{Param: "index", Op: ToolCondEquals, Value: "logs-team-x-app"}, true},
		{"equals mismatch", MCPToolCondition{Param: "index", Op: ToolCondEquals, Value: "logs"}, false},
		{"equals number as JSON text", MCPToolCondition{Param: "limit", Op: ToolCondEquals, Value: "42"}, true},
		{"equals bool as JSON text", MCPToolCondition{Param: "strict", Op: ToolCondEquals, Value: "true"}, true},
		{"equals array as JSON text", MCPToolCondition{Param: "filters.tags", Op: ToolCondEquals, Value: `["a"]`}, true},
		{"not_equals", MCPToolCondition{Param: "index", Op: ToolCondNotEquals, Value: "other"}, true},
		{"in", MCPToolCondition{Param: "filters.env", Op: ToolCondIn, Values: []string{"dev", "stg"}}, true},
		{"in mismatch", MCPToolCondition{Param: "filters.env", Op: ToolCondIn, Values: []string{"prod"}}, false},
		{"not_in", MCPToolCondition{Param: "filters.env", Op: ToolCondNotIn, Values: []string{"prod"}}, true},
		{"prefix", MCPToolCondition{Param: "index", Op: ToolCondPrefix, Value: "logs-team-x"}, true},
		{"prefix mismatch", MCPToolCondition{Param: "index", Op: ToolCondPrefix, Value: "metrics"}, false},
		{"regex", MCPToolCondition{Param: "index", Op: ToolCondRegex, Value: `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`}, true},
		{"regex is not implicitly anchored", MCPToolCondition{Param: "index", Op: ToolCondRegex, Value: `team-x`}, true},
		{"regex on number", MCPToolCondition{Param: "limit", Op: ToolCondRegex, Value: `^\d+$`}, true},
		{"not_regex", MCPToolCondition{Param: "index", Op: ToolCondNotRegex, Value: `^prod-`}, true},
		{"exists", MCPToolCondition{Param: "filters.env", Op: ToolCondExists}, true},
		{"not_exists", MCPToolCondition{Param: "filters.region", Op: ToolCondNotExists}, true},

		// A missing param: positive ops are false, negative ones true.
		{"missing equals", MCPToolCondition{Param: "missing", Op: ToolCondEquals, Value: ""}, false},
		{"missing in", MCPToolCondition{Param: "missing", Op: ToolCondIn, Values: []string{"x"}}, false},
		{"missing prefix", MCPToolCondition{Param: "missing", Op: ToolCondPrefix, Value: "x"}, false},
		{"missing regex", MCPToolCondition{Param: "missing", Op: ToolCondRegex, Value: ".*"}, false},
		{"missing exists", MCPToolCondition{Param: "missing", Op: ToolCondExists}, false},
		{"missing not_equals", MCPToolCondition{Param: "missing", Op: ToolCondNotEquals, Value: "x"}, true},
		{"missing not_in", MCPToolCondition{Param: "missing", Op: ToolCondNotIn, Values: []string{"x"}}, true},
		{"missing not_regex", MCPToolCondition{Param: "missing", Op: ToolCondNotRegex, Value: "x"}, true},
		{"missing not_exists", MCPToolCondition{Param: "missing", Op: ToolCondNotExists}, true},
		// A path through a non-object is missing.
		{"path through a string", MCPToolCondition{Param: "index.sub", Op: ToolCondExists}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if err := validateCondition(tc.c); err != nil {
				t.Fatalf("validate: %v", err)
			}
			if got := tc.c.holds(a, ToolRuleAllow); got != tc.want {
				t.Fatalf("holds = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestToolPolicyValidateConstraints(t *testing.T) {
	bad := map[string]MCPToolRule{
		"unknown op":      {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a", Op: "like", Value: "b"}}},
		"no param":        {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Op: ToolCondExists}}},
		"empty segment":   {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a..b", Op: ToolCondExists}}},
		"too deep":        {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a.b.c.d.e.f.g.h.i", Op: ToolCondExists}}},
		"bad regex":       {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a", Op: ToolCondRegex, Value: "("}}},
		"regex no value":  {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a", Op: ToolCondRegex}}},
		"in without list": {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a", Op: ToolCondIn}}},
		"cel syntax":      {Pattern: "x", Effect: "allow", CEL: "args.index ==="},
		"cel not bool":    {Pattern: "x", Effect: "allow", CEL: "'a' + 'b'"},
		"cel unknown var": {Pattern: "x", Effect: "allow", CEL: "request.index == 'a'"},
		"cel too long":    {Pattern: "x", Effect: "allow", CEL: "true && " + strings.Repeat("true && ", 600) + "true"},
		"long message":    {Pattern: "x", Effect: "allow", Message: strings.Repeat("m", 600)},
		"value too long":  {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a", Op: ToolCondEquals, Value: strings.Repeat("v", 2000)}}},
		"too many conds":  {Pattern: "x", Effect: "allow", Conditions: make([]MCPToolCondition, 21)},
		"prefix no value": {Pattern: "x", Effect: "allow", Conditions: []MCPToolCondition{{Param: "a", Op: ToolCondPrefix}}},
	}
	for name, rule := range bad {
		t.Run(name, func(t *testing.T) {
			p := &MCPToolPolicy{Rules: []MCPToolRule{rule}}
			if err := p.Validate(); err == nil {
				t.Fatal("expected a validation error")
			}
		})
	}

	ok := &MCPToolPolicy{Rules: []MCPToolRule{{
		Pattern: "search_logs", Effect: "allow", Groups: []string{"team-x"},
		Conditions: []MCPToolCondition{{Param: "index", Op: ToolCondRegex, Value: `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`}},
		CEL:        "'team-x' in user.groups && size(args.query) < 500",
		Message:    "team-x may only search logs-team-x-* indices",
	}}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
}

func TestToolCELVariables(t *testing.T) {
	req := ToolRequest{
		Tool: "search_logs", Server: "logs", Email: "ana@example.com", Groups: []string{"team-x"},
		Args: args(t, `{"index":"logs-team-x-app","limit":10,"filters":{"env":"stg"}}`),
	}
	tests := map[string]bool{
		"args.index.startsWith('logs-team-x')":      true,
		"args.limit <= 100":                         true,
		"args.filters.env in ['dev', 'stg']":        true,
		"tool == 'search_logs' && server == 'logs'": true,
		"user.email.endsWith('@example.com')":       true,
		"'team-x' in user.groups":                   true,
		"'admins' in user.groups":                   false,
		"args.index.matches('^logs-team-y')":        false,
		"has(args.region) && args.region == 'eu'":   false,
		"!has(args.region)":                         true,
	}
	// Evaluation errors (a missing key, a type error) are reported, so the
	// policy can fail closed.
	for _, expr := range []string{"args.region == 'eu'", "args.index > 3"} {
		if _, err := evalCEL(expr, req); err == nil {
			t.Fatalf("%s: want an evaluation error", expr)
		}
	}
	for expr, want := range tests {
		t.Run(expr, func(t *testing.T) {
			if _, err := CompileToolCEL(expr); err != nil {
				t.Fatalf("compile: %v", err)
			}
			got, err := evalCEL(expr, req)
			if err != nil {
				t.Fatalf("eval: %v", err)
			}
			if got != want {
				t.Fatalf("eval = %v, want %v", got, want)
			}
		})
	}
}

func TestToolCELCostLimit(t *testing.T) {
	// A comprehension over a large list exceeds the cost limit: false, not a hang.
	expr := "args.items.all(i, args.items.all(j, args.items.all(k, i + j + k >= 0)))"
	items := make([]interface{}, 200)
	for i := range items {
		items[i] = float64(i)
	}
	ok, err := evalCEL(expr, ToolRequest{Args: map[string]interface{}{"items": items}})
	if ok || err == nil {
		t.Fatal("an over-budget expression must fail with an error, not a hang")
	}
}

// The semantics table of the contract.
func TestToolPolicyConstraintSemantics(t *testing.T) {
	onlyTeamIndex := MCPToolRule{
		Pattern: "search_logs", Effect: ToolRuleAllow, Groups: []string{"team-x"},
		Conditions: []MCPToolCondition{{Param: "index", Op: ToolCondRegex, Value: `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`}},
		Message:    "team-x may only search logs-team-x-* indices",
	}
	noProdDeletes := MCPToolRule{
		Pattern: "delete_*", Effect: ToolRuleDeny,
		CEL: "args.namespace.startsWith('prod')",
	}
	policy := &MCPToolPolicy{Rules: []MCPToolRule{onlyTeamIndex, noProdDeletes}}
	if err := policy.Validate(); err != nil {
		t.Fatal(err)
	}

	type call struct {
		tool, args string
		groups     []string
	}
	tests := []struct {
		name    string
		call    call
		allowed bool
		rule    int
		message string
	}{
		{"allow+constraints, holds", call{"search_logs", `{"index":"logs-team-x-api"}`, []string{"team-x"}}, true, 1, ""},
		{"allow+constraints, fails: denied with message", call{"search_logs", `{"index":"logs-billing"}`, []string{"team-x"}}, false, 1, onlyTeamIndex.Message},
		{"allow+constraints, missing param: denied", call{"search_logs", `{}`, []string{"team-x"}}, false, 1, onlyTeamIndex.Message},
		{"rule for another group does not apply", call{"search_logs", `{"index":"logs-billing"}`, []string{"team-y"}}, true, 0, ""},
		{"deny+constraints, holds: denied", call{"delete_pod", `{"namespace":"prod-eu"}`, nil}, false, 2, ""},
		{"deny+constraints, fails: skipped", call{"delete_pod", `{"namespace":"dev"}`, nil}, true, 0, ""},
		{"deny+cel eval error: fails closed", call{"delete_pod", `{}`, nil}, false, 2, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := policy.Decide(ToolRequest{Tool: tc.call.tool, Email: "u@example.com", Groups: tc.call.groups, Args: args(t, tc.call.args)})
			if d.Allowed != tc.allowed || d.Rule != tc.rule || d.Message != tc.message {
				t.Fatalf("decision = %+v, want allowed=%v rule=%d message=%q", d, tc.allowed, tc.rule, tc.message)
			}
			if !d.Allowed && d.CallerReason() == "" {
				t.Fatal("a denial must carry a reason for the caller")
			}
		})
	}
}

// Without arguments (tools/list) constraints never hide a tool.
func TestToolPolicyListIgnoresConstraints(t *testing.T) {
	policy := &MCPToolPolicy{Rules: []MCPToolRule{
		{Pattern: "search_logs", Effect: ToolRuleAllow, Conditions: []MCPToolCondition{{Param: "index", Op: ToolCondEquals, Value: "x"}}},
		{Pattern: "search_logs", Effect: ToolRuleDeny},
		{Pattern: "delete_*", Effect: ToolRuleDeny, CEL: "true"},
	}}
	if !policy.Evaluate("search_logs", nil, "u@example.com", nil).Allowed {
		t.Fatal("allow+constraints must keep the tool visible (and stop before the deny)")
	}
	if !policy.Evaluate("delete_pod", nil, "u@example.com", nil).Allowed {
		t.Fatal("deny+constraints must not hide the tool from tools/list")
	}
	// At call time the same constraints apply.
	if policy.Decide(ToolRequest{Tool: "delete_pod", Args: map[string]interface{}{}}).Allowed {
		t.Fatal("deny with cel=true must deny the call")
	}
}

// Read-only still applies after an allow rule with constraints.
func TestToolPolicyReadOnlyAfterConstraints(t *testing.T) {
	ro := true
	policy := &MCPToolPolicy{
		Rules:          []MCPToolRule{{Pattern: "*", Effect: ToolRuleAllow, Conditions: []MCPToolCondition{{Param: "ns", Op: ToolCondEquals, Value: "dev"}}}},
		ReadOnlyGroups: []string{"viewers"},
	}
	if policy.Decide(ToolRequest{Tool: "delete_pod", Groups: []string{"viewers"}, Args: map[string]interface{}{"ns": "dev"}}).Allowed {
		t.Fatal("read-only caller must not call a destructive tool even when a rule allows it")
	}
	if !policy.Decide(ToolRequest{Tool: "get_pod", Groups: []string{"viewers"}, UpstreamReadOnly: &ro, Args: map[string]interface{}{"ns": "dev"}}).Allowed {
		t.Fatal("read-only caller may call a read-only tool that meets the constraints")
	}
}

func TestToolPolicyJSONShape(t *testing.T) {
	in := `{"rules":[{"pattern":"search_logs","effect":"allow","groups":["team-x"],
		"conditions":[{"param":"index","op":"regex","value":"^logs-team-x(-[A-Za-z0-9_.*-]+)?$"},{"param":"filters.env","op":"in","values":["stg","dev"]}],
		"cel":"size(args.query) < 500","message":"team-x may only search logs-team-x-* indices"}]}`
	var p MCPToolPolicy
	if err := json.Unmarshal([]byte(in), &p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	r := p.Rules[0]
	if len(r.Conditions) != 2 || r.Conditions[1].Values[1] != "dev" || r.CEL == "" || r.Message == "" {
		t.Fatalf("decoded rule = %+v", r)
	}
}

// The documented "own indices only" regex must not accept a comma-separated
// index list, which Elasticsearch and OpenSearch read as several indices.
func TestIndexRegexRejectsLists(t *testing.T) {
	p := &MCPToolPolicy{Rules: []MCPToolRule{{
		Pattern: "search_logs", Effect: ToolRuleAllow, Groups: []string{"team-x"},
		Conditions: []MCPToolCondition{{Param: "index", Op: ToolCondRegex, Value: `^logs-team-x(-[A-Za-z0-9_.*-]+)?$`}},
	}}}
	for index, want := range map[string]bool{
		"logs-team-x":                true,
		"logs-team-x-api":            true,
		"logs-team-x-*":              true,
		"logs-billing":               false,
		"logs-team-xyz":              false,
		"logs-team-x-a,logs-billing": false,
		"logs-team-x-*,*":            false,
	} {
		d := p.Decide(ToolRequest{Tool: "search_logs", Email: "u@example.com", Groups: []string{"team-x"}, Args: map[string]interface{}{"index": index}})
		if d.Allowed != want {
			t.Errorf("index %q: allowed = %v, want %v", index, d.Allowed, want)
		}
	}
}

// Wrapping a value in a list or object must not get a call past a rule.
func TestToolConditionsNestedValues(t *testing.T) {
	prod := func(op string) MCPToolCondition {
		return MCPToolCondition{Param: "filters.env", Op: op, Value: "prod", Values: []string{"prod"}}
	}
	for _, tc := range []struct {
		name, effect, op, args string
		allowed                bool
	}{
		{"deny equals, scalar", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":"prod"}}`, false},
		{"deny equals, list", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":["dev","prod"]}}`, false},
		{"deny equals, object", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":{"eq":"prod"}}}`, false},
		{"deny equals, list on the path", ToolRuleDeny, ToolCondEquals, `{"filters":[{"env":"prod"}]}`, false},
		{"deny in, list", ToolRuleDeny, ToolCondIn, `{"filters":{"env":["prod"]}}`, false},
		{"deny regex, nested list", ToolRuleDeny, ToolCondRegex, `{"filters":{"env":[["prod"]]}}`, false},
		{"deny exists, list on the path", ToolRuleDeny, ToolCondExists, `{"filters":[{"env":"dev"}]}`, false},
		{"deny equals, other list", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":["dev"]}}`, true},
		{"deny not_equals, list with the only good value", ToolRuleDeny, ToolCondNotEquals, `{"filters":{"env":["prod"]}}`, false},
		{"allow not_equals, list", ToolRuleAllow, ToolCondNotEquals, `{"filters":{"env":["dev","prod"]}}`, false},
		{"allow not_in, list on the path", ToolRuleAllow, ToolCondNotIn, `{"filters":[{"env":"prod"}]}`, false},
		{"allow not_regex, other list", ToolRuleAllow, ToolCondNotRegex, `{"filters":{"env":["dev"]}}`, true},
		{"allow not_exists, list on the path", ToolRuleAllow, ToolCondNotExists, `{"filters":[{"env":"dev"}]}`, false},
		{"deny equals, JSON list in a string", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":"[\"prod\"]"}}`, false},
		{"deny equals, JSON object in a string on the path", ToolRuleDeny, ToolCondEquals, `{"filters":"{\"env\":\"prod\"}"}`, false},
		{"deny equals, JSON string inside a list", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":["[\"prod\"]"]}}`, false},
		{"allow not_equals, JSON list in a string", ToolRuleAllow, ToolCondNotEquals, `{"filters":{"env":"[\"prod\"]"}}`, false},
		{"allow not_regex, JSON object in a string", ToolRuleAllow, ToolCondNotRegex, `{"filters":"{\"env\":\"prod\"}"}`, false},
		{"deny equals, JSON only other parsers accept", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":"[\"prod\",1e999,NaN]"}}`, false},
		{"deny regex, escaped key in a JSON string", ToolRuleDeny, ToolCondRegex, `{"filters":{"env":"{\"\\u0070rod\":1}"}}`, false},
		{"deny equals, text that is not JSON", ToolRuleDeny, ToolCondEquals, `{"filters":{"env":"[prod"}}`, true},
		{"allow equals, list", ToolRuleAllow, ToolCondEquals, `{"filters":{"env":["prod"]}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &MCPToolPolicy{Rules: []MCPToolRule{{Pattern: "*", Effect: tc.effect, Conditions: []MCPToolCondition{prod(tc.op)}}}}
			if d := p.Decide(ToolRequest{Tool: "search", Args: args(t, tc.args)}); d.Allowed != tc.allowed {
				t.Fatalf("allowed = %v, want %v (%s)", d.Allowed, tc.allowed, d.Reason)
			}
		})
	}
}
