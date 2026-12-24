'use strict';
import { FOLDER_KEY_PREFIX, escapeHtml, isHiddenTerminalStatus } from './utils.js';
import { actions, areAllSidebarSectionsExpanded, isSidebarSectionExpanded, navigationFolderGroupID, normalizedNavigationFolders, setAllSidebarSectionsExpanded, showToast, state, toggleSidebarSection } from './state.js';
import { apiGetHierarchy } from './api-core.js';
import { applyTagFilter, buildTagFilterControlHtml } from './loader.js';
import { findEntityByKey } from './entity-properties.js';
import { renderSprintTree } from './sprint-data.js';
import { toggleSprintTreeNode } from './sprint-plan-report.js';
import { selectSprintItem } from './sprint-mode.js';
import { openFolderView } from './doc-folder-views.js';
import { buildDocsBrowserBodyHtml, buildEpicNodeHtml, buildFlatSectionBodyHtml, buildFlatSectionHtml, buildNavigationFolderBodyHtml, toggleTreeNodeExpansion } from './sidebar-nodes.js';

function renderSidebarSection(sectionId, title, bodyHtml, options = {}) {
  if (!bodyHtml && !options.keepEmpty) return '';
  const expanded = isSidebarSectionExpanded(sectionId);
  const label = escapeHtml(title);
  const buttonTitle = expanded ? `Collapse ${title}` : `Expand ${title}`;
  const buttonLabel = expanded ? '−' : '+';
  const bodyClass = options.bodyClass ? ` ${options.bodyClass}` : '';
  const sectionClass = options.sectionClass ? ` ${options.sectionClass}` : '';
  const headerClass = options.headerClass ? ` ${options.headerClass}` : '';
  return `
    <div class="sidebar-section${sectionClass}${expanded ? '' : ' is-collapsed'}" data-sidebar-section="${escapeHtml(sectionId)}">
      <div class="sidebar-section-header${headerClass}">
        <span class="sidebar-section-title">${label}</span>
        <button class="sidebar-collapse-btn" type="button" data-sidebar-section-toggle="${escapeHtml(sectionId)}" aria-expanded="${expanded ? 'true' : 'false'}" title="${escapeHtml(buttonTitle)}">${buttonLabel}</button>
      </div>
      <div class="sidebar-section-body${bodyClass}">${bodyHtml}</div>
    </div>`;
}

function renderSidebarGroup(sectionId, title, bodyHtml) {
  return renderSidebarSection(sectionId, title, bodyHtml, {
    keepEmpty: true,
    sectionClass: 'sidebar-group',
    headerClass: 'sidebar-group-header',
    bodyClass: 'sidebar-group-body',
  });
}

/**
 * Renders the sidebar tree navigator. Populates #sidebar-content
 * and wires up expand/collapse and click-to-select via event delegation.
 *
 * Structure:
 * - Tags section
 * - Docs browser entry
 * - Epics section (Epic nodes → Feature nodes → Task nodes)
 * - Epic-level and feature-level doc nodes (italic, muted)
 * - Flat sections (Bugs, Change Cards, Tech Debt, Ideas) — only if items exist
 */
function renderSidebar() {
  const sidebarContent = document.getElementById('sidebar-content');
  if (!sidebarContent) return;

  let html = '';
  const allSectionsExpanded = areAllSidebarSectionsExpanded();
  const toggleAllTitle = allSectionsExpanded ? 'Collapse all sections' : 'Expand all sections';
  const toggleAllLabel = allSectionsExpanded ? '−' : '+';

  // ── Filter bar ──
  html += `<div class="sidebar-filter-bar">
    <div class="sidebar-filter-main">
      <span class="sidebar-filter-label">show all
        <label class="sidebar-filter-inline"><input type="checkbox" id="show-completed-checkbox"${state.showCompleted ? ' checked' : ''}> items</label>
        <label class="sidebar-filter-inline"><input type="checkbox" id="show-all-files-checkbox"${state.showAllFiles ? ' checked' : ''}> files</label>
      </span>
    </div>
    <div class="sidebar-filter-actions">
      <button class="sidebar-collapse-btn" id="collapse-all-btn" type="button" title="Collapse all epics and features" aria-label="Collapse all epics and features">↑</button>
      <button class="sidebar-collapse-btn sidebar-filter-toggle-all" id="sidebar-toggle-all-btn" type="button" aria-label="${escapeHtml(toggleAllTitle)}" title="${escapeHtml(toggleAllTitle)}">${escapeHtml(toggleAllLabel)}</button>
    </div>
  </div>`;

  // ── Tags stay independent of artifact groups ──
  html += renderSidebarSection('tags', 'Tags', buildTagFilterControlHtml(), { keepEmpty: true });

  let planHtml = '';

  // ── Sprint section (Sprint mode only) ──
  if (state.appState === 'sprint') {
    planHtml += renderSprintTree(state.sprintOverviewData || state.sprintPlanData || state.sprintReportData || null);
  }

  // ── Epics section ──
  let epicBodyHtml = '';
  for (const epic of state.treeData) {
    if (!state.showCompleted && isHiddenTerminalStatus(epic.status, 'epic')) continue;
    epicBodyHtml += buildEpicNodeHtml(epic);
  }
  planHtml += renderSidebarSection('epics', 'Epics', epicBodyHtml, { keepEmpty: true });

  // ── Flat sections — only render when data is present ──
  const bugs = Array.isArray(state.hierarchyData?.bugs) ? state.hierarchyData.bugs : [];
  planHtml += renderSidebarSection('bugs', 'Bugs', buildFlatSectionBodyHtml(bugs, 'bug'));

  const changeCards = Array.isArray(state.hierarchyData?.change_cards) ? state.hierarchyData.change_cards : [];
  planHtml += renderSidebarSection('change_cards', 'Change Cards', buildFlatSectionBodyHtml(changeCards, 'change_card'));

  const techDebts = Array.isArray(state.hierarchyData?.tech_debts) ? state.hierarchyData.tech_debts : [];
  planHtml += renderSidebarSection('tech_debt', 'Tech Debt', buildFlatSectionBodyHtml(techDebts, 'tech_debt'));

  const ideas = Array.isArray(state.hierarchyData?.ideas) ? state.hierarchyData.ideas : [];
  planHtml += renderSidebarSection('ideas', 'Ideas', buildFlatSectionHtml('Ideas', ideas, 'idea'));

  const questions = Array.isArray(state.hierarchyData?.questions) ? state.hierarchyData.questions : [];
  planHtml += renderSidebarSection('questions', 'Questions', buildFlatSectionBodyHtml(questions, 'question'));

  html += renderSidebarGroup('group:plan', 'Plan', planHtml);

  const [architectureFolder, productFolder, ...configuredFolders] = normalizedNavigationFolders();
  html += renderSidebarGroup('group:architecture', 'Architecture', buildNavigationFolderBodyHtml(architectureFolder));
  html += renderSidebarGroup('group:product', 'Product', buildNavigationFolderBodyHtml(productFolder));
  for (const folder of configuredFolders) {
    const groupID = navigationFolderGroupID(folder);
    html += renderSidebarGroup(groupID, folder.label || folder.path, buildNavigationFolderBodyHtml(folder));
  }

  // ── Docs browser ──
  html += renderSidebarSection('docs', 'Docs', buildDocsBrowserBodyHtml(), { keepEmpty: true });

  sidebarContent.innerHTML = html;

  // Wire show-completed checkbox
  const showCompletedCb = document.getElementById('show-completed-checkbox');
  if (showCompletedCb) {
    showCompletedCb.onchange = async function() {
      state.showCompleted = this.checked;
      try { localStorage.setItem('shark.viewer.showAllItems', String(this.checked)); } catch (e) {}
      // Refetch hierarchy so terminal-status bugs/change cards/tech debt are
      // included/excluded server-side (mirrors `bug list --all`).
      // Tree entities (epics/features/tasks) continue to be filtered
      // client-side via isHiddenTerminalStatus + showCompleted.
      const tagsArg = state.activeTagFilter.size > 0 ? Array.from(state.activeTagFilter) : undefined;
      try {
        const hierarchy = await apiGetHierarchy(tagsArg, state.showCompleted);
        state.hierarchyData = hierarchy;
        state.treeData = Array.isArray(hierarchy?.epics) ? hierarchy.epics : [];
      } catch (err) {
        showToast('Failed to refresh hierarchy', 'error');
      }
      renderSidebar();
      // If the dashboard is in view, re-render it too so flat sections refresh.
      if (typeof actions.render === 'function') actions.render();
    };
  }
  const showAllFilesCb = document.getElementById('show-all-files-checkbox');
  if (showAllFilesCb) {
    showAllFilesCb.onchange = function() {
      state.showAllFiles = this.checked;
      if (state.showAllFiles) {
        // Auto-expand all epics so Folder files links become visible
        for (const epic of state.treeData) {
          state.expandedEpics.add(epic.key || '');
        }
      }
      renderSidebar();
    };
  }

  const sidebarToggleAllBtn = document.getElementById('sidebar-toggle-all-btn');
  if (sidebarToggleAllBtn) {
    sidebarToggleAllBtn.onclick = function() {
      const expandAll = !areAllSidebarSectionsExpanded();
      setAllSidebarSectionsExpanded(expandAll);
      renderSidebar();
    };
  }

  const collapseAllBtn = document.getElementById('collapse-all-btn');
  if (collapseAllBtn) {
    collapseAllBtn.onclick = function() {
      state.expandedEpics.clear();
      state.expandedFeatures.clear();
      renderSidebar();
    };
  }

  sidebarContent.querySelectorAll('[data-sidebar-section-toggle]').forEach(btn => {
    btn.addEventListener('click', () => {
      const sectionId = btn.getAttribute('data-sidebar-section-toggle');
      if (!sectionId) return;
      toggleSidebarSection(sectionId);
      renderSidebar();
    });
  });

  // ── Wire tag filter chip clicks (E28-F06 REQ-F-017, AC-12, AC-T3) ──
  // No mutation controls — chip list is read-only selection only (AC-T5, REQ-F-018).
  sidebarContent.querySelectorAll('[data-tag-filter-chip]').forEach(chip => {
    chip.addEventListener('click', () => {
      const name = chip.getAttribute('data-tag-filter-chip');
      if (!name) return;
      if (state.activeTagFilter.has(name)) {
        state.activeTagFilter.delete(name);
      } else {
        state.activeTagFilter.add(name);
      }
      // Re-fetch hierarchy with the updated filter (AC-T3: ?tag=a&tag=b repeated params)
      applyTagFilter(Array.from(state.activeTagFilter));
    });
  });

  // Wire event delegation once per render
  // Remove previous listeners by replacing the element's handler.
  // We use a single delegated click listener on sidebar-content.
  sidebarContent.onclick = function(e) {
    // Copy buttons are handled by the global delegation handler — skip here
    if (e.target.closest('.copy-btn')) return;

    const sprintToggle = e.target.closest('[data-sprint-toggle-scope]');
    if (sprintToggle) {
      const scope = sprintToggle.getAttribute('data-sprint-toggle-scope');
      toggleSprintTreeNode(scope);
      return;
    }

    const sprintItem = e.target.closest('[data-sprint-item-key]');
    if (sprintItem) {
      const key = sprintItem.getAttribute('data-sprint-item-key');
      if (key) selectSprintItem(key);
      return;
    }

    const arrowEl = e.target.closest('[data-arrow-key]');
    if (arrowEl) {
      // Expand/collapse — do NOT select
      const key = arrowEl.getAttribute('data-arrow-key');
      const parentNode = arrowEl.closest('.tree-node');
      if (toggleTreeNodeExpansion(parentNode, key)) renderSidebar();
      return;
    }

    // Selection is handled by the nodeEl click handler below

    // Node body click — select entity or doc
    const nodeEl = e.target.closest('[data-select-key]');
    if (nodeEl) {
      const key = nodeEl.getAttribute('data-select-key');
      if (key) {
        if (key.startsWith(FOLDER_KEY_PREFIX)) {
          const folderPath = nodeEl.getAttribute('data-folder-path') || key.slice(FOLDER_KEY_PREFIX.length);
          openFolderView(folderPath);
          return;
        }
        state.selectedKey = key;
        // Doc nodes (italic in sidebar) go to doc_view; all others go to entity_view
        if (nodeEl.classList.contains('tree-node-doc-epic') || nodeEl.classList.contains('tree-node-doc-feature')) {
          state.appState = 'doc_view';
        } else {
          const clickedEntity = findEntityByKey(key);
          state.entityViewTab = 'overview';
          state.appState = 'entity_view';
          state.cameFromSprint = false;
        }
        actions.pushNavState();
        actions.render();
      }
    }
  };
}

export { renderSidebar, renderSidebarGroup, renderSidebarSection };
