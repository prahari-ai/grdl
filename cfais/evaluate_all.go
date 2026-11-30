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
	// ReasonCode is ReasonInvalidNumericInput when the rule is reported
	// because a NaN or ±Inf reached one of its numeric operators rather than
	// because its condition matched. Evaluate denies on such a rule whatever
	// its severity, so callers must treat it as a deny.
	ReasonCode string `json:"reason_code,omitempty"`
}

// EvaluateAll returns every rule whose condition matches ctx, in the order
// Evaluate considers them: rules scoped to ctx.ActionType first, then "*"
// rules, each in rule-file order. Shadow rules are skipped, and a condition
// that errors is "not met", exactly as in Evaluate. Unlike Evaluate it does
// not stop at the first rule that decides the verdict. A rule whose
// evaluation hit a NaN or ±Inf in a numeric operator is included with
// ReasonCode set to ReasonInvalidNumericInput. Thread-safe.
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
		reason := ""
		if rule.Condition != nil {
			match, err := e.evalCondition(rule.Condition, ctx)
			if isNonFinite(err) {
				reason = ReasonInvalidNumericInput
			} else if err != nil || !match {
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
			ReasonCode:  reason,
		})
	}
	return matches
}
