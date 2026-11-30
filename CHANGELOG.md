# Changelog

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
