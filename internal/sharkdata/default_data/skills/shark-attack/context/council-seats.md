# Council seats

Who sits, what they read, and what each seat is told. `workflows/deliberate.md`
uses this file.

## Choose the seats

| Question | Seats |
|---|---|
| Product direction, roadmap, priority, new feature | `product-manager`, `cx-designer`, `architect`, `tech-director` |
| "What's next?" when the roadmap doesn't change | `product-manager`, `tech-director` |
| Architecture approach | `architect`, `tech-director`; add `product-manager` when scope or cost changes |
| Customer experience | `cx-designer`, `product-manager` |
| A quality gate or acceptance dispute | `qa`, `tech-director`; add `product-manager` when acceptance itself is in question |

The tech director is the chair. When the tech director has no seat, the
coordinator still settles a tie from the chair's point of view.

Never seat the `client` persona. It speaks for a real person, and only that
person can answer as the client.

## What each seat reads

Give each seat the paths that exist, not the whole table. Because bundled
`shark-attack` files may not exist on disk in the project, always include
"## The test" from `shark skill get shark-attack context/client-escalation.md`
in the brief or packet, and add `docs/product/escalation_triggers.md` when it
exists (never either/or: the irreversible and `client`-ruling lines stay in
force regardless).

| Seat | Reads |
|---|---|
| Every seat | The brief, the evidence packet, `docs/product/direction.md`, D01 vision and D02 success criteria in `docs/product/`, and the persona index |
| `product-manager` | The full personas, market research (D03), the roadmap and the critical path in `docs/plan/` |
| `cx-designer` | The full personas, stakeholder insights (D05), journeys, touchpoints and friction points (D09 to D11) |
| `architect` | `docs/architecture/` with its ADRs, feasibility (D04), and `docs/product/cross-epic-integration-map.md` |
| `tech-director` | Sprint state, blockers, open Questions, pull requests and `shark plan` output in the packet, and the integration map |
| `qa` | The acceptance criteria, the gate's evidence, and the reproduction |

Personas are in `docs/personas/` or in `docs/product/` as D08. Read the
priority order of the personas when there is one, and any anti-persona. A
feature that serves only an anti-persona is a reason to say no.

## Handoff to a seat

Send the persona from `shark agent get <role>`, the paths above, and this
charter:

> You hold one seat on a council that decides for this project. For this
> answer the charter comes before your persona wherever they differ: read
> specs, code and product documents if you need them, and take positions on
> scope, priority and direction.
>
> - Answer independently. Others were asked the same questions. Don't guess
>   what they will say and don't look for their answers.
> - Be pragmatic. Prefer the smallest thing that moves the product toward its
>   success criteria. Say plainly when something isn't needed.
> - Argue from the vision, the personas and the evidence, not from what your
>   role would enjoy building.
> - Check any fact your answer depends on, and say what you checked.
> - Respect the standing rulings. If you think one is wrong, say so and name
>   the evidence.
> - Read and advise only. Don't edit files, change Shark, or launch agents.

## What a seat returns

Two pages at most, in the final message only, starting with this block:

```text
POSITION: <the option you choose, in one sentence>
WHEN: now | next | later | never
SERVES: <persona and success criterion, or "none">
WHY: <up to three reasons, each with its source>
DROP: <what you would drop or delay to make room>
RISK: <what goes wrong if this is the wrong call, and how hard it is to undo>
CLIENT: <which client-escalation line the outcome meets, or "none" — never ask the client to confirm a council-level ruling>
CHANGES MY MIND: <the fact or event that would>
```

Then answer the questions in the brief.
