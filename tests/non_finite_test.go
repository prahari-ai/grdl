package tests

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/prahari-ai/grdl/cfais"
	"github.com/prahari-ai/grdl/grdl"
	"github.com/prahari-ai/grdl/internal/sidecar"
)

// nonFiniteInputs are payload values that are NaN or ±Inf once converted to
// a number. Before v0.4.1 every one of them made a numeric rule silently
// "not met".
var nonFiniteInputs = map[string]interface{}{
	`"NaN"`:            "NaN",
	`"nan"`:            "nan",
	`"Inf"`:            "Inf",
	`"+Inf"`:           "+Inf",
	`"-Inf"`:           "-Inf",
	`"Infinity"`:       "Infinity",
	`"-infinity"`:      "-infinity",
	"math.NaN()":       math.NaN(),
	"math.Inf(1)":      math.Inf(1),
	"math.Inf(-1)":     math.Inf(-1),
	"float32 NaN":      float32(math.NaN()),
	`json.Number(NaN)`: json.Number("NaN"),
}

func engineFromYAML(t *testing.T, src string) *cfais.Engine {
	t.Helper()
	rs, err := grdl.ParseRuleset([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	e, err := cfais.NewEngine(compileConfig(t, rs))
	if err != nil {
		t.Fatalf("engine: %v", err)
	}
	return e
}

func oneRule(severity, enforcement, condition string) string {
	return fmt.Sprintf(`
id: nf
name: non-finite
governance_parameters:
  proportionality: {ai_weight_bound: 0.5}
rules:
  - id: nf.rule
    name: numeric rule
    laws: [SELF_LIMITATION]
    scope: act
    severity: %s
    enforcement: %s
    condition: %s
`, severity, enforcement, condition)
}

var numericConditions = map[string]string{
	"gt":           `{field: payload.n, operator: gt, value: 100}`,
	"gte":          `{field: payload.n, operator: gte, value: 100}`,
	"lt":           `{field: payload.n, operator: lt, value: 0}`,
	"lte":          `{field: payload.n, operator: lte, value: 0}`,
	"between":      `{field: payload.n, operator: between, value: [0, 100]}`,
	"value_source": `{field: payload.limit, operator: gt, value: 0, value_source: payload.n}`,
	"scale_source": `{field: payload.limit, operator: gt, value: 0, value_source: payload.n, scale_source: params.proportionality.ai_weight_bound}`,
	"all_of": `{logic: all_of, conditions: [
	    {field: payload.limit, operator: exists, value: true},
	    {field: payload.n, operator: gt, value: 100}]}`,
	"any_of": `{logic: any_of, conditions: [
	    {field: payload.limit, operator: eq, value: -42},
	    {field: payload.n, operator: gt, value: 100}]}`,
	"none_of": `{logic: none_of, conditions: [
	    {field: payload.n, operator: lt, value: 0}]}`,
}

func wantInvalidNumericDeny(t *testing.T, label string, r *cfais.EvaluationResult) {
	t.Helper()
	if r.Verdict != cfais.Deny || r.ReasonCode != cfais.ReasonInvalidNumericInput || r.RuleID != "nf.rule" {
		t.Errorf("%s: got %s/%q/%q (%s), want deny/%s/nf.rule",
			label, r.Verdict, r.ReasonCode, r.RuleID, r.Explanation, cfais.ReasonInvalidNumericInput)
	}
	if !r.AuditLog {
		t.Errorf("%s: invalid numeric deny must be audit-logged", label)
	}
}

// Every numeric operator, fed every non-finite input, denies the whole
// evaluation whatever the rule's severity or enforcement mode.
func TestNonFiniteInputDenies(t *testing.T) {
	for _, sev := range []string{"critical", "high", "medium", "low", "advisory"} {
		for _, enf := range []string{"enforce", "audit", "advisory"} {
			for opName, cond := range numericConditions {
				e := engineFromYAML(t, oneRule(sev, enf, cond))
				for inName, v := range nonFiniteInputs {
					ctx := &cfais.EvaluationContext{ActionType: "act",
						Payload: map[string]interface{}{"n": v, "limit": 1}}
					label := fmt.Sprintf("%s/%s/%s/%s", sev, enf, opName, inName)
					wantInvalidNumericDeny(t, label, e.Evaluate(ctx))

					ms := e.EvaluateAll(ctx)
					if len(ms) != 1 || ms[0].ReasonCode != cfais.ReasonInvalidNumericInput {
						t.Errorf("%s: EvaluateAll = %+v, want one invalid_numeric_input match", label, ms)
					}
				}
			}
		}
	}
}

// Non-finite values from the context (value_source) and from bounds also deny.
func TestNonFiniteExpectedSideDenies(t *testing.T) {
	e := engineFromYAML(t, oneRule("low", "enforce",
		`{field: payload.n, operator: gt, value: 0, value_source: context.limit}`))
	for inName, v := range nonFiniteInputs {
		r := e.Evaluate(&cfais.EvaluationContext{ActionType: "act",
			Payload: map[string]interface{}{"n": 5}, Context: map[string]interface{}{"limit": v}})
		wantInvalidNumericDeny(t, "context "+inName, r)
	}

	// A governance parameter handed to NewEngine directly, bypassing the loader.
	cfg := compileConfig(t, mustParse(t, oneRule("low", "enforce", numericConditions["scale_source"])))
	cfg["governance_parameters"] = map[string]interface{}{
		"proportionality": map[string]interface{}{"ai_weight_bound": math.NaN()}}
	pe, _ := cfais.NewEngine(cfg)
	wantInvalidNumericDeny(t, "NaN param", pe.Evaluate(&cfais.EvaluationContext{ActionType: "act",
		Payload: map[string]interface{}{"n": 5, "limit": 1}}))

	// A between bound handed to NewEngine directly.
	cfg = compileConfig(t, mustParse(t, oneRule("low", "enforce", numericConditions["between"])))
	cond := configRules(cfg)[0]["condition"].(map[string]interface{})
	cond["value"] = []interface{}{0, math.Inf(1)}
	be, _ := cfais.NewEngine(cfg)
	wantInvalidNumericDeny(t, "Inf bound", be.Evaluate(&cfais.EvaluationContext{ActionType: "act",
		Payload: map[string]interface{}{"n": 5}}))
}

// A scale_source product that overflows to Inf from finite operands denies.
func TestScaleProductOverflowDenies(t *testing.T) {
	e := engineFromYAML(t, oneRule("low", "enforce", numericConditions["scale_source"]))
	r := e.Evaluate(&cfais.EvaluationContext{ActionType: "act",
		Payload: map[string]interface{}{"n": math.MaxFloat64, "limit": 1}})
	if r.Verdict != cfais.Allow {
		t.Fatalf("MaxFloat64 * 0.5 is finite; got %s", r.Verdict)
	}
	cfg := compileConfig(t, mustParse(t, oneRule("low", "enforce", numericConditions["scale_source"])))
	cfg["governance_parameters"] = map[string]interface{}{
		"proportionality": map[string]interface{}{"ai_weight_bound": 10.0}}
	oe, _ := cfais.NewEngine(cfg)
	wantInvalidNumericDeny(t, "overflow", oe.Evaluate(&cfais.EvaluationContext{ActionType: "act",
		Payload: map[string]interface{}{"n": math.MaxFloat64, "limit": 1}}))
}

func mustParse(t *testing.T, src string) *grdl.Ruleset {
	t.Helper()
	rs, err := grdl.ParseRuleset([]byte(src))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return rs
}

// What does not change: finite type mismatches stay "not met", non-numeric
// operators compare as before, hex floats still parse, shadow rules are not
// evaluated, and first-match order still decides which rule is reached.
func TestNonFiniteScope(t *testing.T) {
	gt := engineFromYAML(t, oneRule("critical", "enforce", numericConditions["gt"]))
	act := func(v interface{}) *cfais.EvaluationContext {
		return &cfais.EvaluationContext{ActionType: "act", Payload: map[string]interface{}{"n": v}}
	}
	if r := gt.Evaluate(act("abc")); r.Verdict != cfais.Allow || r.ReasonCode != "" {
		t.Errorf("non-numeric string: got %s/%q, want allow", r.Verdict, r.ReasonCode)
	}
	if r := gt.Evaluate(act(nil)); r.Verdict != cfais.Allow {
		t.Errorf("missing field: got %s, want allow", r.Verdict)
	}
	if r := gt.Evaluate(act("0x1p7")); r.Verdict != cfais.Deny || r.ReasonCode != "" {
		t.Errorf("hex float 128 > 100: got %s/%q, want plain deny", r.Verdict, r.ReasonCode)
	}
	if r := gt.Evaluate(act("NaN")); r.Verdict != cfais.Deny {
		t.Errorf("sanity: got %s", r.Verdict)
	}

	eq := engineFromYAML(t, oneRule("critical", "enforce", `{field: payload.n, operator: eq, value: "x"}`))
	if r := eq.Evaluate(act(math.NaN())); r.Verdict != cfais.Allow {
		t.Errorf("eq is not numeric: got %s", r.Verdict)
	}

	shadow := engineFromYAML(t, oneRule("critical", "shadow", numericConditions["gt"]))
	if r := shadow.Evaluate(act("NaN")); r.Verdict != cfais.Allow {
		t.Errorf("shadow rule: got %s, want allow", r.Verdict)
	}

	ordered := engineFromYAML(t, `
id: ord
name: order
rules:
  - id: first.medium
    name: medium first
    scope: act
    severity: medium
    condition: {field: payload.flag, operator: eq, value: true}
  - id: nf.rule
    name: numeric rule
    scope: act
    severity: low
    condition: {field: payload.n, operator: gt, value: 100}
`)
	r := ordered.Evaluate(&cfais.EvaluationContext{ActionType: "act",
		Payload: map[string]interface{}{"flag": true, "n": "NaN"}})
	if r.Verdict != cfais.AllowWithAudit || r.RuleID != "first.medium" {
		t.Errorf("earlier deciding rule: got %s/%s", r.Verdict, r.RuleID)
	}
	r = ordered.Evaluate(&cfais.EvaluationContext{ActionType: "act",
		Payload: map[string]interface{}{"flag": false, "n": "NaN"}})
	wantInvalidNumericDeny(t, "reached", r)
}

// The v0.4.0 property still holds with non-finite inputs: Evaluate's
// verdict follows from EvaluateAll under first-match semantics, where an
// invalid_numeric_input match always denies.
func TestEvaluateAllNonFiniteConsistency(t *testing.T) {
	verdict := func(ms []cfais.Match) (cfais.Verdict, string, string) {
		for _, m := range ms {
			if m.ReasonCode == cfais.ReasonInvalidNumericInput {
				return cfais.Deny, m.RuleID, m.ReasonCode
			}
			switch m.Severity {
			case "critical", "high":
				return cfais.Deny, m.RuleID, ""
			case "medium":
				return cfais.AllowWithAudit, m.RuleID, ""
			}
			if m.Enforcement == "audit" {
				return cfais.AllowWithAudit, m.RuleID, ""
			}
		}
		return cfais.Allow, "", ""
	}
	inputs := []interface{}{"NaN", math.Inf(1), "-Inf", 5, 50000, "abc", nil}
	for _, name := range allTemplates {
		cfg := loadConfig(t, name)
		e, _ := cfais.NewEngine(cfg)
		g := newCtxGen(cfg, 7)
		for i := 0; i < 3000; i++ {
			ctx := g.next()
			// Replace one numeric-looking field with a possibly non-finite value.
			for field := range g.fields {
				if g.rng.Intn(3) == 0 {
					root, rest, _ := strings.Cut(field, ".")
					v := inputs[g.rng.Intn(len(inputs))]
					switch root {
					case "payload":
						setPath(ctx.Payload, rest, v)
					case "context":
						setPath(ctx.Context, rest, v)
					}
				}
			}
			r := e.Evaluate(ctx)
			v, id, reason := verdict(e.EvaluateAll(ctx))
			if r.Verdict != v || r.RuleID != id || r.ReasonCode != reason {
				t.Fatalf("%s: Evaluate %s/%s/%q, from EvaluateAll %s/%s/%q",
					name, r.Verdict, r.RuleID, r.ReasonCode, v, id, reason)
			}
		}
	}
}

// Real templates: a NaN amount or budget no longer slips past a limit rule.
func TestTemplatesDenyNonFinite(t *testing.T) {
	e := loadEngine(t, "enterprise-agent-governance.grdl.yaml")
	for _, v := range []interface{}{"NaN", math.NaN(), "Inf"} {
		r := e.Evaluate(&cfais.EvaluationContext{
			ActionID: "nf", ActionType: "resource_consumption", AgentID: "agent-a",
			Payload: map[string]interface{}{"estimated_cost": v, "on_behalf_of": "ops"},
			Context: map[string]interface{}{"remaining_budget": 1000},
		})
		if r.Verdict != cfais.Deny || r.ReasonCode != cfais.ReasonInvalidNumericInput {
			t.Errorf("estimated_cost %v: got %s/%q", v, r.Verdict, r.ReasonCode)
		}
	}

	p := loadEngine(t, "agentic-payments.grdl.yaml")
	for _, v := range []interface{}{"NaN", math.Inf(1)} {
		r := evalPayment(t, p, func(pl, c map[string]interface{}) { pl["amount"] = v })
		if r.Verdict != cfais.Deny || r.ReasonCode != cfais.ReasonInvalidNumericInput {
			t.Errorf("payment amount %v: got %s/%q (%s)", v, r.Verdict, r.ReasonCode, r.RuleID)
		}
	}
}

// Over HTTP, where payloads arrive as JSON, a "NaN" string gets a 403.
func TestSidecarDeniesNonFinite(t *testing.T) {
	srv := httptest.NewServer(sidecar.NewServer(loadEngine(t, "enterprise-agent-governance.grdl.yaml")).Handler())
	defer srv.Close()
	body := `{"action_id":"nf","action_type":"resource_consumption","agent_id":"agent-a",
	  "payload":{"estimated_cost":"NaN","on_behalf_of":"ops"},"context":{"remaining_budget":1000}}`
	resp, err := http.Post(srv.URL+"/evaluate", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var r cfais.EvaluationResult
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusForbidden || r.ReasonCode != cfais.ReasonInvalidNumericInput {
		t.Errorf("got HTTP %d, %s/%q", resp.StatusCode, r.Verdict, r.ReasonCode)
	}
}

// Rule files carrying NaN or ±Inf fail to load, with the rule named.
func TestNonFiniteRuleValuesRejected(t *testing.T) {
	for name, cond := range map[string]string{
		".nan":            `{field: payload.n, operator: gt, value: .nan}`,
		".NaN":            `{field: payload.n, operator: lt, value: .NaN}`,
		".inf":            `{field: payload.n, operator: lt, value: .inf}`,
		"-.inf":           `{field: payload.n, operator: gt, value: -.inf}`,
		"+.inf":           `{field: payload.n, operator: gte, value: +.inf}`,
		`"NaN"`:           `{field: payload.n, operator: gt, value: "NaN"}`,
		`"Infinity"`:      `{field: payload.n, operator: lt, value: "Infinity"}`,
		"between bound":   `{field: payload.n, operator: between, value: [0, .inf]}`,
		"in list":         `{field: payload.n, operator: in, value: [1, .nan]}`,
		"nested any_of":   `{logic: any_of, conditions: [{field: payload.a, operator: eq, value: 1}, {field: payload.n, operator: lte, value: .nan}]}`,
		"nested all_of 2": `{logic: all_of, conditions: [{logic: none_of, conditions: [{field: payload.n, operator: gt, value: -.Inf}]}]}`,
	} {
		_, err := grdl.ParseRuleset([]byte(oneRule("critical", "enforce", cond)))
		if err == nil || !strings.Contains(err.Error(), "nf.rule") {
			t.Errorf("%s: err = %v, want a load error naming nf.rule", name, err)
		}
	}

	for _, bound := range []string{".nan", ".inf"} {
		src := strings.Replace(oneRule("critical", "enforce", numericConditions["gt"]),
			"ai_weight_bound: 0.5", "ai_weight_bound: "+bound, 1)
		if _, err := grdl.ParseRuleset([]byte(src)); err == nil || !strings.Contains(err.Error(), "ai_weight_bound") {
			t.Errorf("ai_weight_bound %s: err = %v, want a load error", bound, err)
		}
	}

	// Finite values still load, including strings that are not numbers.
	for _, cond := range []string{
		`{field: payload.n, operator: gt, value: 1e300}`,
		`{field: payload.n, operator: eq, value: "information"}`,
		`{field: payload.n, operator: between, value: [-1.5, 2]}`,
	} {
		if _, err := grdl.ParseRuleset([]byte(oneRule("critical", "enforce", cond))); err != nil {
			t.Errorf("%s: unexpected error %v", cond, err)
		}
	}
}

// A shipped template with one value changed to .nan or .inf fails to load.
func TestTemplateWithNonFiniteValueRejected(t *testing.T) {
	for _, name := range allTemplates {
		data, err := os.ReadFile(templatePath(name))
		if err != nil {
			t.Fatal(err)
		}
		src := string(data)
		i := strings.Index(src, "value: 0\n")
		if i < 0 {
			continue
		}
		for _, bad := range []string{".nan", ".inf", "-.inf"} {
			mutated := src[:i] + "value: " + bad + "\n" + src[i+len("value: 0\n"):]
			if _, err := grdl.ParseRuleset([]byte(mutated)); err == nil {
				t.Errorf("%s with value %s loaded; want an error", name, bad)
			} else if !strings.Contains(err.Error(), "rule ") {
				t.Errorf("%s: error %q does not name the rule", name, err)
			}
		}
	}
}

// The compiled laws list is sorted, so compile output is reproducible.
func TestCompiledLawOrderReproducible(t *testing.T) {
	for _, name := range allTemplates {
		rs, _ := grdl.LoadRuleset(templatePath(name))
		backend, _ := grdl.GetBackend("standalone")
		first := grdl.Compile(rs, backend)
		if !sort.StringsAreSorted(first.Stats.LawsCovered) {
			t.Errorf("%s: laws not sorted: %v", name, first.Stats.LawsCovered)
		}
		want, _ := json.Marshal(first)
		for i := 0; i < 50; i++ {
			got, _ := json.Marshal(grdl.Compile(rs, backend))
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("%s: compile output differs between runs", name)
			}
		}
	}
}

// EvaluateAll keeps walking after earlier matches, so a NaN or ±Inf that
// reaches the last rule's numeric operator is still reported as
// invalid_numeric_input, even when earlier rules already matched and decided
// Evaluate's verdict.
func TestEvaluateAllNonFiniteInLastRule(t *testing.T) {
	e := engineFromYAML(t, `
id: last
name: NaN rule last
rules:
  - id: a.critical
    name: matches and denies first
    scope: act
    severity: critical
    condition: {field: payload.flag, operator: eq, value: true}
  - id: b.medium
    name: matches too
    scope: act
    severity: medium
    condition: {field: payload.flag, operator: eq, value: true}
  - id: c.wild_low
    name: wildcard low, matches
    scope: "*"
    severity: low
    condition: {field: payload.flag, operator: exists, value: true}
  - id: z.nan
    name: numeric rule, last
    scope: "*"
    severity: low
    condition: {logic: all_of, conditions: [
      {field: payload.flag, operator: eq, value: true},
      {field: payload.n, operator: between, value: [0, 100]}]}
`)
	for inName, v := range nonFiniteInputs {
		ctx := &cfais.EvaluationContext{ActionType: "act",
			Payload: map[string]interface{}{"flag": true, "n": v}}
		ms := e.EvaluateAll(ctx)
		var ids []string
		for _, m := range ms {
			ids = append(ids, m.RuleID)
		}
		want := []string{"a.critical", "b.medium", "c.wild_low", "z.nan"}
		if !reflect.DeepEqual(ids, want) {
			t.Fatalf("%s: EvaluateAll = %v, want %v", inName, ids, want)
		}
		for _, m := range ms[:3] {
			if m.ReasonCode != "" {
				t.Errorf("%s: %s has reason %q, want none", inName, m.RuleID, m.ReasonCode)
			}
		}
		if last := ms[3]; last.ReasonCode != cfais.ReasonInvalidNumericInput {
			t.Errorf("%s: last rule reason %q, want %s", inName, last.ReasonCode, cfais.ReasonInvalidNumericInput)
		}
		// Evaluate is first-match and stops at a.critical.
		if r := e.Evaluate(ctx); r.Verdict != cfais.Deny || r.RuleID != "a.critical" || r.ReasonCode != "" {
			t.Errorf("%s: Evaluate = %s/%s/%q, want deny by a.critical", inName, r.Verdict, r.RuleID, r.ReasonCode)
		}
		// For another action type the scoped rules don't apply and the low
		// wildcard rule doesn't decide, so Evaluate reaches z.nan and denies.
		ctx.ActionType = "other"
		r := e.Evaluate(ctx)
		if r.Verdict != cfais.Deny || r.RuleID != "z.nan" || r.ReasonCode != cfais.ReasonInvalidNumericInput {
			t.Errorf("%s: other action: got %s/%s/%q, want deny by z.nan", inName, r.Verdict, r.RuleID, r.ReasonCode)
		}
		ids = nil
		for _, m := range e.EvaluateAll(ctx) {
			ids = append(ids, m.RuleID)
		}
		if !reflect.DeepEqual(ids, []string{"c.wild_low", "z.nan"}) {
			t.Errorf("%s: other action: EvaluateAll = %v", inName, ids)
		}
	}
}
