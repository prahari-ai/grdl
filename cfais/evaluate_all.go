package cfais

// Match is one rule whose condition matched an evaluation context.
type Match struct {
	RuleID      string   `json:"rule_id"`
	RuleName    string   `json:"rule_name"`
	Scope       string   `json:"scope"`
	Severity    string   `json:"severity"`
	Enforcement string   `json:"enforcement"`
	Laws        []string `json:"laws"`
	PolicyRefs  []string `json:"policy_refs,omitempty"`
}

// EvaluateAll returns every rule whose condition matches ctx, in the order
// Evaluate considers them: rules scoped to ctx.ActionType first, then "*"
// rules, each in rule-file order. Shadow rules are skipped, and a condition
// that errors is "not met", exactly as in Evaluate. Unlike Evaluate it does
// not stop at the first rule that decides the verdict. Thread-safe.
func (e *Engine) EvaluateAll(ctx *EvaluationContext) []Match {
	applicable := make([]*ruleEntry, 0, 16)
	if scoped, ok := e.scopeIndex[ctx.ActionType]; ok {
		applicable = append(applicable, scoped...)
	}
	applicable = append(applicable, e.wildcardRules...)

	var matches []Match
	for _, rule := range applicable {
		if rule.Enforcement == "shadow" {
			continue
		}
		if rule.Condition != nil {
			match, err := e.evalCondition(rule.Condition, ctx)
			if err != nil || !match {
				continue
			}
		}
		matches = append(matches, Match{
			RuleID:      rule.ID,
			RuleName:    rule.Name,
			Scope:       rule.Scope,
			Severity:    rule.Severity,
			Enforcement: rule.Enforcement,
			Laws:        append([]string(nil), rule.Laws...),
			PolicyRefs:  append([]string(nil), rule.PolicyRefs...),
		})
	}
	return matches
}
