'use strict';
import { state } from './state.js';

function getSharkCSRFToken() {
  const meta = document.querySelector('meta[name="shark-csrf-token"]');
  return meta ? meta.getAttribute('content') || '' : '';
}

function mutationHeaders(includeJSON = true) {
  const headers = {};
  if (includeJSON) headers['Content-Type'] = 'application/json';
  const token = getSharkCSRFToken();
  if (token) headers['X-Shark-Token'] = token;
  return headers;
}

async function apiPatchViewerEntity(entityType, key, payload) {
  let url = '';
  switch (entityType) {
    case 'epic':
      url = `/api/v1/viewer/epics/${encodeURIComponent(key)}`;
      break;
    case 'feature':
      url = `/api/v1/viewer/features/${encodeURIComponent(key)}`;
      break;
    case 'task':
      url = `/api/v1/viewer/tasks/${encodeURIComponent(key)}`;
      break;
    default:
      throw new Error('unsupported entity type');
  }
  const resp = await fetch(url, {
    method: 'PATCH',
    headers: mutationHeaders(),
    body: JSON.stringify(payload),
  });
  if (!resp.ok) {
    let message = `PATCH failed with HTTP ${resp.status}`;
    try {
      const body = await resp.json();
      if (body && typeof body.error === 'string' && body.error) message = body.error;
      if (body && typeof body.message === 'string' && body.message) message = body.message;
    } catch {
      // fall through with the status-based error
    }
    throw new Error(message);
  }
  return resp.json();
}

async function apiTransitionViewerEntity(entityType, key, payload) {
  let url = '';
  switch (entityType) {
    case 'epic':
      url = `/api/v1/viewer/epics/${encodeURIComponent(key)}/transition`;
      break;
    case 'feature':
      url = `/api/v1/viewer/features/${encodeURIComponent(key)}/transition`;
      break;
    case 'task':
      url = `/api/v1/viewer/tasks/${encodeURIComponent(key)}/transition`;
      break;
    default:
      throw new Error('unsupported entity type');
  }
  const resp = await fetch(url, {
    method: 'POST',
    headers: mutationHeaders(),
    body: JSON.stringify(payload),
  });
  if (!resp.ok) {
    let message = `transition failed with HTTP ${resp.status}`;
    try {
      const body = await resp.json();
      if (body && typeof body.error === 'string' && body.error) message = body.error;
      if (body && typeof body.message === 'string' && body.message) message = body.message;
    } catch {
      // fall through with the status-based error
    }
    throw new Error(message);
  }
  return resp.json();
}

async function apiCreateViewerNote(entityType, key, payload) {
  let url = '';
  switch (entityType) {
    case 'epic':
      url = `/api/v1/viewer/epics/${encodeURIComponent(key)}/notes`;
      break;
    case 'feature':
      url = `/api/v1/viewer/features/${encodeURIComponent(key)}/notes`;
      break;
    case 'task':
      url = `/api/v1/viewer/tasks/${encodeURIComponent(key)}/notes`;
      break;
    default:
      throw new Error('unsupported entity type');
  }
  const resp = await fetch(url, {
    method: 'POST',
    headers: mutationHeaders(),
    body: JSON.stringify(payload),
  });
  if (!resp.ok) {
    let message = `note create failed with HTTP ${resp.status}`;
    try {
      const body = await resp.json();
      if (body && typeof body.error === 'string' && body.error) message = body.error;
      if (body && typeof body.message === 'string' && body.message) message = body.message;
    } catch {
      // fall through with the status-based error
    }
    throw new Error(message);
  }
  return resp.json();
}

async function apiCreateViewerRelationship(entityType, key, payload) {
  let url = '';
  switch (entityType) {
    case 'epic':
      url = `/api/v1/viewer/epics/${encodeURIComponent(key)}/relationships`;
      break;
    case 'feature':
      url = `/api/v1/viewer/features/${encodeURIComponent(key)}/relationships`;
      break;
    case 'task':
      url = `/api/v1/viewer/tasks/${encodeURIComponent(key)}/relationships`;
      break;
    case 'question':
      url = `/api/v1/viewer/questions/${encodeURIComponent(key)}/relationships`;
      break;
    default:
      throw new Error('unsupported entity type');
  }
  const resp = await fetch(url, {
    method: 'POST',
    headers: mutationHeaders(),
    body: JSON.stringify(payload),
  });
  if (!resp.ok) {
    let message = `relationship create failed with HTTP ${resp.status}`;
    try {
      const body = await resp.json();
      if (body && typeof body.error === 'string' && body.error) message = body.error;
      if (body && typeof body.message === 'string' && body.message) message = body.message;
    } catch {
      // fall through with the status-based error
    }
    throw new Error(message);
  }
  return resp.json();
}

async function apiDeleteViewerRelationship(entityType, key, relType, toKey) {
  let url = '';
  switch (entityType) {
    case 'epic':
      url = `/api/v1/viewer/epics/${encodeURIComponent(key)}/relationships/${encodeURIComponent(relType)}/${encodeURIComponent(toKey)}`;
      break;
    case 'feature':
      url = `/api/v1/viewer/features/${encodeURIComponent(key)}/relationships/${encodeURIComponent(relType)}/${encodeURIComponent(toKey)}`;
      break;
    case 'task':
      url = `/api/v1/viewer/tasks/${encodeURIComponent(key)}/relationships/${encodeURIComponent(relType)}/${encodeURIComponent(toKey)}`;
      break;
    case 'question':
      url = `/api/v1/viewer/questions/${encodeURIComponent(key)}/relationships/${encodeURIComponent(relType)}/${encodeURIComponent(toKey)}`;
      break;
    default:
      throw new Error('unsupported entity type');
  }
  const resp = await fetch(url, { method: 'DELETE', headers: mutationHeaders(false) });
  if (!resp.ok) {
    let message = `relationship delete failed with HTTP ${resp.status}`;
    try {
      const body = await resp.json();
      if (body && typeof body.error === 'string' && body.error) message = body.error;
      if (body && typeof body.message === 'string' && body.message) message = body.message;
    } catch {
      // fall through with the status-based error
    }
    throw new Error(message);
  }
  return resp.status;
}


// --- Session caches for notes and related-docs (REQ-NF-003, AC-010.1, AC-011.4) ---

async function fetchNotes(key) {
  if (!state.notesCache.has(key)) {
    state.notesCache.set(key,
      fetch(`/api/v1/viewer/notes/${encodeURIComponent(key)}`)
        .then(r => r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`)))
    );
  }
  return state.notesCache.get(key);
}

async function fetchRelatedDocs(key) {
  if (!state.relatedDocsCache.has(key)) {
    state.relatedDocsCache.set(key,
      fetch(`/api/v1/viewer/related-docs/${encodeURIComponent(key)}`)
        .then(r => r.ok ? r.json() : Promise.reject(new Error(`HTTP ${r.status}`)))
    );
  }
  return state.relatedDocsCache.get(key);
}

// --- Shared computation helpers (spec §2.3.6) ---

/**
 * Counts items by their .status field. Returns {status: count} map.


/**
 * Fetches the folder file listing from the API.
 */
async function apiGetFolderFiles(dirPath) {
  const resp = await fetch('/api/v1/viewer/folder-files/' + encodeURIComponent(dirPath).replace(/%2F/g, '/'));
  if (!resp.ok) throw new Error('folder files fetch failed: ' + resp.status);
  return resp.json();
}

export { apiCreateViewerNote, apiCreateViewerRelationship, apiDeleteViewerRelationship, apiGetFolderFiles, apiPatchViewerEntity, apiTransitionViewerEntity, fetchNotes, fetchRelatedDocs, getSharkCSRFToken, mutationHeaders };
