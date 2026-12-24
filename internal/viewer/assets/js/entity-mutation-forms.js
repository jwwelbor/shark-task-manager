'use strict';
import { escapeHtml } from './utils.js';
import { state } from './state.js';

function mutationRouteSegment(entityType) {
  switch (entityType) {
    case 'epic':
      return 'epics';
    case 'feature':
      return 'features';
    case 'task':
      return 'tasks';
    default:
      return '';
  }
}

function mutationLevelMeta(entityType) {
  return state.workflowMeta && state.workflowMeta.levels ? state.workflowMeta.levels[entityType] || null : null;
}

function mutationTargetsForEntity(entity) {
  const meta = mutationLevelMeta(entity?.type || '');
  if (!meta || !Array.isArray(meta.transitions)) return [];
  const currentStatus = entity?.status || '';
  const seen = new Set();
  const targets = [];
  for (const transition of meta.transitions) {
    if (transition.from !== currentStatus || !transition.to || seen.has(transition.to)) continue;
    seen.add(transition.to);
    targets.push(transition.to);
  }
  return targets;
}

function mutationField(label, controlHtml) {
  return `
    <label class="mutation-field">
      <span class="mutation-field-label">${escapeHtml(label)}</span>
      ${controlHtml}
    </label>`;
}

function mutationTextInput(name, value, attrs = '') {
  return `<input class="mutation-input" name="${escapeHtml(name)}" value="${escapeHtml(value == null ? '' : String(value))}" ${attrs}>`;
}

function mutationNumberInput(name, value, attrs = '') {
  return `<input class="mutation-input" type="number" name="${escapeHtml(name)}" value="${escapeHtml(value == null || value === '' ? '' : String(value))}" ${attrs}>`;
}

function mutationTextArea(name, value, attrs = '') {
  return `<textarea class="mutation-textarea" name="${escapeHtml(name)}" ${attrs}>${escapeHtml(value == null ? '' : String(value))}</textarea>`;
}

function mutationSelect(name, value, options) {
  const opts = (Array.isArray(options) ? options : []).map(opt => {
    const optionValue = typeof opt === 'object' ? opt.value : opt;
    const optionLabel = typeof opt === 'object' ? (opt.label ?? opt.value) : opt;
    const selected = String(optionValue) === String(value) ? ' selected' : '';
    return `<option value="${escapeHtml(String(optionValue))}"${selected}>${escapeHtml(String(optionLabel))}</option>`;
  }).join('');
  return `<select class="mutation-select" name="${escapeHtml(name)}">${opts}</select>`;
}

function noteTypeOptions(value) {
  return mutationSelect('note_type', value || 'comment', [
    { value: 'comment', label: 'Comment' },
    { value: 'decision', label: 'Decision' },
    { value: 'blocker', label: 'Blocker' },
    { value: 'solution', label: 'Solution' },
    { value: 'reference', label: 'Reference' },
    { value: 'implementation', label: 'Implementation' },
    { value: 'testing', label: 'Testing' },
    { value: 'future', label: 'Future' },
    { value: 'question', label: 'Question' },
    { value: 'rejection', label: 'Rejection' },
    { value: 'requirement', label: 'Requirement' },
  ]);
}

function relationshipTypeOptions(entityType, value) {
  const options = [
    { value: 'depends_on', label: 'Depends On' },
    { value: 'blocks', label: 'Blocks' },
    { value: 'related_to', label: 'Related To' },
    { value: 'follows', label: 'Follows' },
    { value: 'spawned_from', label: 'Spawned From' },
    { value: 'duplicates', label: 'Duplicates' },
    { value: 'references', label: 'References' },
    { value: 'linked_to', label: 'Linked To' },
  ];
  // question_blocks is intentionally source-aware. The server enforces the
  // remaining directed target rule, so an invalid pasted target is rejected.
  if (entityType === 'question') {
    options.push({ value: 'question_blocks', label: 'Question Blocks' });
  }
  return mutationSelect('relationship_type', value || 'related_to', options);
}

function renderNoteControls(entity) {
  if (!entity || !['epic', 'feature', 'task'].includes(entity.type)) return '';
  const key = escapeHtml(entity.key || '');
  const kind = escapeHtml(entity.type);
  return `
    <section class="mutation-section" id="entity-note-panel" data-entity-key="${key}" data-entity-type="${kind}">
      <div class="mutation-section-title">Notes</div>
      <form class="mutation-form" id="entity-note-form" data-entity-key="${key}" data-entity-type="${kind}">
        <div class="mutation-form-grid">
          ${mutationField('Note Type', noteTypeOptions('comment'))}
          ${mutationField('Created By', mutationTextInput('created_by', 'viewer', 'placeholder="Optional"'))}
          ${mutationField('Content', mutationTextArea('content', '', 'rows="4" placeholder="Write a note…" required'))}
        </div>
        <div class="mutation-actions">
          <button type="submit" class="open-btn">Add note</button>
        </div>
      </form>
    </section>`;
}

function renderRelationshipControls(entity) {
  if (!entity || !['epic', 'feature', 'task', 'question'].includes(entity.type)) return '';
  const key = escapeHtml(entity.key || '');
  const kind = escapeHtml(entity.type);
  return `
    <section class="mutation-section" id="entity-relationship-panel" data-entity-key="${key}" data-entity-type="${kind}">
      <div class="mutation-section-title">Relationships</div>
      <form class="mutation-form" id="entity-relationship-create-form" data-entity-key="${key}" data-entity-type="${kind}">
        <div class="mutation-form-grid">
          ${mutationField('Relationship Type', relationshipTypeOptions(entity.type, 'related_to'))}
          ${mutationField('Target Key', mutationTextInput('to_key', '', 'placeholder="E07-F01 or T-E07-F01-001" required'))}
        </div>
        <div class="mutation-actions">
          <button type="submit" class="open-btn">Add relationship</button>
        </div>
      </form>
      <form class="mutation-form" id="entity-relationship-delete-form" data-entity-key="${key}" data-entity-type="${kind}" style="margin-top:10px">
        <div class="mutation-form-grid">
          ${mutationField('Relationship Type', relationshipTypeOptions(entity.type, 'depends_on'))}
          ${mutationField('Target Key', mutationTextInput('to_key', '', 'placeholder="E07-F01 or T-E07-F01-001" required'))}
        </div>
        <div class="mutation-actions">
          <button type="submit" class="open-btn">Remove relationship</button>
        </div>
      </form>
    </section>`;
}

function mutationSizeControls(entity) {
  return `
    <div class="mutation-size-row">
      ${mutationField('Size', mutationNumberInput('size', entity.size ?? '', 'min="1" step="1" placeholder="Optional"'))}
      <label class="mutation-field">
        <span class="mutation-field-label">Clear Size</span>
        <span class="mutation-check"><input type="checkbox" name="clear_size">Set size to empty</span>
      </label>
    </div>`;
}

function renderMutationPatchFields(entity) {
  const rows = [
    mutationField('Title', mutationTextInput('title', entity.title || '', 'required')),
    mutationField('Description', mutationTextArea('description', entity.description || '', 'rows="4" placeholder="Optional"')),
  ];

  switch (entity.type) {
    case 'epic':
      rows.push(mutationField('Priority', mutationSelect('priority', entity.priority || '', [
        { value: 'high', label: 'High' },
        { value: 'medium', label: 'Medium' },
        { value: 'low', label: 'Low' },
      ])));
      rows.push(mutationField('Business Value', mutationSelect('business_value', entity.business_value || '', [
        { value: '', label: 'No change' },
        { value: 'high', label: 'High' },
        { value: 'medium', label: 'Medium' },
        { value: 'low', label: 'Low' },
      ])));
      break;
    case 'feature':
      rows.push(mutationField('Execution Order', mutationNumberInput('execution_order', entity.execution_order ?? '', 'min="1" step="1" placeholder="Optional"')));
      break;
    case 'task':
      rows.push(mutationField('Priority', mutationNumberInput('priority', entity.priority ?? '', 'min="1" max="10" step="1" required')));
      rows.push(mutationField('Agent Type', mutationTextInput('agent_type', entity.agent_type || '', 'placeholder="Optional"')));
      rows.push(mutationField('Execution Order', mutationNumberInput('execution_order', entity.execution_order ?? '', 'min="1" step="1" placeholder="Optional"')));
      break;
  }

  rows.push(mutationSizeControls(entity));
  return rows.join('');
}

function renderMutationTransitionControls(entity) {
  const targets = mutationTargetsForEntity(entity);
  const buttons = targets.length
    ? targets.map(target => `<button type="button" class="open-btn" data-target-status="${escapeHtml(target)}">${escapeHtml(target.replace(/_/g, ' '))}</button>`).join('')
    : '<div class="content-placeholder">No valid transitions available for the current status.</div>';

  return `
    <div class="mutation-transition-buttons">${buttons}</div>
    <div class="mutation-form-grid">
      ${mutationField('Reason', mutationTextArea('reason', '', 'rows="3" placeholder="Optional"'))}
      ${mutationField('Agent', mutationTextInput('agent', 'viewer', 'placeholder="viewer"'))}
      <label class="mutation-field">
        <span class="mutation-field-label">Force</span>
        <span class="mutation-check"><input type="checkbox" name="force">Bypass workflow validation</span>
      </label>
    </div>`;
}

function renderMutationControls(entity) {
  if (!entity || !['epic', 'feature', 'task', 'question'].includes(entity.type)) return '';

  const key = escapeHtml(entity.key || '');
  const kind = escapeHtml(entity.type);

  if (entity.type === 'question') {
    return `
      <details class="mutation-panel" id="entity-mutation-panel" data-entity-key="${key}" data-entity-type="${kind}">
        <summary>Relationships</summary>
        <div class="mutation-panel-body">${renderRelationshipControls(entity)}</div>
      </details>`;
  }

  return `
    <details class="mutation-panel" id="entity-mutation-panel" data-entity-key="${key}" data-entity-type="${kind}">
      <summary>Edit and transition</summary>
      <div class="mutation-panel-body">
        ${renderNoteControls(entity)}
        ${renderRelationshipControls(entity)}
        <section class="mutation-section">
          <div class="mutation-section-title">Edit Fields</div>
          <form class="mutation-form" id="entity-mutation-patch-form" data-mutation-kind="patch" data-entity-type="${kind}" data-entity-key="${key}">
            <div class="mutation-form-grid">
              ${renderMutationPatchFields(entity)}
            </div>
            <div class="mutation-actions">
              <button type="submit" class="open-btn">Save changes</button>
            </div>
          </form>
        </section>
        <section class="mutation-section">
          <div class="mutation-section-title">Status Transition</div>
          <div class="mutation-form" id="entity-mutation-transition-form" data-mutation-kind="transition" data-entity-type="${kind}" data-entity-key="${key}">
            ${renderMutationTransitionControls(entity)}
          </div>
        </section>
      </div>
    </details>`;
}

export { mutationField, mutationLevelMeta, mutationNumberInput, mutationRouteSegment, mutationSelect, mutationSizeControls, mutationTargetsForEntity, mutationTextArea, mutationTextInput, noteTypeOptions, relationshipTypeOptions, renderMutationControls, renderMutationPatchFields, renderMutationTransitionControls, renderNoteControls, renderRelationshipControls };
