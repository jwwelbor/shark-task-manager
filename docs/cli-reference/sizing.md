# Sizing Guide

A size estimates how much execution one work item needs. Shark uses it for sprint capacity, readiness and velocity.

The scale, the guardrails and the split policy have one definition, which Shark's prompts also use:

```bash
shark skill get assessment references/work-item-sizing.md
```

A size does not set the complexity tier. That definition is in `references/complexity-tiers.md` of the same skill.

---

## Using the `--size` Flag

The `--size` flag is supported on `create` and `update` commands for tasks, features, and epics.

### Accepted Values

You can provide either the numeric Fibonacci value or the T-shirt label (case-insensitive):
- **Numeric**: `1`, `2`, `3`, `5`, `8`, `13`
- **Labels**: `XS`, `S`, `M`, `L`, `XL`, `XXL`

### Examples

```bash
# Create a small task
shark task create E07 F01 "Fix typo in README" --size=XS

# Update an existing feature size using numeric points
shark feature update E07-F01 --size=3

# Clear a size estimate
shark task update T-E07-F01-001 --size=clear
```

---

## Sizing and Sprint Planning

Sizes are critical for effective sprint planning and agentic execution:
1. **Velocity**: Run `shark sprint velocity` to see your team's historical capacity.
2. **Readiness**: `shark sprint readiness` checks if your sprint is over-capacity or has too many "unsized" items.
3. **Oversized items**: Readiness flags items sized **XL (8)** or larger so that you can review them before the sprint starts.

---

## Analytics and Calibration

Shark automatically tracks active time for every task based on status transitions. You can calibrate these guidelines for your team by running:

```bash
shark sprint summary <key> --detailed
```

Look at the **Cycle Time by Phase** and **Size Distribution** sections to see whether larger sizes really take longer. Time in a status can include waiting, so it is not the same as active effort. This data should be used in **Agentic Retrospectives** to refine planning prompts.
