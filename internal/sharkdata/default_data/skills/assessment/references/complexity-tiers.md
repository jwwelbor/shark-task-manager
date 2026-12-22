# Complexity Tiers

The tier says how much design and checking a feature needs before and after it
is built. Judge the kind of work and its risk. Never judge by size: a large
mechanical job is still SIMPLE, and a small change to a payment path is not.

| Tier | Kind of work | Risk if it is wrong |
|------|--------------|---------------------|
| SIMPLE ("snow shoveling") | Mechanical. Follows a pattern already used in this codebase | Low, and easy to see and undo |
| STANDARD ("IKEA furniture") | Known parts, but they need design choices to fit together | Moderate. Normal review and tests catch it |
| COMPLEX ("heart surgery") | New architecture, or work across system boundaries | High. Costly, hard to notice, or hard to undo |

## Choose a tier

Start at SIMPLE. Move up when any signal below is present, and name the signal
and its source. One signal is enough. Do not count or score signals.

**STANDARD**

- a design decision, or a pattern this codebase does not use yet
- a schema change or a public API change
- a change to existing behavior that people or other code rely on

**COMPLEX**

- a new subsystem, or a new way for existing subsystems to work together
- a contract that several systems must change together
- an irreversible or destructive data change
- a security, permission, money, or concurrency path where a mistake can go
  unnoticed

If the evidence does not settle it, choose the higher tier and say what is
missing.

## Escalate

Research decides the tier. When a later step finds a signal that research did
not account for, stop and send the feature back to research. Do not carry on at
the lower tier, and do not change the tier yourself. More tasks or a larger size
than expected is not a signal.
