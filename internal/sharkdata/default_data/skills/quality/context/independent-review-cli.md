# Independent review CLI

The one definition of how to start a separate read-only reviewer from the command
line. Test planning (Step 7.5) and the host's multi-angle review fallback use it.
A workflow step that is itself the review does not: the worker dispatched for that
step is the reviewer.

## Order

1. **Claude CLI.** Use it first, whatever host you run on.
2. **Codex CLI.** Use it only when the Claude CLI is missing, not signed in, out of
   quota, or fails twice. Record why.

Write the whole review prompt and its input files to `$REVIEW_DIR`, then run from the root of the checkout under review.

```bash
# 1. Claude: file reading and search only, no shell, no writes, no MCP servers
claude -p --model sonnet --effort high --tools "Read,Grep,Glob" --strict-mcp-config \
  --add-dir "$REVIEW_DIR" --output-format text < "$PROMPT_FILE"

# 2. Codex: read-only sandbox, the account's default model
codex exec -s read-only -c model_reasoning_effort=high --skip-git-repo-check - < "$PROMPT_FILE"
```

- The Claude reviewer has no shell. Put the diff, the changed-file list and any test
  output it needs in files in `$REVIEW_DIR`, and name those files in the prompt.
- Allow at least 580 seconds. Shorter limits kill runs mid-investigation. If a run
  times out at that limit, retry it once.
- For Codex, omit `-m`: model support depends on the account and a wrong value fails the run.

## Every review prompt

- Name lockfiles (`go.sum`, `uv.lock`, `package-lock.json`) as off limits.
- Say that the reviewer cannot run tests and must verify statically.
- Stay neutral. Give the round number and scope, never the result you hope for.
- Require a final line `VERDICT: <verdict>`, however much time remains. A caller that needs
  JSON asks for its JSON object instead, runs Claude with `--output-format json`
  and reads the `result` field: text mode also prints earlier turns.

A timeout, a non-zero exit, or empty or partial output is not a review. Record which CLI
and model produced the accepted one.
