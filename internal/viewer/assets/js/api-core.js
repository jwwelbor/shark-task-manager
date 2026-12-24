'use strict';

// ============================================================
// === API CLIENT ===
// ============================================================

/**
 * Fetches workflow metadata from the server.
 * Non-blocking on failure — STATUS_COLORS acts as fallback.
 * @returns {Promise<Object|null>} parsed JSON or null on error
 */
async function apiGetWorkflowMeta() {
  try {
    const resp = await fetch('/api/v1/viewer/workflow-meta');
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the navigation-folder metadata without making dashboard startup
 * depend on it. Callers retain the built-in folders when it is unavailable.
 * @returns {Promise<Array|null>} ordered folder metadata or null on error
 */
async function apiGetNavFolders() {
  try {
    const resp = await fetch('/api/v1/viewer/nav-folders');
    if (!resp.ok) return null;
    const data = await resp.json();
    return Array.isArray(data?.folders) ? data.folders : null;
  } catch {
    return null;
  }
}

/**
 * Fetches the full entity hierarchy tree.
 * Critical endpoint — failure should prevent dashboard transition.
 * @param {string[]} [tags] - Optional tag filter (AND semantics, E28-F06 REQ-F-010)
 * @returns {Promise<Object>} parsed JSON hierarchy response
 * @throws {Error} on HTTP error or network failure
 */
async function apiGetHierarchy(tags, includeTerminal) {
  const url = new URL('/api/v1/viewer/hierarchy', window.location.origin);
  if (tags && tags.length > 0) {
    for (const t of tags) url.searchParams.append('tag', t);
  }
  if (includeTerminal) url.searchParams.set('include_terminal', 'true');
  const resp = await fetch(url.pathname + url.search);
  if (!resp.ok) throw new Error(`hierarchy fetch failed: HTTP ${resp.status}`);
  const hierarchy = await resp.json();
  // B017 / E27-F02 REQ-F-002: the hierarchy payload no longer carries task
  // rows — only task_count and blocked_count per feature. Hydrate `feature.tasks`
  // via parallel calls to /api/v1/viewer/features/{key}/tasks so the existing
  // dashboard/charts/search code that reads feature.tasks continues to work.
  // The task fetches run in parallel; the hierarchy itself returns quickly so
  // the sidebar can be drawn (with counts) while task data streams in.
  await hydrateHierarchyTasks(hierarchy, tags);
  return hierarchy;
}

/**
 * Populates `feature.tasks` on the in-memory hierarchy by issuing parallel
 * `/features/{key}/tasks` calls for every feature in the tree. Errors per
 * feature are swallowed (the corresponding feature gets an empty tasks array)
 * so a partial failure does not block the dashboard.
 *
 * This is a compatibility shim for B017: the backend (correctly) no longer
 * embeds tasks in the hierarchy payload, but the dashboard code was written
 * against the old (broken) shape. Migrating all ~15 read sites to per-feature
 * lazy fetches is a larger refactor tracked separately; this helper keeps the
 * UI functional in the meantime while satisfying the API spec.
 *
 * @param {object} hierarchy - response from /api/v1/viewer/hierarchy
 * @param {string[]} [tags] - optional active tag filter to pass through
 */
async function hydrateHierarchyTasks(hierarchy, tags) {
  if (!hierarchy || !Array.isArray(hierarchy.epics)) return;
  const featuresToHydrate = [];
  for (const epic of hierarchy.epics) {
    const features = Array.isArray(epic.features) ? epic.features : [];
    for (const feature of features) {
      // Initialise to empty so downstream readers never see undefined.
      feature.tasks = [];
      if (!feature.key) continue;
      featuresToHydrate.push(feature);
    }
  }
  if (featuresToHydrate.length === 0) return;

  // Keep dashboard hydration best-effort without overwhelming the API when a
  // project has many features. Six requests matches the small, interactive
  // browser workload while allowing enough parallelism for normal projects.
  const maxConcurrentHydrations = 6;
  let nextFeature = 0;
  async function hydrateNextFeature() {
    while (nextFeature < featuresToHydrate.length) {
      const feature = featuresToHydrate[nextFeature++];
      try {
        const tasks = await apiGetFeatureTasks(feature.key, tags);
        if (Array.isArray(tasks)) {
          feature.tasks = tasks;
        }
      } catch {
        // best-effort: leave feature.tasks as [] on failure
      }
    }
  }

  const workerCount = Math.min(maxConcurrentHydrations, featuresToHydrate.length);
  await Promise.all(Array.from({ length: workerCount }, hydrateNextFeature));
}

/**
 * Fetches the registered tag vocabulary.
 * Non-blocking — empty result on failure; filter control shows empty state.
 * @returns {Promise<string[]>} sorted array of tag name strings
 */
async function apiGetTags() {
  try {
    const resp = await fetch('/api/v1/viewer/tags');
    if (!resp.ok) return [];
    const data = await resp.json();
    return Array.isArray(data?.tags) ? data.tags.map(t => t.name) : [];
  } catch {
    return [];
  }
}


/**
 * Fetches project-wide entity summary (counts by type and status).
 * @returns {Promise<Object|null>} parsed JSON or null on error
 */
async function apiGetSummary() {
  try {
    const resp = await fetch('/api/v1/viewer/summary');
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the most recent activity/transitions.
 * @param {number} [limit=25]
 * @returns {Promise<Array|null>} parsed JSON array or null on error
 */
async function apiGetRecentActivity(limit = 25) {
  try {
    const resp = await fetch(`/api/v1/viewer/recent-activity?limit=${limit}`);
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the current sprint overview bundle for Sprint mode.
 * @param {string} [key]
 * @returns {Promise<Object|null>}
 */
async function fetchSprintOverview(key) {
  try {
    const url = new URL('/api/v1/viewer/sprint/overview', window.location.origin);
    if (key) url.searchParams.set('key', key);
    const resp = await fetch(url.pathname + url.search);
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the sprint plan bundle.
 * @param {string} [key]
 * @returns {Promise<Object|null>}
 */
async function fetchSprintPlan(key) {
  try {
    const url = new URL('/api/v1/viewer/sprint/plan', window.location.origin);
    if (key) url.searchParams.set('key', key);
    const resp = await fetch(url.pathname + url.search);
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the sprint report bundle.
 * @param {string} [key]
 * @returns {Promise<Object|null>}
 */
async function fetchSprintReport(key) {
  try {
    const url = new URL('/api/v1/viewer/sprint/report', window.location.origin);
    if (key) url.searchParams.set('key', key);
    const resp = await fetch(url.pathname + url.search);
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the related documents for an entity or sprint item.
 * @param {string} key
 * @returns {Promise<Object|null>}
 */
async function apiGetRelatedDocs(key) {
  try {
    const resp = await fetch(`/api/v1/viewer/related-docs/${encodeURIComponent(key)}`);
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the markdown file content for an entity.
 * @param {string} key - entity key (e.g. "E07-F01-001")
 * @returns {Promise<Object|null>} parsed JSON or null on error
 */
async function apiGetFile(key) {
  try {
    // For file paths (containing "/"), encode each segment separately to preserve path structure.
    // For entity keys (e.g. "E07-F01-001"), encodeURIComponent is safe.
    const encoded = key.includes('/')
      ? key.split('/').map(encodeURIComponent).join('/')
      : encodeURIComponent(key);
    const resp = await fetch(`/api/v1/viewer/file/${encoded}`);
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Fetches the status-change history for an entity.
 * @param {string} key - entity key
 * @returns {Promise<Array|null>} parsed JSON array or null on error
 */
async function apiGetHistory(key) {
  try {
    const resp = await fetch(`/api/v1/viewer/history/${encodeURIComponent(key)}`);
    if (!resp.ok) return null;
    return await resp.json();
  } catch {
    return null;
  }
}

/**
 * Normalizes feature-task payloads across the legacy bare-array response and
 * the current wrapped `{ feature_key, total, tasks }` response shape.
 * @param {unknown} payload
 * @returns {Array|null}
 */
function normalizeFeatureTasksPayload(payload) {
  if (Array.isArray(payload)) return payload;
  if (payload && Array.isArray(payload.tasks)) return payload.tasks;
  return null;
}

/**
 * Fetches all tasks for a feature.
 * @param {string} key - feature key (e.g. "E07-F01")
 * @param {string[]} [tags] - Optional tag filter (AND semantics, E28-F06 REQ-F-017, AC-12, AC-T3)
 * @returns {Promise<Array|null>} parsed task array or null on error
 */
async function apiGetFeatureTasks(key, tags) {
  try {
    let url = `/api/v1/viewer/features/${encodeURIComponent(key)}/tasks`;
    if (tags && tags.length > 0) {
      const params = tags.map(t => 'tag=' + encodeURIComponent(t)).join('&');
      url += '?' + params;
    }
    const resp = await fetch(url);
    if (!resp.ok) return null;
    return normalizeFeatureTasksPayload(await resp.json());
  } catch {
    return null;
  }
}

export { apiGetFeatureTasks, apiGetFile, apiGetHierarchy, apiGetHistory, apiGetNavFolders, apiGetRecentActivity, apiGetRelatedDocs, apiGetSummary, apiGetTags, apiGetWorkflowMeta, fetchSprintOverview, fetchSprintPlan, fetchSprintReport, hydrateHierarchyTasks, normalizeFeatureTasksPayload };
