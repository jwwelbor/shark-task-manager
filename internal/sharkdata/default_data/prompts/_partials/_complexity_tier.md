{{/* The stored complexity tier. Research decides it; every later step reads it
     through this partial. Features that left research before the tier was stored
     fall back to the rigor in their report. */}}
{{define "_complexity_tier"}}{{if .complexity_tier}}Complexity tier: **{{.complexity_tier}}**, decided by research.{{else}}Complexity tier: not stored for this feature. Use `rigor` in its `research-report.md` (simple, standard or complex). If there is no report, treat the feature as STANDARD and say so in your final response.{{end}}{{end}}
