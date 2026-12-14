export const meta = {
  name: 'code-review',
  description: 'Multi-angle parallel code review: 6 specialist subagents read their angle prompts from the skill references directory, run in parallel, then a consolidator verifies and ranks findings into a compact PASS report or a detailed PASS-with-triage/FAIL report.',
  phases: [
    { title: 'Review', detail: 'Angles A–F run in parallel from .md prompt files' },
    { title: 'Consolidate', detail: 'Deduplicate, verify, triage, emit compact PASS or detailed PASS-with-triage/FAIL report' },
  ],
}

// ─── Args ────────────────────────────────────────────────────────────────────
// Required: diff_path, changed_files (array), project_root, skill_dir
// Optional scope metadata: changed_file_count, diff_shortstat, successor_delta
// Optional: task_spec_path, feature_prd_path, acceptance_criteria (array of {ac_id, text})

// Some hosts deliver `args` as a JSON-encoded string rather than a parsed
// object. Destructuring that string yields undefined for every field, which
// surfaces as a bogus "requires args.diff_path and args.skill_dir" error even
// though the caller passed them. Normalize before reading.
function normalizeInput(value) {
  return typeof value === 'string' ? JSON.parse(value) : value
}
const input = normalizeInput(args)

const { diff_path, base_commit, candidate_commit, candidate_tree, diff_sha256, repair_plan_sha256, changed_files, changed_file_count, diff_shortstat, project_root, skill_dir, coding_standards_path, task_spec_path, feature_prd_path, acceptance_criteria, entity_type, repair_context, effort } = input ?? {}

function requireScope() {
  if (!diff_path || !skill_dir || !candidate_commit || !candidate_tree || !diff_sha256) {
    throw new Error('review_workflow.js requires frozen diff, skill and candidate identity')
  }
}

function requireBugContext() {
  if (entity_type !== 'bug') return
  const fields = ['plan', 'plan_revision', 'research', 'coverage']
  if (!repair_context || !fields.every(k => typeof repair_context[k] === 'string' && repair_context[k].trim()) ||
      !/^sha256:[0-9a-f]{64}$/.test(repair_context.plan_revision) || repair_plan_sha256 !== repair_context.plan_revision.slice(7) ||
      !Array.isArray(repair_context.prior_findings)) {
    throw new Error('bug review requires accepted plan revision, research, coverage and prior findings context')
  }
}
requireScope()
requireBugContext()

// Effort flows from the /code-review <level> token (low|medium|high|xhigh|max).
// Higher effort = deeper per-angle reasoning and broader coverage. Undefined → inherit session effort.
function effectiveEffort() { return effort || undefined }
const reviewEffort = effectiveEffort()

function validGitPath(path) {
  // Unicode mode treats a valid surrogate pair as one scalar. An isolated
  // DC80–DCFF represents a Git filename byte under the wire contract.
  return typeof path === 'string' && !/[\0\uD800-\uDC7F\uDD00-\uDFFF]/u.test(path) &&
    path.split('/').every(part => part !== '' && part !== '.' && part !== '..')
}

const FINDING_OID = /^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$/

function gitTimeoutMs() {
  const raw = globalThis.process?.env?.SHARK_REVIEW_GIT_TIMEOUT
  if (raw === undefined) return {seconds: 120, ms: 120000, error: ''}
  if (typeof raw !== 'string' || !raw.trim()) {
    return {seconds: 0, ms: 0, error: 'SHARK_REVIEW_GIT_TIMEOUT must be a positive finite number'}
  }
  const seconds = Number(raw)
  if (!Number.isFinite(seconds) || seconds <= 0) {
    return {seconds: 0, ms: 0, error: 'SHARK_REVIEW_GIT_TIMEOUT must be a positive finite number'}
  }
  return {seconds, ms: Math.max(1, Math.ceil(seconds * 1000)), error: ''}
}

async function loadGitRunner() {
  if (input.git_runner_unavailable === true) return null
  try {
    return (await import('node:child_process')).spawnSync
  } catch (error) {
    if (error && ['ERR_MODULE_NOT_FOUND', 'ERR_UNKNOWN_BUILTIN_MODULE', 'MODULE_NOT_FOUND'].includes(error.code)) {
      return null
    }
    throw error
  }
}

function decodeWireGitPath(buf) {
  const text = buf.toString('utf8')
  if (Buffer.from(text, 'utf8').equals(buf)) return text
  const parts = []
  for (let i = 0; i < buf.length;) {
    const b = buf[i]
    if (b < 0x80) { parts.push(String.fromCodePoint(b)); i++; continue }
    const len = (b & 0xE0) === 0xC0 ? 2 : (b & 0xF0) === 0xE0 ? 3 : (b & 0xF8) === 0xF0 ? 4 : 0
    if (len && i + len <= buf.length) {
      const slice = buf.subarray(i, i + len)
      const decoded = slice.toString('utf8')
      if (Buffer.from(decoded, 'utf8').equals(slice)) { parts.push(decoded); i += len; continue }
    }
    parts.push(String.fromCodePoint(0xDC00 + b))
    i++
  }
  return parts.join('')
}

function listChangedFiles() {
  if (Array.isArray(changed_files) && changed_files.every(validGitPath)) return changed_files
  if (validGitPath(changed_files) && !changed_files.includes('\n')) return [changed_files]
  throw new Error('changed_files must be the captured JSON array of exact Git filenames')
}

async function successorRenameSources(delta) {
  const successorRoot = project_root || input.source?.source_root
  if (!successorRoot) return new Map()
  const startObj = delta && (delta.predecessor_tree || delta.predecessor_commit)
  const endObj = candidate_tree || candidate_commit
  if (!FINDING_OID.test(String(startObj || '')) || !FINDING_OID.test(String(endObj || ''))) {
    throw new Error('successor comparison identity unavailable for rename inspection')
  }
  const deadline = gitTimeoutMs()
  if (deadline.error) throw new Error(deadline.error)
  const spawnSync = await loadGitRunner()
  if (!spawnSync) throw new Error('git runner unavailable for successor rename inspection')
  const args = ['-c', 'core.fsmonitor=false', '-C', successorRoot, 'diff', '--no-ext-diff', '--name-status', '-z', '--find-renames', startObj, endObj]
  const res = spawnSync('git', args, {maxBuffer: 128 * 1024 * 1024, timeout: deadline.ms, killSignal: 'SIGKILL'})
  if (res.error || res.status !== 0 || !res.stdout) {
    const detail = res.error ? res.error.message : (res.stderr ? res.stderr.toString('utf8').trim() : `exit ${res.status}`)
    throw new Error(`unable to inspect successor rename history: ${detail || 'git diff failed'}`)
  }
  const raw = res.stdout, tokens = []
  if (raw.length > 0 && raw[raw.length - 1] !== 0) {
    throw new Error('invalid frozen rename status')
  }
  for (let offset = 0; offset < raw.length;) {
    const end = raw.indexOf(0, offset)
    if (end < 0) throw new Error('invalid frozen rename status')
    tokens.push(raw.subarray(offset, end))
    offset = end + 1
  }
  const renames = new Map()
  for (let i = 0; i < tokens.length;) {
    const status = tokens[i++].toString('ascii')
    if (i >= tokens.length) throw new Error('invalid frozen rename status')
    const first = decodeWireGitPath(tokens[i++])
    if (status.startsWith('R') || status.startsWith('C')) {
      if (i >= tokens.length) throw new Error('invalid frozen rename status')
      const destination = decodeWireGitPath(tokens[i++])
      if (status.startsWith('R')) renames.set(destination, first)
    }
  }
  return renames
}

async function resolveSuccessorChangedFiles() {
  const delta = input.successor_delta
  if (!delta) return []
  const rawExtra = delta.additional_predecessors
  if (rawExtra !== undefined && (!Array.isArray(rawExtra) || rawExtra.some(item => !item || typeof item !== 'object' || Array.isArray(item)))) {
    throw new Error('successor_delta.additional_predecessors must be an array of predecessor comparisons')
  }
  const entries = [delta, ...(rawExtra || [])]
  const seen = new Set(), ordered = []
  for (const entry of entries) {
    const raw = entry.changed_files === undefined ? [] : entry.changed_files
    if (!Array.isArray(raw) || !raw.every(validGitPath)) {
      throw new Error('successor_delta.changed_files must be an array of exact Git filenames')
    }
    const renames = await successorRenameSources(entry)
    for (const path of raw) {
      if (!seen.has(path)) { seen.add(path); ordered.push(path) }
    }
    for (const path of raw) {
      const source = renames.get(path)
      if (source && !seen.has(source)) { seen.add(source); ordered.push(source) }
    }
  }
  return ordered
}

function listSuccessorOnlyFiles(manifest, changed) {
  if (!input.successor_delta) return []
  const inManifest = new Set(manifest)
  return [...new Set(changed.filter(path => !inManifest.has(path)))]
}
let changedFiles, effectiveSuccessorChangedFiles, successorOnlyFiles
try {
  changedFiles = listChangedFiles()
  effectiveSuccessorChangedFiles = await resolveSuccessorChangedFiles()
  successorOnlyFiles = listSuccessorOnlyFiles(changedFiles, effectiveSuccessorChangedFiles)
} catch (error) {
  return {report: `INCOMPLETE: ${error.message}.`, runner_mode: 'incomplete', specialists_completed: 0,
    consolidator_completed: false, angle_results: null}
}
const fileList = JSON.stringify(changedFiles)
let comparisonContext = `- BASE_COMMIT: ${base_commit || '(not provided)'}`
if (input.successor_delta) {
  comparisonContext += `\n- SUCCESSOR_DELTA: ${JSON.stringify(input.successor_delta)}
Inspect changes from predecessor_commit and every entry in additional_predecessors to CANDIDATE_COMMIT and trace their effects, including inputs restored to baseline. Credit for prior work requires independent verification.`
}
// The parent preview is advisory. Admission independently checks every unit.
let preview = input.review_preview
const binding = input.capture_binding
const invalidPreview = (input.review_preview_required === true && !preview) || (preview && (!binding || !binding.run_id || !binding.scope_digest || preview.run_id !== binding.run_id || preview.scope_digest !== binding.scope_digest || preview.candidate_commit !== candidate_commit || preview.candidate_tree !== candidate_tree ||
    !preview.carry_units || typeof preview.carry_units !== 'object' || Array.isArray(preview.carry_units) ||
    Object.values(preview.carry_units).some(units => !Array.isArray(units) ||
      units.some(unit => !unit || typeof unit !== 'object' || Array.isArray(unit) || !validGitPath(unit.path)))))
if (invalidPreview) preview = null
const assignments = input.review_assignments
function validAssignments() {
  if (!preview || !binding || !assignments || assignments.run_id !== binding.run_id || assignments.scope_digest !== binding.scope_digest || !assignments.angles) return false
  if ((preview.successor_only_paths !== undefined && JSON.stringify(preview.successor_only_paths) !== JSON.stringify(successorOnlyFiles)) ||
      (preview.successor_only_count !== undefined && preview.successor_only_count !== successorOnlyFiles.length)) {
    return false
  }
  const extraComparisons = input.successor_delta?.additional_predecessors || []
  return Array.from('abcdef').every(label => {
    const item = assignments.angles[label], carry = new Set((preview.carry_units[label] || []).map(unit => unit.path))
    const expected = changedFiles.filter(path => !carry.has(path))
    const delta = input.successor_delta?.changed_files || []
    const validExtra = extraComparisons.length === 0
      ? (item?.additional_delta_diffs === undefined || (Array.isArray(item.additional_delta_diffs) && item.additional_delta_diffs.length === 0))
      : Array.isArray(item?.additional_delta_diffs) && item.additional_delta_diffs.length === extraComparisons.length &&
        extraComparisons.every((extra, idx) => {
          const entry = item.additional_delta_diffs[idx]
          return entry && entry.predecessor_commit === (extra.predecessor_commit || candidate_commit) &&
            JSON.stringify(entry.delta_paths) === JSON.stringify(extra.changed_files || []) &&
            Array.isArray(entry.delta_context_paths) && entry.delta_context_paths.every(validGitPath) &&
            typeof entry.delta_diff_path === 'string' && /^[0-9a-f]{64}$/.test(entry.delta_diff_sha256)
        })
    return item && Array.isArray(item.fresh_paths) && JSON.stringify(item.fresh_paths) === JSON.stringify(expected) &&
      Array.isArray(item.delta_paths) && JSON.stringify(item.delta_paths) === JSON.stringify(delta) &&
      (item.successor_only_paths === undefined || JSON.stringify(item.successor_only_paths) === JSON.stringify(successorOnlyFiles)) &&
      Array.isArray(item.base_context_paths) && item.base_context_paths.every(validGitPath) &&
      Array.isArray(item.delta_context_paths) && item.delta_context_paths.every(validGitPath) &&
      typeof item.base_diff_path === 'string' && /^[0-9a-f]{64}$/.test(item.base_diff_sha256) &&
      typeof item.delta_diff_path === 'string' && /^[0-9a-f]{64}$/.test(item.delta_diff_sha256) && validExtra
  })
}
const assigned = validAssignments()
if (preview && !assigned) preview = null
const legacyCarryUnits = !input.review_preview && !input.review_preview_required && Array.isArray(input.carry_units) ? input.carry_units : []
function angleCarryUnits(label) {
  if (!preview) return legacyCarryUnits
  const units = preview.carry_units[label]
  if (units == null) return []
  if (!Array.isArray(units)) throw new Error('invalid parent preview angle units')
  return units
}
function withCarriedUnits(result, index) {
  const units = angleCarryUnits('abcdef'[index])
  if (units.length === 0 || !result || typeof result !== 'object') return result
  const fresh = new Set(Array.isArray(result.reviewed_files) ? result.reviewed_files : [])
  return {...result, carried_units: units.filter(unit => !fresh.has(unit.path))}
}
function scopeDescription() {
  return {count: changed_file_count || changedFiles.length, line: `- DIFF_SHORTSTAT: ${diff_shortstat || '(not provided)'}`}
}
const {count: changedFileCount, line: diffScopeLine} = scopeDescription()
const refsDir = `${skill_dir}/references`

const packetVersion = entity_type === 'bug' ? 3 : 2
const FINDING_SCHEMA = {
  type: 'object',
  properties: {
    review_contract_version: {type: 'integer', enum: [packetVersion]},
    candidate_identity: {
      type: 'object',
      properties: {commit: {type: 'string'}, tree: {type: 'string'}, diff_sha256: {type: 'string'}, repair_plan_sha256: {type: 'string'}},
      required: ['commit', 'tree', 'diff_sha256'],
    },
    findings: {
      type: 'array',
      items: {
        type: 'object',
        properties: {
          file:      { type: 'string' },
          related_files: {type: 'array', items: {type: 'string'}},
          line:      { type: 'integer' },
          severity:  { type: 'string', enum: ['blocker', 'non-blocker'] },
          rule:      { type: 'string' },
          summary:   { type: 'string' },
          diagnosis: { type: 'string' },
          impact:    { type: 'string', minLength: 1 },
          evidence:  { type: 'string' },
          correction:{ type: 'string' },
        },
        required: ['file', 'line', 'severity', 'rule', 'summary', 'diagnosis', 'impact', 'evidence', ...(packetVersion === 3 ? ['related_files'] : [])],
      },
    },
    reviewed_files: {
      type: 'array',
      items: { type: 'string' },
    },
    cross_file_fresh: {type: 'boolean'},
  },
  required: ['review_contract_version', 'candidate_identity', 'findings', 'reviewed_files'],
}

const CONSOLIDATION_SCHEMA = {
  type: 'object',
  properties: {
    report: {type: 'string'},
    decisions: {
      type: 'object',
      properties: {
        review_contract_version: {type: 'integer', enum: [packetVersion]},
        candidate_identity: FINDING_SCHEMA.properties.candidate_identity,
        reviewed_files: FINDING_SCHEMA.properties.reviewed_files,
        discoveries: {type: 'array', items: {
          type: 'object',
          properties: {angle: {type: 'string'}, file: {type: 'string'}, start_line: {type: 'integer'}, end_line: {type: 'integer'}, observation: {type: 'string'}},
          required: ['angle', 'file', 'start_line', 'end_line', 'observation'],
        }},
        findings: {type: 'array', items: {
          type: 'object',
          properties: {
            file: {type: 'string'}, related_files: {type: 'array', items: {type: 'string'}}, line: {type: 'integer'}, severity: {type: 'string'},
            rule: {type: 'string'}, summary: {type: 'string'}, diagnosis: {type: 'string'}, impact: {type: 'string', minLength: 1}, evidence: {type: 'string', minLength: 1}, disposition: {type: 'string'}, reason: {type: 'string'}, finding_id: {type: 'string'}, origin: {type: 'string', enum: [...'abcdef', 'consolidator']},
          },
          required: ['file', 'line', 'severity', 'rule', 'summary', 'diagnosis', 'impact', 'evidence', 'disposition', 'reason', ...(packetVersion === 3 ? ['related_files'] : [])],
        }},
      },
      required: ['review_contract_version', 'candidate_identity', 'findings'],
    },
  },
  required: ['report', 'decisions'],
}

const SITE_SCHEMA = {
  type: 'object',
  properties: {
    candidate_identity: FINDING_SCHEMA.properties.candidate_identity,
    site_inspection: {
      type: 'object',
      properties: {file: {type: 'string'}, start_line: {type: 'integer'}, end_line: {type: 'integer'}, observation: {type: 'string'}},
      required: ['file', 'start_line', 'end_line', 'observation'],
    },
  },
  required: ['candidate_identity', 'site_inspection'],
}
const ANGLE_FILES = {a: 'angle-a-bugs.md', b: 'angle-b-behavior.md', c: 'angle-c-sibling.md', d: 'angle-d-cleanup.md', e: 'angle-e-tests.md', f: 'angle-f-standards.md'}

// ─── Angle preamble builder ───────────────────────────────────────────────────
// Each agent reads its .md prompt file from skill_dir/references/, then executes
// using the values provided here. The .md files use DIFF_PATH / CHANGED_FILES /
// PROJECT_ROOT as descriptive placeholders; agents substitute from this context.

function preamble(angleFile, extraContext, label) {
  const assignment = assigned ? assignments.angles[label] : null
  const paths = assignment ? assignment.fresh_paths : changedFiles
  const angleDiff = assignment ? assignment.base_diff_path : diff_path
  const extraDeltaDiff = assignment?.additional_delta_diffs?.length
    ? `- ADDITIONAL_SUCCESSOR_DIFFS: ${JSON.stringify(assignment.additional_delta_diffs)}\n`
    : ''
  const deltaDiff = assignment ? `- ASSIGNED_DIFF_SHA256: ${assignment.base_diff_sha256}\n- SUCCESSOR_DIFF_PATH: ${assignment.delta_diff_path}\n- SUCCESSOR_DIFF_SHA256: ${assignment.delta_diff_sha256}\n- BASE_CONTEXT_PATHS: ${JSON.stringify(assignment.base_context_paths)}\n- SUCCESSOR_CONTEXT_PATHS: ${JSON.stringify(assignment.delta_context_paths)}\n${extraDeltaDiff}DIFF_SHA256 below identifies the complete frozen candidate diff; ASSIGNED_DIFF_SHA256 identifies this angle's filtered patch. Inspect every successor patch, original context paths, and their removed content when tracing changes.\n` : ''
  const standardsLine = coding_standards_path
    ? `- CODING_STANDARDS_PATH: ${coding_standards_path}  ← read this for any standards citation`
    : `- CODING_STANDARDS_PATH: (not found — do not claim standards violations; retain only independently evidenced impact)`
  const successorOnlyLine = input.successor_delta
    ? `- SUCCESSOR_ONLY_COUNT: ${successorOnlyFiles.length}\n- SUCCESSOR_ONLY_PATHS:\n${JSON.stringify(successorOnlyFiles)}\n`
    : ''
  return `CONTEXT (substitute these wherever the instructions say the placeholder name):
- DIFF_PATH:      ${angleDiff}
${deltaDiff}${successorOnlyLine}
${comparisonContext}
- CANDIDATE_COMMIT: ${candidate_commit}
- CANDIDATE_TREE: ${candidate_tree}
- DIFF_SHA256: ${diff_sha256}
- CHANGED_FILE_COUNT: ${paths.length}
- CHANGED_FILES:
${JSON.stringify(paths)}
- PROJECT_ROOT:   ${project_root || '.'}
${diffScopeLine}
${standardsLine}
REVIEW_CONTRACT_VERSION: ${packetVersion}. Each finding must include impact: an affected user/caller, behavior, invariant, documented standard or maintenance operation, plus its concrete consequence and evidence. Omit preference-only comments. Preserve original blocker and refuting evidence when withdrawn; an authorized stylistic downgrade is report-only with zero edits and zero tracker writes.
${extraContext || ''}

Your detailed review instructions are in: ${refsDir}/${angleFile}

Read that file completely. Also read the canonical portable craft criteria via shark skill get quality workflows/review-code.md and shark skill get quality context/craft-rubric.md (or the corresponding extracted bundle files), and apply them within your angle. Then execute the review substituting the CONTEXT values above.
Set review_contract_version to ${packetVersion}. ${packetVersion === 3 ? 'For each finding include related_files: [] for a known single-file impact or every additional repository-relative impacted path.' : ''} Return ONLY a JSON object with candidate_identity {commit, tree, diff_sha256${entity_type === 'bug' ? ', repair_plan_sha256 (the 64 hex characters in the accepted plan revision)' : ''}}, a findings array and a reviewed_files array of every changed file in CHANGED_FILES${successorOnlyFiles.length ? ' and SUCCESSOR_ONLY_PATHS' : ''} you actually opened or inspected. Set cross_file_fresh to true only when you completed the fresh cross-file inspection. No other text.`
}

// ─── Phase 1: Parallel review angles ────────────────────────────────────────

phase('Review')

function buildSpecContext() {
  const acContext = acceptance_criteria && acceptance_criteria.length
    ? `- ACCEPTANCE_CRITERIA:\n${acceptance_criteria.map(ac => `  [${ac.ac_id}] ${ac.text}`).join('\n')}`
    : ''
  return [
    task_spec_path ? `- TASK_SPEC_PATH: ${task_spec_path}` : '',
    feature_prd_path ? `- FEATURE_PRD_PATH: ${feature_prd_path}` : '',
    acContext,
    repair_context ? `- REPAIR_CONTEXT (accepted plan revision, research, coverage and prior findings):\n${JSON.stringify(repair_context, null, 2)}` : '',
  ].filter(Boolean).join('\n')
}
const specContext = buildSpecContext()

let angleResults
try {
  angleResults = await parallel([
  () => agent(preamble('angle-a-bugs.md', specContext, 'a'),                          { label: 'A: bugs + caller chains',  phase: 'Review', schema: FINDING_SCHEMA, effort: reviewEffort }),
  () => agent(preamble('angle-b-behavior.md', specContext, 'b'),                      { label: 'B: removed behavior + SOLID', phase: 'Review', schema: FINDING_SCHEMA, effort: reviewEffort }),
  () => agent(preamble('angle-c-sibling.md', specContext, 'c'),                       { label: 'C: cross-file + sibling',  phase: 'Review', schema: FINDING_SCHEMA, effort: reviewEffort }),
  () => agent(preamble('angle-d-cleanup.md', specContext, 'd'),                       { label: 'D: reuse + complexity',    phase: 'Review', schema: FINDING_SCHEMA, effort: reviewEffort }),
  () => agent(preamble('angle-e-tests.md', specContext, 'e'),            { label: 'E: tests + counter-factual', phase: 'Review', schema: FINDING_SCHEMA, effort: reviewEffort }),
  () => agent(preamble('angle-f-standards.md', specContext, 'f'),                     { label: 'F: standards crosswalk',   phase: 'Review', schema: FINDING_SCHEMA, effort: reviewEffort }),
  ])
} catch (error) {
  return {report: `INCOMPLETE: specialist dispatch failed: ${String(error)}`, runner_mode: "incomplete", specialists_completed: "unknown", consolidator_completed: false, angle_results: null}
}

function validIdentity(identity) {
  return identity && identity.commit === candidate_commit && identity.tree === candidate_tree &&
    identity.diff_sha256 === diff_sha256 && (entity_type !== 'bug' || identity.repair_plan_sha256 === repair_plan_sha256)
}

function validFinding(f, version) {
  if (version === 3 && (!validGitPath(f?.file) || !Array.isArray(f?.related_files) ||
      !f.related_files.every(validGitPath) || new Set(f.related_files).size !== f.related_files.length)) return false
  return f && typeof f.file === 'string' && f.file.length > 0 && Number.isInteger(f.line) && f.line > 0 &&
    ['blocker', 'non-blocker'].includes(f.severity) &&
    ['rule', 'summary', 'diagnosis', 'impact', 'evidence'].every(k => typeof f[k] === 'string' && f[k].trim().length > 0)
}

// A malformed declaration never hides a path obligation: every error and every
// path left uninspected is reported together.
function fileCoverageError(files, extraRequired = []) {
  const declared = Array.isArray(files) ? files : []
  const errors = Array.isArray(files) ? [] : ['missing reviewed_files declaration']
  for (const file of declared) {
    if (!validGitPath(file)) errors.push('invalid reviewed path ' + JSON.stringify(file))
  }
  const inspected = new Set(declared)
  const missing = [...changedFiles, ...extraRequired].filter(file => !inspected.has(file))
  if (missing.length) errors.push('missing required paths ' + JSON.stringify(missing))
  return errors.join('; ')
}

const CREDIT_DIGEST = /^[0-9a-f]{64}$/

function carriedUnitError(unit, delta, manifest, changed) {
  if (!unit || ![1, 2].includes(unit.version) || unit.obligation !== 'file_local') return 'unsupported credit version or obligation'
  if (unit.dynamic_lookup !== false || !Array.isArray(unit.inputs)) return 'a closed input list without dynamic lookup is required'
  if (unit.predecessor_commit !== delta.predecessor_commit || !unit.predecessor_run_id || !CREDIT_DIGEST.test(String(unit.predecessor_operation_digest))) {
    return 'predecessor identity does not match the captured successor delta'
  }
  if (!manifest.has(unit.path) || changed.has(unit.path)) return 'path is outside the manifest or changed since the predecessor'
  if (unit.inputs.some(input => changed.has(input))) return 'declared input changed since the predecessor'
  return ''
}

// Without carried units the full manifest must be inspected fresh. With them,
// fresh files plus structurally valid file-local units must cover it. The
// parent verifies receipts, tree entries and history at admission.
function angleCoverageError(result) {
  const units = result?.carried_units
  if (!Array.isArray(units) || units.length === 0) return fileCoverageError(result?.reviewed_files, successorOnlyFiles)
  const delta = input.successor_delta
  if (!delta) return ['carried units require a captured successor delta', fileCoverageError(result.reviewed_files, successorOnlyFiles)].filter(Boolean).join('; ')
  const errors = result.cross_file_fresh === true ? [] : ['carried units require a fresh cross-file inspection declaration']
  const manifest = new Set(changedFiles), changed = new Set(effectiveSuccessorChangedFiles), carried = new Set()
  for (const unit of units) {
    const error = carriedUnitError(unit, delta, manifest, changed) || (carried.has(unit.path) ? 'carried unit is duplicated' : '')
    if (error) errors.push(error)
    else carried.add(unit.path)
  }
  return errors.concat(freshCoverageErrors(result.reviewed_files, carried)).join('; ')
}

function freshCoverageErrors(files, carried) {
  const declared = Array.isArray(files) ? files : []
  const errors = Array.isArray(files) && declared.every(validGitPath) ? [] : ['missing reviewed_files declaration']
  if (declared.some(file => carried.has(file))) errors.push('path is both fresh and carried')
  const fresh = new Set(declared)
  const missing = changedFiles.filter(file => !fresh.has(file) && !carried.has(file))
    .concat(successorOnlyFiles.filter(file => !fresh.has(file)))
  if (missing.length) errors.push('incomplete reviewed_files coverage ' + JSON.stringify(missing))
  return errors
}

function angleError(result) {
  const errors = []
  if (![2, 3].includes(result?.review_contract_version)) errors.push('missing or unsupported review contract version')
  if (!validIdentity(result?.candidate_identity)) errors.push('missing or incorrect candidate identity')
  if (!Array.isArray(result?.findings) || !result.findings.every(f => validFinding(f, result.review_contract_version))) errors.push('malformed findings')
  return errors.concat(angleCoverageError(result) || []).join('; ')
}

function wirePathHex(value) {
  const bytes = []
  for (const ch of value) {
    const code = ch.codePointAt(0)
    if (code >= 0xDC80 && code <= 0xDCFF) bytes.push(code & 0xFF)
    else bytes.push(...Buffer.from(ch, 'utf8'))
  }
  return Buffer.from(bytes).toString('hex')
}

function findingScopeTrees() {
  if (!FINDING_OID.test(String(candidate_tree || ''))) return null
  const trees = [candidate_tree]
  if (base_commit != null) {
    if (!FINDING_OID.test(String(base_commit))) return null
    if (!trees.includes(base_commit)) trees.push(base_commit)
  }
  if (input.successor_delta !== undefined) {
    const delta = input.successor_delta
    const entries = delta && typeof delta === 'object' ? [delta, ...(Array.isArray(delta.additional_predecessors) ? delta.additional_predecessors : [])] : []
    if (!entries.length) return null
    for (const entry of entries) {
      const pred = entry && (entry.predecessor_tree || entry.predecessor_commit)
      if (!FINDING_OID.test(String(pred || ''))) return null
      if (!trees.includes(pred)) trees.push(pred)
    }
  }
  return trees
}

function gitSubprocessError(res, deadline, tree) {
  if (res.error) {
    if (res.error.code === 'ETIMEDOUT') return `git ls-tree timed out after ${deadline.seconds}s on ${tree}`
    if (res.error.code === 'ENOENT') return 'git executable is unavailable for finding scope resolution'
    if (res.error.code === 'ENOBUFS') return `git ls-tree output exceeded buffer limit on ${tree}`
    return `git ls-tree failed to execute on ${tree}: ${res.error.code || res.error.message}`
  }
  if (res.status === 0) return ''
  const stderr = res.stderr ? res.stderr.toString('utf8').trim() : ''
  const firstLine = stderr ? stderr.split(/\r?\n/, 1)[0].slice(0, 160) : ''
  const sig = res.signal ? ` (${res.signal})` : ''
  return `git ls-tree exited ${res.status}${sig} on ${tree}${firstLine ? `: ${firstLine}` : ''}`
}

const boundTreeCache = new Map()

function readBoundTreeEntries(spawnSync, repo, tree) {
  if (boundTreeCache.has(tree)) return boundTreeCache.get(tree)
  const deadline = gitTimeoutMs()
  if (deadline.error) {
    const failed = {present: null, error: deadline.error}
    boundTreeCache.set(tree, failed)
    return failed
  }
  const args = ['-c', 'core.fsmonitor=false', '-C', repo, 'ls-tree', '-rz', '--full-tree', tree]
  const res = spawnSync('git', args, {maxBuffer: 128 * 1024 * 1024, timeout: deadline.ms, killSignal: 'SIGKILL'})
  const err = gitSubprocessError(res, deadline, tree)
  if (err) {
    const failed = {present: null, error: err}
    boundTreeCache.set(tree, failed)
    return failed
  }
  const raw = res.stdout || Buffer.alloc(0)
  const present = new Set()
  let offset = 0
  while (offset < raw.length) {
    const end = raw.indexOf(0, offset)
    if (end < 0) {
      const failed = {present: null, error: 'invalid tree entry in bound Git tree ' + tree}
      boundTreeCache.set(tree, failed)
      return failed
    }
    const record = raw.subarray(offset, end)
    const tab = record.indexOf(9)
    if (tab < 0 || tab === record.length - 1) {
      const failed = {present: null, error: 'invalid tree entry in bound Git tree ' + tree}
      boundTreeCache.set(tree, failed)
      return failed
    }
    present.add(record.subarray(tab + 1).toString('hex'))
    offset = end + 1
  }
  const cached = {present, error: ''}
  boundTreeCache.set(tree, cached)
  return cached
}

async function resolveBoundFindingPaths(findings) {
  const unique = [...new Set(findings.flatMap(f => [f.file, ...(f.related_files || [])]))].sort()
  if (!unique.length) return ''
  const spawnSync = await loadGitRunner()
  if (!spawnSync) return 'native Git execution is unavailable to verify finding paths'
  const trees = findingScopeTrees()
  if (!trees) return 'unresolvable finding scope identity'
  const repo = project_root || '.'
  let unresolved = unique.map(path => ({path, hex: wirePathHex(path)}))
  for (const tree of trees) {
    if (!unresolved.length) return ''
    const {present, error} = readBoundTreeEntries(spawnSync, repo, tree)
    if (error) return error
    unresolved = unresolved.filter(item => !present.has(item.hex))
  }
  return unresolved.length ? 'unresolvable finding path ' + JSON.stringify(unresolved[0].path) : ''
}

if (!Array.isArray(angleResults)) {
  return {report: 'INCOMPLETE: specialist dispatch returned no result vector.', runner_mode: 'incomplete',
    specialists_completed: 'unknown', consolidator_completed: false, angle_results: null}
}
angleResults = angleResults.map(withCarriedUnits)
const retainedAngles = {}
const errors = []
let completed = 0
for (const [index, label] of Array.from('abcdef').entries()) {
  const result = angleResults[index]
  if (result != null) retainedAngles[label] = result
  let error = angleError(result)
  if (!error && result.review_contract_version === 3 && result.findings.length) {
    error = await resolveBoundFindingPaths(result.findings)
  }
  if (error) errors.push(`angle ${label}: ${error}`)
  else completed++
}
if (new Set(angleResults.filter(Boolean).map(x => x.review_contract_version)).size > 1) errors.push('angle review contract versions differ')
if (completed !== 6 || angleResults.length !== 6 || errors.length) {
  return {report: `INCOMPLETE: ${completed} of 6 specialist results were valid; consolidation was not run. ${errors.join(' ')}`,
    runner_mode: 'incomplete', specialists_completed: completed, consolidator_completed: false, angle_results: retainedAngles}
}

const allFindings = Object.entries(retainedAngles).flatMap(([origin, packet]) =>
  packet.findings.map(finding => ({...finding, origin})))

log(`Collected ${allFindings.length} candidate findings across angles A–F`)

// ─── Phase 2: Consolidate ────────────────────────────────────────────────────

phase('Consolidate')

function makeConsolidatorPreamble() {
  return `CONTEXT:
- EVIDENCE_MODE: canonical-six-angle
- SPECIALISTS_COMPLETED: 6
- CONSOLIDATOR_COMPLETED: true
${comparisonContext}
- CANDIDATE_COMMIT: ${candidate_commit}
- CANDIDATE_TREE: ${candidate_tree}
- DIFF_SHA256: ${diff_sha256}
- DIFF_PATH:      ${diff_path}
- CHANGED_FILE_COUNT: ${changedFileCount}
- CHANGED_FILES:
${fileList}
${input.successor_delta ? `- SUCCESSOR_ONLY_COUNT: ${successorOnlyFiles.length}\n- SUCCESSOR_ONLY_PATHS:\n${JSON.stringify(successorOnlyFiles)}\n` : ''}- ANGLE_RESULTS:
${JSON.stringify(retainedAngles, null, 2)}
- PROJECT_ROOT:   ${project_root || '.'}
${diffScopeLine}
${specContext}

Your detailed consolidation instructions are in: ${refsDir}/consolidator.md

Read that file completely, then execute the consolidation and produce the compact-or-detailed markdown report it specifies.
Set review_contract_version to ${packetVersion}. ${packetVersion === 3 ? 'Copy each finding\'s exact related_files array; use [] only for known single-file impact. Give consolidator decisions a unique finding_id too, so the caller can link GateResult findings to them.' : ''} Return one JSON object with "report" (the Markdown report) and "decisions" (an object containing candidate_identity and findings). Each decision must include file, positive integer line, severity, rule, summary, diagnosis, impact, supporting evidence, disposition, and a nonempty reason. Give each specialist decision a unique finding_id, its lowercase originating angle in origin, and the original evidence. Mark new consolidator findings with origin "consolidator". Every raw finding must have its own matching decision; use disposition "refuted" only when evidence disproves it. If the report uses a FINDING_DETAIL footer, its F-number must match the retained decision's finding_id and its severity and disposition must match. A clean PASS cannot retain an unrefuted finding. Use an empty findings array only when no findings exist. The candidate_identity must include commit, tree, diff_sha256${entity_type === 'bug' ? ', and repair_plan_sha256' : ''}.`
}
const consolidatorPreamble = makeConsolidatorPreamble()

let consolidation
try {
  consolidation = await agent(consolidatorPreamble, { label: 'consolidator', phase: 'Consolidate', schema: CONSOLIDATION_SCHEMA, effort: reviewEffort })
} catch (error) {
  return {report: `INCOMPLETE: consolidation failed: ${String(error)}`, runner_mode: 'incomplete', specialists_completed: completed, consolidator_completed: false, angle_results: retainedAngles}
}
function consolidationFields(value) {
  return {report: value && value.report, decisions: value && value.decisions}
}
const {report, decisions} = consolidationFields(consolidation)

function validDecision(f, version) {
  return validFinding(f, version) && ['disposition', 'reason'].every(k => typeof f[k] === 'string' && f[k].trim().length > 0) &&
    (f.severity !== 'nit' || f.disposition === 'report-only') &&
    !(f.severity === 'blocker' && f.disposition === 'refuted' && /\bnot\s+refuted\b/i.test(f.reason))
}

function findingKey(f) {
  return JSON.stringify([f.file, f.line, f.rule, f.summary, f.diagnosis])
}

function validDecisionSet(value) {
  if (!value || ![2, 3].includes(value.review_contract_version) || !validIdentity(value.candidate_identity) || !Array.isArray(value.findings)) return false
  if (value.reviewed_files !== undefined && fileCoverageError(value.reviewed_files)) return false
  return value.findings.every(f => validDecision(f, value.review_contract_version))
}

function validReport(body) {
  if (typeof body !== 'string' || Array.from(body.trim()).length < 80) return false
  if (/\b(?:current|this|the[ \t]+current)[ \t]+(?:review|report|assessment|inspection)[ \t]+(?:(?:is|was|did|has|remains)[ \t]+)*(?:(?:still[ \t]+)?unfinished|not[ \t]+(?:yet[ \t]+)?(?:finish|finished|complete|completed)|failed[ \t]+to[ \t]+finish|only[ \t]+partially[ \t]+complete|did_not_finish)\b/i.test(body)) return false
  const lines = body.replace(/\r\n/g, '\n').split('\n')
  const historical = /^HISTORICAL_REVIEW_STATUS:[ \t]*DID_NOT_FINISH[ \t]*$/i
  const finding = /^FINDING_DETAIL:[ \t]*INCOMPLETE (VALIDATION|PRODUCT BEHAVIOR)[ \t]*\|[ \t]*(F-[1-9][0-9]*)[ \t]*\|[ \t]*(blocker|non-blocker|nit)[ \t]*\|[ \t]*([a-z0-9_-]+)[ \t]*$/i
  const currentFields = lines.filter(line => /\bCURRENT_REVIEW_STATUS\b/i.test(line))
  if (currentFields.length && (currentFields.length !== 1 || !/^CURRENT_REVIEW_STATUS:[ \t]*COMPLETE[ \t]*$/i.test(currentFields[0]))) return false
  const special = lines.flatMap((line, i) => historical.test(line) || finding.test(line) ? [i] : [])
  if (special.length && (currentFields.length !== 1 || lines.slice(special[0]).some(line => line.trim() && !historical.test(line) && !finding.test(line)))) return false
  if (lines.filter(line => historical.test(line)).length > 1) return false
  if (lines.some(line => /\bINCOMPLETE\b/i.test(line) && !finding.test(line))) return false
  return /\b(scope|coverage)\b/i.test(body) && /\b(findings|defects)\b/i.test(body)
}

function reportVerdict(body) {
  const matches = [...body.matchAll(/\bVERDICT[\t\n\v\f\r ]*:?[\t\n\v\f\r ]*\*{0,2}[\t\n\v\f\r ]*:?[\t\n\v\f\r ]*(PASS(?:-with-triage)?|FAIL)\b/gi)]
  if (!matches.length || matches.some(match => match[1].toUpperCase() !== matches[0][1].toUpperCase())) return null
  return matches[0][1].toUpperCase()
}

const specialistOrigins = [...'abcdef']

function decisionKey(site, origin, evidence) {
  return JSON.stringify([site, origin, specialistOrigins.includes(origin) ? evidence : ''])
}

function indexDecision(decision, remaining, ids) {
  const {origin = '', finding_id: id} = decision
  const location = JSON.stringify(decision.file) + ':' + decision.line
  if (!['', 'consolidator', ...specialistOrigins].includes(origin)) return 'invalid decision origin at ' + location
  if (specialistOrigins.includes(origin) && !(typeof id === 'string' && id.trim())) return 'angle ' + origin + ' requires a finding_id at ' + location
  if (id !== undefined) {
    if (typeof id !== 'string' || !id.trim() || ids.has(id)) return 'invalid or duplicate finding_id ' + id
    ids.add(id)
  }
  const key = decisionKey(findingKey(decision), origin, decision.evidence)
  if (remaining.has(key)) return 'duplicate decision for angle ' + origin + ' at ' + location
  remaining.set(key, decision)
  return ''
}

function matchObservation(finding, remaining, uniqueSite, verdict, version) {
  const site = findingKey(finding)
  let key = decisionKey(site, finding.origin, finding.evidence)
  if (!remaining.has(key) && uniqueSite) key = decisionKey(site, '', '')
  const decision = remaining.get(key)
  if (!decision || decision.evidence !== finding.evidence) {
    return 'angle ' + finding.origin + ' has no matching decision for its observation at ' + JSON.stringify(finding.file) + ':' + finding.line
  }
  if (version === 3 && (finding.related_files.length !== decision.related_files.length || finding.related_files.some(p => !decision.related_files.includes(p)))) return 'raw and consolidated finding scope differ'
  remaining.delete(key)
  if (verdict.startsWith('PASS') && finding.severity === 'blocker') {
    const resolved = decision.severity === 'blocker' ? decision.disposition === 'refuted' :
      verdict === 'PASS-WITH-TRIAGE' && decision.disposition !== 'refuted'
    if (!resolved) return 'unresolved blocker for angle ' + finding.origin
  }
  return ''
}

function sourceDecisionError(values, raw, verdict, version) {
  const counts = new Map()
  for (const finding of raw) {
    const site = findingKey(finding)
    counts.set(site, (counts.get(site) || 0) + 1)
  }
  const remaining = new Map()
  const ids = new Set()
  for (const decision of values) {
    const error = indexDecision(decision, remaining, ids)
    if (error) return error
  }
  for (const finding of raw) {
    const error = matchObservation(finding, remaining, counts.get(findingKey(finding)) === 1, verdict, version)
    if (error) return error
  }
  for (const decision of remaining.values()) {
    if (!decision.origin && counts.has(findingKey(decision))) return 'ambiguous extra decision at ' + JSON.stringify(decision.file) + ':' + decision.line
    if (specialistOrigins.includes(decision.origin)) return 'angle ' + decision.origin + ' has no observation for ' + decision.finding_id
  }
  return ''
}

function passingDecisions(verdict, values) {
  if (!verdict.startsWith('PASS')) return true
  if (values.some(f => f.severity === 'blocker' && f.disposition !== 'refuted')) return false
  if (verdict === 'PASS-WITH-TRIAGE') return values.some(f => !['excluded', 'refuted'].includes(f.disposition))
  return !values.some(f => f.disposition !== 'refuted')
}

function contradictoryReport(body, verdict) {
  if (!verdict.startsWith('PASS')) return false
  const normalized = body.toLowerCase().replaceAll('no blockers remain', '').replaceAll('no unresolved blockers', '')
  return /\bnot\s+refuted\b|\bblockers?\s+remain\b|\bunresolved\s+blockers?\b/.test(normalized)
}

function validConsolidation(body, value) {
  if (!validReport(body) || !validDecisionSet(value)) return false
  const verdict = reportVerdict(body)
  const markers = [...body.matchAll(/^FINDING_DETAIL:[ \t]*INCOMPLETE (VALIDATION|PRODUCT BEHAVIOR)[ \t]*\|[ \t]*(F-[1-9][0-9]*)[ \t]*\|[ \t]*(blocker|non-blocker|nit)[ \t]*\|[ \t]*([a-z0-9_-]+)[ \t]*$/gim)]
  if (new Set(markers.map(marker => marker[2])).size !== markers.length) return false
  for (const marker of markers) {
    const related = value.findings.filter(f => f.finding_id === marker[2])
    if (verdict === 'PASS' || related.length !== 1 || related[0].severity !== marker[3].toLowerCase() || related[0].disposition !== marker[4].toLowerCase() || related[0].disposition === 'refuted') return false
  }
  return verdict && !contradictoryReport(body, verdict) && passingDecisions(verdict, value.findings)
}

// Returns why a consolidation cannot be accepted, or an empty string.
function consolidationProblem(body, value, raw) {
  if (value && value.review_contract_version !== angleResults[0].review_contract_version) return 'angle and decision review contract versions differ'
  if (!validConsolidation(body, value)) {
    const coverage = value && Object.hasOwn(value, 'reviewed_files') && fileCoverageError(value.reviewed_files)
    return coverage || 'missing or malformed report.'
  }
  return sourceDecisionError(value.findings, raw, reportVerdict(body), value.review_contract_version)
}

function incomplete(reason, extra) {
  return {report: `INCOMPLETE: ${reason}`, runner_mode: 'incomplete', specialists_completed: completed, consolidator_completed: false, angle_results: retainedAngles, ...extra}
}

function validSite(site) {
  return site && validGitPath(site.file) && Number.isInteger(site.start_line) && site.start_line > 0 &&
    Number.isInteger(site.end_line) && site.end_line >= site.start_line && typeof site.observation === 'string' && site.observation.trim().length > 0
}

// A causal site first found at consolidation is inspected afresh by the angle
// responsible for it before the consolidator may rely on it. The runner records
// which angle it dispatched and which tree the reply was bound to; a label in
// the reply cannot establish either.
function discoveryList(value) {
  const list = value && value.discoveries
  if (list === undefined) return []
  if (!Array.isArray(list) || !list.every(item => validSite(item) && Object.hasOwn(ANGLE_FILES, item.angle))) return null
  return list
}

async function inspectDiscovery(discovery) {
  const assignment = `FOLLOW_UP_ASSIGNMENT (inspect this site afresh on the frozen tree before the consolidator relies on it):
- ASSIGNED_ANGLE: ${discovery.angle}
- CANDIDATE_TREE: ${candidate_tree}
- PATH: ${discovery.file}
- RANGE: lines ${discovery.start_line}-${discovery.end_line}
- CONSOLIDATOR_DISCOVERY: ${discovery.observation}
Return ONLY a JSON object with candidate_identity and site_inspection {file, start_line, end_line, observation} for exactly this path and range. The observation states what you found when you read it yourself.`
  const reply = await agent(preamble(ANGLE_FILES[discovery.angle], `${specContext}\n${assignment}`, discovery.angle), {label: `${discovery.angle.toUpperCase()}: site follow-up ${discovery.file}:${discovery.start_line}-${discovery.end_line}`, phase: 'Review', schema: SITE_SCHEMA, effort: reviewEffort})
  const site = reply && reply.site_inspection
  if (!reply || !validIdentity(reply.candidate_identity) || !validSite(site) || site.file !== discovery.file || site.start_line !== discovery.start_line || site.end_line !== discovery.end_line) {
    throw new Error(`angle ${discovery.angle} did not inspect ${discovery.file}:${discovery.start_line}-${discovery.end_line}`)
  }
  return {file: site.file, start_line: site.start_line, end_line: site.end_line, observation: site.observation, tree: candidate_tree, assigned_angle: discovery.angle, responder_angle: discovery.angle}
}

function discoveriesCarried(value, inspections) {
  const reconsolidated = discoveryList(value)
  return reconsolidated !== null && reconsolidated.length === inspections.length && inspections.every(inspection =>
    reconsolidated.some(item => item.angle === inspection.assigned_angle && item.file === inspection.file && item.start_line === inspection.start_line &&
      item.end_line === inspection.end_line && item.observation === inspection.observation))
}

async function consolidationScopeError(value) {
  return value && value.review_contract_version === 3 && Array.isArray(value.findings) && value.findings.length
    ? resolveBoundFindingPaths(value.findings)
    : ''
}

const discovered = discoveryList(decisions)
if (discovered === null) return incomplete('consolidator returned malformed discoveries.')
if (discovered.length === 0) {
  const problem = consolidationProblem(report, decisions, allFindings) || await consolidationScopeError(decisions)
  if (problem) return incomplete('consolidator returned ' + problem)
  return {report, runner_mode: 'canonical-six-angle', specialists_completed: completed, consolidator_completed: true, decisions, angle_results: retainedAngles}
}

phase('Review')
const inspections = []
try {
  for (const discovery of discovered) inspections.push(await inspectDiscovery(discovery))
} catch (error) {
  return incomplete(`responsible-angle follow-up failed: ${String(error)}`, {discoveries: discovered})
}
for (const inspection of inspections) {
  const packet = retainedAngles[inspection.assigned_angle]
  retainedAngles[inspection.assigned_angle] = {...packet, site_inspections: [...(packet.site_inspections || []), inspection]}
}

phase('Consolidate')
let reconsolidation
try {
  reconsolidation = await agent(`${consolidatorPreamble}

FOLLOW_UP_OBSERVATIONS (fresh inspections returned by each responsible angle for the sites you discovered; reconcile each finding against them):
${JSON.stringify(inspections)}
Return the same JSON shape. Its decisions must list every discovery again with the follow-up observation copied exactly.`, { label: 'consolidator (reconsolidation)', phase: 'Consolidate', schema: CONSOLIDATION_SCHEMA, effort: reviewEffort })
} catch (error) {
  return incomplete(`reconsolidation failed: ${String(error)}`, {discoveries: discovered})
}
const second = consolidationFields(reconsolidation)
if (consolidationProblem(second.report, second.decisions, allFindings) || !discoveriesCarried(second.decisions, inspections) || await consolidationScopeError(second.decisions)) {
  return incomplete('reconsolidation did not account for the responsible-angle follow-up.', {discoveries: discovered})
}
return {report: second.report, runner_mode: 'canonical-six-angle', specialists_completed: completed, consolidator_completed: true, decisions: second.decisions, angle_results: retainedAngles}
