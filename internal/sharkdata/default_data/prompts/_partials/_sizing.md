{{/* ===== Sizing Guidance =====
     The scale and the split policy live only in the included reference.
     Pass --size to shark create on EVERY new task, feature and epic.
*/}}
{{define "_sizing_scale"}}{{include: skills/assessment/references/work-item-sizing.md}}{{end}}

{{define "_sizing_task"}}REQUIRED: every task must carry a size. Pass --size on {{template "create_task" .}}, as points or as a label.

{{template "_sizing_scale"}}{{end}}

{{define "_sizing_feature"}}REQUIRED: every feature must carry a size. Pass --size on {{template "create_feature" .}}, as points or as a label.

{{template "_sizing_scale"}}{{end}}
