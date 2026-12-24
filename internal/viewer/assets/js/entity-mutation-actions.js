'use strict';
import { actions, showToast, state } from './state.js';
import { apiGetHierarchy } from './api-core.js';
import { apiCreateViewerNote, apiCreateViewerRelationship, apiDeleteViewerRelationship, apiPatchViewerEntity, apiTransitionViewerEntity } from './api-mutations.js';
import { mutationRouteSegment } from './entity-mutation-forms.js';

async function refreshEntityDataAfterMutation() {
  const tagsArg = state.activeTagFilter.size > 0 ? Array.from(state.activeTagFilter) : undefined;
  try {
    if (state.selectedKey) {
      state.notesCache.delete(state.selectedKey);
    }
    const hierarchy = await apiGetHierarchy(tagsArg, state.showCompleted);
    state.hierarchyData = hierarchy;
    state.treeData = Array.isArray(hierarchy?.epics) ? hierarchy.epics : [];
  } catch (err) {
    showToast('Mutation saved, but the viewer could not refresh.', 'error');
    return;
  }

  actions.renderSidebar();
  if (state.appState === 'entity_view') {
    actions.renderEntityView();
  }
}

async function patchViewerEntity(entity, form) {
  const route = mutationRouteSegment(entity.type);
  if (!route) {
    throw new Error('unsupported entity type');
  }

  const payload = {};
  const title = form.elements.title?.value?.trim() || '';
  if (!title) {
    throw new Error('Title is required');
  }
  payload.title = title;

  const description = form.elements.description?.value ?? '';
  payload.description = description;

  switch (entity.type) {
    case 'epic': {
      const priority = form.elements.priority?.value || '';
      if (!priority) throw new Error('Priority is required');
      payload.priority = priority;
      const businessValue = form.elements.business_value?.value || '';
      if (businessValue) payload.business_value = businessValue;
      break;
    }
    case 'feature': {
      const executionOrder = form.elements.execution_order?.value?.trim() || '';
      if (executionOrder) {
        const parsed = Number(executionOrder);
        if (!Number.isInteger(parsed)) throw new Error('Execution order must be a whole number');
        payload.execution_order = parsed;
      }
      break;
    }
    case 'task': {
      const priority = form.elements.priority?.value?.trim() || '';
      if (!priority) throw new Error('Priority is required');
      const parsedPriority = Number(priority);
      if (!Number.isInteger(parsedPriority)) throw new Error('Priority must be a whole number');
      payload.priority = parsedPriority;

      const agentType = form.elements.agent_type?.value?.trim() || '';
      if (agentType) payload.agent_type = agentType;

      const executionOrder = form.elements.execution_order?.value?.trim() || '';
      if (executionOrder) {
        const parsed = Number(executionOrder);
        if (!Number.isInteger(parsed)) throw new Error('Execution order must be a whole number');
        payload.execution_order = parsed;
      }
      break;
    }
  }

  const clearSize = !!form.elements.clear_size?.checked;
  if (clearSize) {
    payload.clear_size = true;
  } else {
    const sizeValue = form.elements.size?.value?.trim() || '';
    if (sizeValue) {
      const parsedSize = Number(sizeValue);
      if (!Number.isInteger(parsedSize)) throw new Error('Size must be a whole number');
      payload.size = parsedSize;
    }
  }

  const updated = await apiPatchViewerEntity(entity.type, entity.key, payload);
  showToast(`${updated.key || entity.key} updated`);
  await refreshEntityDataAfterMutation();
}

async function transitionViewerEntity(entity, form, targetStatus) {
  const route = mutationRouteSegment(entity.type);
  if (!route) {
    throw new Error('unsupported entity type');
  }
  if (!targetStatus) {
    throw new Error('target status is required');
  }

  const payload = { target_status: targetStatus };
  const reason = form.querySelector('[name="reason"]')?.value?.trim() || '';
  const agent = form.querySelector('[name="agent"]')?.value?.trim() || 'viewer';
  const force = !!form.querySelector('[name="force"]')?.checked;
  if (reason) payload.reason = reason;
  if (agent) payload.agent = agent;
  if (force) payload.force = true;

  const result = await apiTransitionViewerEntity(entity.type, entity.key, payload);
  showToast(`${result.entity_key || entity.key} transitioned to ${result.to_status || targetStatus}`);
  await refreshEntityDataAfterMutation();
}

async function createViewerNote(entity, form) {
  const noteType = form.elements.note_type?.value?.trim() || '';
  const content = form.elements.content?.value?.trim() || '';
  const createdBy = form.elements.created_by?.value?.trim() || '';
  if (!noteType) {
    throw new Error('note type is required');
  }
  if (!content) {
    throw new Error('note content is required');
  }

  const payload = { note_type: noteType, content };
  if (createdBy) {
    payload.created_by = createdBy;
  }

  const note = await apiCreateViewerNote(entity.type, entity.key, payload);
  state.notesCache.delete(entity.key);
  showToast(`${note.note_type || noteType} added`);
  await refreshEntityDataAfterMutation();
}

async function createViewerRelationship(entity, form) {
  const relationshipType = form.elements.relationship_type?.value?.trim() || '';
  const toKey = form.elements.to_key?.value?.trim() || '';
  if (!relationshipType) {
    throw new Error('relationship type is required');
  }
  if (!toKey) {
    throw new Error('target key is required');
  }

  const relationship = await apiCreateViewerRelationship(entity.type, entity.key, {
    relationship_type: relationshipType,
    to_key: toKey,
  });
  showToast(`${relationship.relationship_type || relationshipType} added`);
  await refreshEntityDataAfterMutation();
}

async function deleteViewerRelationship(entity, form) {
  const relationshipType = form.elements.relationship_type?.value?.trim() || '';
  const toKey = form.elements.to_key?.value?.trim() || '';
  if (!relationshipType) {
    throw new Error('relationship type is required');
  }
  if (!toKey) {
    throw new Error('target key is required');
  }

  await apiDeleteViewerRelationship(entity.type, entity.key, relationshipType, toKey);
  showToast(`${relationshipType} removed`);
  await refreshEntityDataAfterMutation();
}

function wireMutationControls(entity) {
  if (!entity || !['epic', 'feature', 'task', 'question'].includes(entity.type)) return;

  const panel = document.getElementById('entity-mutation-panel');
  if (!panel) return;

  const patchForm = panel.querySelector('#entity-mutation-patch-form');
  if (patchForm) {
    const clearSize = patchForm.querySelector('[name="clear_size"]');
    const sizeInput = patchForm.querySelector('[name="size"]');
    const syncSizeDisabledState = () => {
      if (sizeInput) sizeInput.disabled = !!clearSize?.checked;
    };
    if (clearSize && sizeInput) {
      clearSize.addEventListener('change', syncSizeDisabledState);
      syncSizeDisabledState();
    }
    patchForm.addEventListener('submit', async (event) => {
      event.preventDefault();
      try {
        await patchViewerEntity(entity, patchForm);
      } catch (err) {
        showToast(err?.message || 'Failed to update entity', 'error');
      }
    });
  }

  const noteForm = panel.querySelector('#entity-note-form');
  if (noteForm) {
    noteForm.addEventListener('submit', async (event) => {
      event.preventDefault();
      try {
        await createViewerNote(entity, noteForm);
      } catch (err) {
        showToast(err?.message || 'Failed to add note', 'error');
      }
    });
  }

  const relationshipCreateForm = panel.querySelector('#entity-relationship-create-form');
  if (relationshipCreateForm) {
    relationshipCreateForm.addEventListener('submit', async (event) => {
      event.preventDefault();
      try {
        await createViewerRelationship(entity, relationshipCreateForm);
      } catch (err) {
        showToast(err?.message || 'Failed to add relationship', 'error');
      }
    });
  }

  const relationshipDeleteForm = panel.querySelector('#entity-relationship-delete-form');
  if (relationshipDeleteForm) {
    relationshipDeleteForm.addEventListener('submit', async (event) => {
      event.preventDefault();
      try {
        await deleteViewerRelationship(entity, relationshipDeleteForm);
      } catch (err) {
        showToast(err?.message || 'Failed to remove relationship', 'error');
      }
    });
  }

  panel.querySelectorAll('[data-target-status]').forEach(btn => {
    btn.addEventListener('click', async () => {
      const targetStatus = btn.getAttribute('data-target-status') || '';
      const transitionForm = panel.querySelector('#entity-mutation-transition-form');
      if (!transitionForm) return;
      try {
        await transitionViewerEntity(entity, transitionForm, targetStatus);
      } catch (err) {
        showToast(err?.message || 'Failed to transition entity', 'error');
      }
    });
  });
}

export { createViewerNote, createViewerRelationship, deleteViewerRelationship, patchViewerEntity, refreshEntityDataAfterMutation, transitionViewerEntity, wireMutationControls };
