# Work-Item Scope

Use this reference to decide whether work is an epic, a feature, or a task, and
whether to split or merge it. How big an item may be is a separate question,
covered by the sizing policy.

| Level | It is one when | It is not one when |
|-------|----------------|--------------------|
| Epic | It needs two or more features that are each valuable on their own, and a stakeholder can see the finished result work end to end | It has one capability, or it only changes documents or process |
| Feature | It delivers one capability that is valuable on its own | It is one step of a larger capability |
| Task | It is one cohesive outcome that can be verified on its own | It has several outcomes, or one a stakeholder would ask for by name |

Do not decide by file count, number of layers touched, or lines of code. A
one-line change can be a feature's whole value, and a change to twenty files can
be one task.

## Can someone see it working?

For every epic, name a person, the real action they take, and the result they
observe. The person can be a developer or an operator. If nobody can see the
result until a later epic ships, the boundary is wrong.

Do not create foundation-only epics or setup-only features. Put the groundwork
in the first item that uses it, and make that item a thin path that works end to
end.

## Split

Split when the parts are each valuable or verifiable on their own. Split along
what a user can do, never by technical layer such as database, API, and UI. Keep
code and its tests together.

## Merge

Merge items that share one outcome and have no value apart. Signs: neither can
be accepted without the other, they change the same behavior, or one only
prepares the other.

## When it is none of these

| Signal | Type |
|--------|------|
| Something that worked, or was specified, is wrong | Bug |
| Process, infrastructure, or documentation change that adds no product capability | Change card |
| Small product change that no open feature covers | Change card |
| Documentation or code debt: quality, not new capability | Tech debt |
| Not committed yet | Idea |
| One feature-sized capability filed as an epic | Feature under a related epic |
| One task filed as an epic or a feature | Task under an existing feature |
