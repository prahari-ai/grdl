package tests

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/prahari-ai/grdl/cfais"
	"github.com/prahari-ai/grdl/grdl"
)

var allTemplates = []string{
	"enterprise-agent-governance.grdl.yaml",
	"dao-governance.grdl.yaml",
	"ai-safety.grdl.yaml",
	"agentic-payments.grdl.yaml",
}

// firstMatchVerdict derives Evaluate's verdict from an EvaluateAll result
// under first-match semantics: the first critical/high match denies, the first
// medium match (or low match in audit mode) allows with audit; low matches in
// enforce mode do not decide; no deciding match allows.
func firstMatchVerdict(matches []cfais.Match) (cfais.Verdict, string) {
	for _, m := range matches {
		switch m.Severity {
		case "critical", "high":
			return cfais.Deny, m.RuleID
		case "medium":
			return cfais.AllowWithAudit, m.RuleID
		}
		if m.Enforcement == "audit" {
			return cfais.AllowWithAudit, m.RuleID
		}
	}
	return cfais.Allow, ""
}

func compileConfig(t testing.TB, rs *grdl.Ruleset) map[string]interface{} {
	t.Helper()
	backend, _ := grdl.GetBackend("standalone")
	return grdl.Compile(rs, backend).CFAISConfig
}

func loadConfig(t testing.TB, template string) map[string]interface{} {
	t.Helper()
	rs, err := grdl.LoadRuleset(templatePath(template))
	if err != nil {
		t.Fatalf("loading %s: %v", template, err)
	}
	return compileConfig(t, rs)
}

func configRules(cfg map[string]interface{}) []map[string]interface{} {
	var out []map[string]interface{}
	for _, r := range cfg["rules"].([]interface{}) {
		out = append(out, r.(map[string]interface{}))
	}
	return out
}

// ctxGen builds random evaluation contexts from the fields and values that a
// ruleset's conditions mention, so generated contexts hit both sides of most
// conditions.
type ctxGen struct {
	scopes []string
	fields map[string][]interface{}
	rng    *rand.Rand
}

func newCtxGen(cfg map[string]interface{}, seed int64) *ctxGen {
	g := &ctxGen{fields: map[string][]interface{}{}, rng: rand.New(rand.NewSource(seed))}
	seen := map[string]bool{}
	for _, r := range configRules(cfg) {
		s := r["scope"].(string)
		if !seen[s] && s != "*" {
			seen[s] = true
			g.scopes = append(g.scopes, s)
		}
		if c, ok := r["condition"].(map[string]interface{}); ok {
			g.collect(c)
		}
	}
	g.scopes = append(g.scopes, "unrelated_action")
	return g
}

func (g *ctxGen) add(field string, vals ...interface{}) {
	if field == "" || strings.HasPrefix(field, "params.") || strings.HasPrefix(field, "config.") {
		return
	}
	g.fields[field] = append(g.fields[field], vals...)
}

func (g *ctxGen) collect(c map[string]interface{}) {
	if subs, ok := c["conditions"].([]interface{}); ok {
		for _, s := range subs {
			g.collect(s.(map[string]interface{}))
		}
		return
	}
	field, _ := c["field"].(string)
	numbers := []interface{}{0, 1, 2, 5, 50, 1000, 1e6, 0.5, -1}
	g.add(field, numbers...)
	g.add(field, true, false, "", "other")
	switch v := c["value"].(type) {
	case int:
		g.add(field, v, v-1, v+1)
	case float64:
		g.add(field, v, v-0.01, v+0.01)
	case []interface{}:
		g.add(field, v...)
	case nil:
	default:
		g.add(field, v)
	}
	if vs, ok := c["value_source"].(string); ok {
		g.add(vs, numbers...)
	}
	if ss, ok := c["scale_source"].(string); ok {
		g.add(ss, numbers...)
	}
}

func setPath(m map[string]interface{}, path string, v interface{}) {
	parts := strings.Split(path, ".")
	for _, p := range parts[:len(parts)-1] {
		next, ok := m[p].(map[string]interface{})
		if !ok {
			next = map[string]interface{}{}
			m[p] = next
		}
		m = next
	}
	m[parts[len(parts)-1]] = v
}

func (g *ctxGen) next() *cfais.EvaluationContext {
	ctx := &cfais.EvaluationContext{
		ActionType: g.scopes[g.rng.Intn(len(g.scopes))],
		Payload:    map[string]interface{}{},
		Context:    map[string]interface{}{},
	}
	for field, vals := range g.fields {
		if g.rng.Intn(4) == 0 {
			continue // leave absent
		}
		v := vals[g.rng.Intn(len(vals))]
		root, rest, _ := strings.Cut(field, ".")
		switch root {
		case "agent_id":
			ctx.AgentID, _ = v.(string)
		case "http_method":
			ctx.HTTPMethod, _ = v.(string)
		case "http_path":
			ctx.HTTPPath, _ = v.(string)
		case "target_host":
			ctx.TargetHost, _ = v.(string)
		case "action_type":
		case "payload":
			setPath(ctx.Payload, rest, v)
		case "context":
			setPath(ctx.Context, rest, v)
		default:
			setPath(ctx.Payload, field, v)
		}
	}
	return ctx
}

// singleRuleMatches reports whether one rule's condition matches ctx, using
// a one-rule engine in which that rule is critical and enforced, so Evaluate
// denies exactly when the condition matched.
func singleRuleMatches(t testing.TB, cfg, rule map[string]interface{}, ctx *cfais.EvaluationContext) bool {
	t.Helper()
	r := map[string]interface{}{}
	for k, v := range rule {
		r[k] = v
	}
	r["severity"], r["enforcement"] = "critical", "enforce"
	one := map[string]interface{}{}
	for k, v := range cfg {
		one[k] = v
	}
	one["rules"] = []interface{}{r}
	e, err := cfais.NewEngine(one)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	return e.Evaluate(ctx).Verdict == cfais.Deny
}

// expectedOrder lists rule IDs in the order Evaluate walks them for an
// action type: scoped rules in file order, then "*" rules in file order.
func expectedOrder(cfg map[string]interface{}, actionType string) []map[string]interface{} {
	var scoped, wild []map[string]interface{}
	for _, r := range configRules(cfg) {
		switch r["scope"] {
		case actionType:
			scoped = append(scoped, r)
		case "*":
			wild = append(wild, r)
		}
	}
	return append(scoped, wild...)
}

func checkEvaluateAll(t *testing.T, name string, cfg map[string]interface{}, ctx *cfais.EvaluationContext) []cfais.Match {
	t.Helper()
	e, err := cfais.NewEngine(cfg)
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	matches := e.EvaluateAll(ctx)

	// Evaluate's verdict follows from EvaluateAll under first-match semantics.
	res := e.Evaluate(ctx)
	wantV, wantID := firstMatchVerdict(matches)
	if res.Verdict != wantV || res.RuleID != wantID {
		t.Fatalf("%s: Evaluate = %s/%q, first match over EvaluateAll = %s/%q (ctx %+v)",
			name, res.Verdict, res.RuleID, wantV, wantID, ctx)
	}

	// EvaluateAll returns exactly the matching non-shadow rules, in rule order.
	var want []string
	for _, r := range expectedOrder(cfg, ctx.ActionType) {
		if r["enforcement"] == "shadow" {
			continue
		}
		if singleRuleMatches(t, cfg, r, ctx) {
			want = append(want, r["id"].(string))
		}
	}
	var got []string
	for _, m := range matches {
		got = append(got, m.RuleID)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: EvaluateAll = %v, want %v (ctx %+v)", name, got, want, ctx)
	}
	return matches
}

func TestEvaluateAllOnTemplates(t *testing.T) {
	for _, name := range allTemplates {
		cfg := loadConfig(t, name)
		g := newCtxGen(cfg, 1)
		matched := map[string]bool{}
		multi := 0
		const n = 3000
		for i := 0; i < n; i++ {
			ms := checkEvaluateAll(t, name, cfg, g.next())
			if len(ms) > 1 {
				multi++
			}
			for _, m := range ms {
				matched[m.RuleID] = true
			}
		}
		rules := configRules(cfg)
		if multi == 0 {
			t.Errorf("%s: no generated context matched more than one rule", name)
		}
		t.Logf("%s: %d contexts, %d with several matches, %d/%d rules matched at least once",
			name, n, multi, len(matched), len(rules))
	}
}

// A synthetic ruleset covering what the templates don't: shadow rules,
// audit mode, low and medium severity, and a scoped rule listed after a
// wildcard rule in the file.
const mixedRuleset = `
id: mixed
name: Mixed severities
rules:
  - id: w.low_enforce
    name: wildcard low enforce
    laws: [TRANSPARENCY]
    scope: "*"
    severity: low
    enforcement: enforce
    condition: {field: payload.x, operator: gt, value: 0}
  - id: s.shadow
    name: scoped shadow
    laws: [ACCOUNTABILITY]
    scope: act
    severity: critical
    enforcement: shadow
    condition: {field: payload.x, operator: gt, value: 0}
  - id: s.low_audit
    name: scoped low audit
    laws: [ACCOUNTABILITY]
    scope: act
    severity: low
    enforcement: audit
    condition: {field: payload.y, operator: eq, value: "a"}
  - id: s.medium
    name: scoped medium
    laws: [VALUE_ALIGNMENT]
    scope: act
    severity: medium
    condition: {field: payload.x, operator: gt, value: 5}
  - id: w.high
    name: wildcard high
    laws: [HUMAN_DIGNITY, SELF_LIMITATION]
    scope: "*"
    severity: high
    condition: {field: payload.x, operator: gt, value: 10}
    policy_refs:
      - {framework: test, provision_id: "T-1", description: test}
  - id: s.low_enforce
    name: scoped low enforce
    scope: act
    severity: low
    condition: {field: payload.z, operator: exists, value: true}
  - id: w.unconditional
    name: wildcard unconditional advisory
    scope: "*"
    severity: low
    enforcement: advisory
`

func mixedConfig(t *testing.T) map[string]interface{} {
	t.Helper()
	rs, err := grdl.ParseRuleset([]byte(mixedRuleset))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return compileConfig(t, rs)
}

func TestEvaluateAllMixedSeverities(t *testing.T) {
	cfg := mixedConfig(t)
	cases := []struct {
		action  string
		payload map[string]interface{}
		want    []string
		verdict cfais.Verdict
	}{
		{"act", map[string]interface{}{}, []string{"w.unconditional"}, cfais.Allow},
		{"act", map[string]interface{}{"x": 1}, []string{"w.low_enforce", "w.unconditional"}, cfais.Allow},
		{"act", map[string]interface{}{"x": 20, "y": "a", "z": 1},
			[]string{"s.low_audit", "s.medium", "s.low_enforce", "w.low_enforce", "w.high", "w.unconditional"},
			cfais.AllowWithAudit},
		{"act", map[string]interface{}{"x": 20, "z": 1},
			[]string{"s.medium", "s.low_enforce", "w.low_enforce", "w.high", "w.unconditional"},
			cfais.AllowWithAudit},
		{"other", map[string]interface{}{"x": 20, "y": "a"},
			[]string{"w.low_enforce", "w.high", "w.unconditional"}, cfais.Deny},
		{"act", map[string]interface{}{"x": "not a number", "z": 1},
			[]string{"s.low_enforce", "w.unconditional"}, cfais.Allow},
	}
	for _, c := range cases {
		ctx := &cfais.EvaluationContext{ActionType: c.action, Payload: c.payload}
		ms := checkEvaluateAll(t, "mixed", cfg, ctx)
		var got []string
		for _, m := range ms {
			got = append(got, m.RuleID)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s %v: got %v, want %v", c.action, c.payload, got, c.want)
		}
		e, _ := cfais.NewEngine(cfg)
		if v := e.Evaluate(ctx).Verdict; v != c.verdict {
			t.Errorf("%s %v: verdict %s, want %s", c.action, c.payload, v, c.verdict)
		}
	}

	g := newCtxGen(cfg, 2)
	g.scopes = []string{"act", "other"}
	for i := 0; i < 2000; i++ {
		checkEvaluateAll(t, "mixed", cfg, g.next())
	}
}

// Match carries the rule's metadata. Laws and policy references are read
// from the config as a YAML-decoded map, which is how the sidecar loads it.
func TestEvaluateAllMatchFields(t *testing.T) {
	raw, err := yaml.Marshal(mixedConfig(t))
	if err != nil {
		t.Fatal(err)
	}
	var cfg map[string]interface{}
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	e, _ := cfais.NewEngine(cfg)
	ms := e.EvaluateAll(&cfais.EvaluationContext{ActionType: "other", Payload: map[string]interface{}{"x": 20}})
	want := cfais.Match{
		RuleID: "w.high", RuleName: "wildcard high", Scope: "*",
		Severity: "high", Enforcement: "enforce",
		Laws:       []string{"human_dignity", "self_limitation"},
		PolicyRefs: []string{"T-1"},
	}
	if len(ms) != 3 || !reflect.DeepEqual(ms[1], want) {
		t.Fatalf("got %+v, want second match %+v", ms, want)
	}
	// The returned slices are copies: changing them leaves the engine alone.
	ms[1].Laws[0] = "MUTATED"
	again := e.EvaluateAll(&cfais.EvaluationContext{ActionType: "other", Payload: map[string]interface{}{"x": 20}})
	if again[1].Laws[0] != "human_dignity" {
		t.Fatal("EvaluateAll result aliases engine state")
	}
}

func BenchmarkEvaluateAll(b *testing.B) {
	cfg := loadConfig(b, "enterprise-agent-governance.grdl.yaml")
	e, _ := cfais.NewEngine(cfg)
	ctx := newCtxGen(cfg, 3).next()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e.EvaluateAll(ctx)
	}
}
