package tests

import (
	"math"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/prahari-ai/grdl/cfais"
	"github.com/prahari-ai/grdl/grdl"
)

// yamlRoundTrip returns cfg as it reads back from a compiled cfais-runtime
// file: marshalled to YAML and decoded into a plain map.
func yamlRoundTrip(t *testing.T, cfg map[string]interface{}) map[string]interface{} {
	t.Helper()
	raw, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]interface{}
	if err := yaml.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func withoutTime(r *cfais.EvaluationResult) cfais.EvaluationResult {
	c := *r
	c.EvalTimeUs = 0
	return c
}

// An engine built from the in-process compile result and one built from the
// same config loaded from YAML give identical Evaluate and EvaluateAll
// results, laws and policy references included.
func TestInProcessMatchesYAMLConfig(t *testing.T) {
	configs := map[string]map[string]interface{}{"mixed": mixedConfig(t)}
	for _, name := range allTemplates {
		configs[name] = loadConfig(t, name)
	}
	odd := []interface{}{"NaN", math.Inf(1), "abc", nil, 7}
	for name, cfg := range configs {
		mem, err := cfais.NewEngine(cfg)
		if err != nil {
			t.Fatal(err)
		}
		file, err := cfais.NewEngine(yamlRoundTrip(t, cfg))
		if err != nil {
			t.Fatal(err)
		}
		g := newCtxGen(cfg, 11)
		if name == "mixed" {
			g.scopes = []string{"act", "other"}
		}
		withLaws, withRefs := 0, 0
		for i := 0; i < 3000; i++ {
			ctx := g.next()
			if i%3 == 0 { // some non-finite and mistyped payload values too
				for field := range g.fields {
					if rest, ok := strings.CutPrefix(field, "payload."); ok && g.rng.Intn(4) == 0 {
						setPath(ctx.Payload, rest, odd[g.rng.Intn(len(odd))])
					}
				}
			}
			a, b := withoutTime(mem.Evaluate(ctx)), withoutTime(file.Evaluate(ctx))
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("%s: Evaluate differs\n in-process: %+v\n from YAML:  %+v", name, a, b)
			}
			ma, mb := mem.EvaluateAll(ctx), file.EvaluateAll(ctx)
			if !reflect.DeepEqual(ma, mb) {
				t.Fatalf("%s: EvaluateAll differs\n in-process: %+v\n from YAML:  %+v", name, ma, mb)
			}
			if len(a.LawsInvoked) > 0 {
				withLaws++
			}
			if len(a.PolicyRefsCited) > 0 {
				withRefs++
			}
		}
		if withLaws == 0 {
			t.Errorf("%s: no result carried LawsInvoked", name)
		}
		if name == "mixed" && withRefs == 0 {
			t.Errorf("mixed: no result carried PolicyRefsCited")
		}
	}
}

// The in-process compile fills laws and policy references (empty before v0.4.2).
func TestInProcessResultCarriesLawsAndRefs(t *testing.T) {
	e := loadEngine(t, "enterprise-agent-governance.grdl.yaml")
	r := e.Evaluate(&cfais.EvaluationContext{
		ActionID: "t2", ActionType: "resource_consumption", AgentID: "x",
		Payload: map[string]interface{}{"estimated_cost": 5000, "on_behalf_of": "ops"},
		Context: map[string]interface{}{"remaining_budget": 1000},
	})
	if r.Verdict != cfais.Deny || !reflect.DeepEqual(r.LawsInvoked, []string{"self_limitation"}) {
		t.Errorf("got %s laws=%v, want deny with [self_limitation]", r.Verdict, r.LawsInvoked)
	}

	rs, err := grdl.ParseRuleset([]byte(mixedRuleset))
	if err != nil {
		t.Fatal(err)
	}
	m, _ := cfais.NewEngine(compileConfig(t, rs))
	ctx := &cfais.EvaluationContext{ActionType: "other", Payload: map[string]interface{}{"x": 20}}
	r = m.Evaluate(ctx)
	if r.RuleID != "w.high" || !reflect.DeepEqual(r.LawsInvoked, []string{"human_dignity", "self_limitation"}) ||
		!reflect.DeepEqual(r.PolicyRefsCited, []string{"T-1"}) {
		t.Errorf("got %s laws=%v refs=%v", r.RuleID, r.LawsInvoked, r.PolicyRefsCited)
	}
	ms := m.EvaluateAll(ctx)
	if len(ms) < 2 || !reflect.DeepEqual(ms[1].Laws, []string{"human_dignity", "self_limitation"}) ||
		!reflect.DeepEqual(ms[1].PolicyRefs, []string{"T-1"}) {
		t.Errorf("EvaluateAll: %+v", ms)
	}
}
