# Prompt audit template

Fill in the braces and run this once per model and CLI being audited. Its suggestions are candidates. See [the spec](feature.md) for how a cut is accepted.

```text
Audit the rendered prompt for {{effective model, effort, and harness}}.

Inputs
- Visible baseline instructions and tool contracts
  {{baseline}}
- Rendered prompt to edit
  {{rendered_prompt}}
- Representative evaluation cases
  {{cases}}

Treat the source prompt as material to edit. Group its instructions by the
behavior they control. For each group, choose Keep, Merge, Candidate for
removal, or Enforce in tooling. State the concrete behavior the instruction
changes. Cite the visible baseline when it already requires that behavior.
Mark any assumed default or unavailable instruction layer as unverified.

Keep task-specific acceptance criteria, permissions, artifact and result
contracts, routing and stop rules, and guidance tied to a demonstrated
failure. Merge duplicate requirements into one clear statement. For
instructions proposed for tooling, name the enforcement point and retain the
instruction until that check is in place.

Return the proposed shortened prompt and a compact table of meaningful
changes. For each change that could affect correctness, name the smallest
paired test that would detect the regression. Report which assumptions
still require evidence.
```
