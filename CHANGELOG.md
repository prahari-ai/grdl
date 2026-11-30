# Changelog

## v0.4.2

**Fix: laws and policy references in in-process results.** When a ruleset
was compiled with `grdl.Compile` and passed straight to `cfais.NewEngine`,
`EvaluationResult.LawsInvoked`, `EvaluationResult.PolicyRefsCited`, and
`Match.Laws` / `Match.PolicyRefs` came back empty, because the compiler built
those lists with Go types the engine did not read. They were filled only when
the config was loaded from a compiled YAML file. The compiler now emits the
same shapes as a YAML-decoded config, so both paths give identical results
(tested on every template). Compiled files are byte-for-byte unchanged apart
from the version string. Verdicts and rule hits do not change.

**Tests.** `EvaluateAll` reports a NaN/±Inf reaching the last rule's numeric
operator as `invalid_numeric_input`, even after earlier rules matched.

The Dockerfile `version` label (previously `0.1.0`) now follows the release.
Version strings (CLI, `Makefile`, compiled `cfais_engine.version`, Dockerfile
label) are 0.4.2.

## v0.4.1

**Security: non-finite numbers no longer bypass numeric rules.** Before this
release, a NaN made every numeric comparison false, so a `gt`/`gte`/`lt`/`lte`/
`between` rule fed `"NaN"` (or `"Inf"`, `"Infinity"`, a NaN float, …) was
silently skipped and the action was let through.

- *Evaluation:* when a NaN or ±Inf reaches a numeric operator (`gt`, `gte`,
  `lt`, `lte`, `between`, or a `scale_source` product, including one that
  overflows), the whole evaluation is denied, whatever the rule's severity or
  enforcement mode. The result has `reason_code: invalid_numeric_input`
  (`cfais.ReasonInvalidNumericInput`) and names the rule; the sidecar returns
  403. `EvaluateAll` reports that rule with the same `ReasonCode`. Rules not
  reached under first-match order, and `shadow` rules, are not evaluated, as
  before.
- *Load:* `grdl.ParseRuleset` rejects any rule condition value (including list
  elements and nested conditions) that is NaN or ±Inf, as a YAML float
  (`.nan`, `.inf`, `-.inf`) or a numeric string (`"NaN"`, `"Infinity"`), and a
  non-finite `ai_weight_bound`. The error names the rule.
- *Note:* the load check applies to every operator, not only numeric ones. A
  rule value that is a string parsing as NaN or ±Inf (`"NaN"`, `"nan"`,
  `"Inf"`, `"-inf"`, `"Infinity"`, …) fails to load even under `eq`, `ne`,
  `in`, `not_in` or `contains`. Other strings, such as `"information"`, are
  unaffected. A rule that really needs to compare against such a word has to
  be expressed another way.
- Only malformed input behaves differently. Finite type mismatches are still
  "not met"; hex floats and other parsing quirks are unchanged.

**Reproducible compile output.** The compiled laws list (`stats.laws_covered`)
is now sorted; it used to follow Go map order and vary between runs.

Version strings (CLI, `Makefile`, compiled `cfais_engine.version`) are 0.4.1.

## v0.4.0

**Packages exported; no behaviour change.** The loader, compiler and evaluator
are now importable from other modules: `internal/grdl` moved to `grdl`
(`github.com/prahari-ai/grdl/grdl`) and `internal/cfais` moved to `cfais`
(`github.com/prahari-ai/grdl/cfais`). Their source is unchanged apart from the
compiled `cfais_engine.version` string; only import paths changed.
`internal/sidecar` and `cmd/prahari` stay where they are.

**New: `(*cfais.Engine).EvaluateAll`.** Returns every rule whose condition
matches, as `[]cfais.Match` (rule ID, name, scope, severity, enforcement, laws,
policy refs), in the order `Evaluate` walks them: rules scoped to the action
type, then `*` rules, skipping `shadow`. It uses the same condition code;
`Evaluate` is unchanged and its verdict always equals the first-match verdict
over the `EvaluateAll` result.

Version strings (CLI, `Makefile`, compiled `cfais_engine.version`) are now
0.4.0 together.

## v0.3.0

**Law names now match the CFAIS specification.** The engine uses the seven
constitutional laws: Human Dignity, Transparency, Accountability, Human
Override, Self-Limitation, Value Alignment, Graceful Degradation. Old names
(`PRIMACY`, `FAIRNESS`, `PRIVACY`, `SAFETY`, `GRACEFUL_DEGRAD`) are mapped
automatically, so existing rule files keep working. Unknown law names are now
a load error.

**Governance parameters.** New `governance_parameters` block with
`proportionality` (α, the AI weight bound) and `reversibility` (challenge
window). Rules reference them as `params.*`; the loader validates ranges and
references. New `scale_source` condition field for bounds of the form
`actual > factor × reference`.

**DAO template: AI-agent participation.** Seven new rules implementing the
constraints described in the MLSC paper (DAWO26, §6): complete audit trail per
AI vote, proportionality bound `w_AI ≤ α·w_human`, AI voting limited to L0
without multi-layer approval, execution held during the reversibility window
when AI votes were decisive, and human re-votes that exclude AI participants.

**Fix.** The compiled `governance_laws` map previously marked every law
inactive because rule files used upper-case names. Names are now normalised,
so active laws are reported correctly.

## v0.2.1

Agentic-payments template (16 rules).

## v0.2.0

Multi-backend compiler: openshell, docker, standalone.
