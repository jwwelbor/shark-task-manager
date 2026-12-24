'use strict';
import { escapeHtml } from './utils.js';
import { actions, closeSpecModal, openSpecModal, showToast, state } from './state.js';
import { navigateToEntity } from './dashboard-core.js';
import { applySprintPlanFilters, ensureSprintPlanLoaded, ensureSprintReportLoaded, renderSprintPlan, renderSprintReport, toggleSprintPlanSelection } from './sprint-plan-report.js';
import { ensureSprintOverviewLoaded, loadSprintDetailDrawer, renderSprintDetailDrawer, renderSprintOverview } from './sprint-overview.js';

function renderSprintModeControls() {
  const overviewActive = state.sprintViewTab === 'overview' ? ' active' : '';
  const planActive = state.sprintViewTab === 'plan' ? ' active' : '';
  const reportActive = state.sprintViewTab === 'report' ? ' active' : '';
  return `
    <div class="sprint-mode-tabs">
      <button class="sprint-mode-tab${overviewActive}" id="sprint-tab-overview">Overview</button>
      <button class="sprint-mode-tab${planActive}" id="sprint-tab-plan">Plan</button>
      <button class="sprint-mode-tab${reportActive}" id="sprint-tab-report">Report</button>
    </div>`;
}

function renderSprintModePanels() {
  const mainPanel = document.getElementById('sprint-main-panel');
  const drawerPanel = document.getElementById('sprint-detail-panel');
  if (!mainPanel || !drawerPanel) return;

  const overviewPayload = state.sprintOverviewData || null;
  const planPayload = state.sprintPlanData || null;
  const reportPayload = state.sprintReportData || null;
  const activePayload = state.sprintViewTab === 'plan' ? planPayload : state.sprintViewTab === 'report' ? reportPayload : overviewPayload;
  if (state.sprintViewTab === 'overview') {
    if (overviewPayload) {
      mainPanel.innerHTML = renderSprintOverview(overviewPayload);
    } else {
      mainPanel.innerHTML = `<div class="content-placeholder">${state.sprintOverviewError ? escapeHtml(state.sprintOverviewError) : 'Loading sprint overview…'}</div>`;
    }
  } else if (state.sprintViewTab === 'plan') {
    if (planPayload) {
      mainPanel.innerHTML = renderSprintPlan(planPayload, state.sprintPlanFilters, overviewPayload);
    } else {
      mainPanel.innerHTML = `<div class="content-placeholder">${state.sprintPlanError ? escapeHtml(state.sprintPlanError) : 'Loading sprint plan…'}</div>`;
    }
  } else {
    if (reportPayload) {
      mainPanel.innerHTML = renderSprintReport(reportPayload);
    } else {
      mainPanel.innerHTML = `<div class="content-placeholder">${state.sprintReportError ? escapeHtml(state.sprintReportError) : 'Loading sprint report…'}</div>`;
    }
  }

  drawerPanel.innerHTML = renderSprintDetailDrawer(state.sprintSelectedKey, activePayload || overviewPayload);

  mainPanel.querySelectorAll('[data-sprint-item-key]').forEach(el => {
    const key = el.getAttribute('data-sprint-item-key');
    el.addEventListener('click', () => selectSprintItem(key));
    el.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' || ev.key === ' ') {
        ev.preventDefault();
        selectSprintItem(key);
      }
    });
  });

  if (state.sprintViewTab === 'plan') {
    const statusFilter = document.getElementById('sprint-plan-status-filter');
    const agentFilter = document.getElementById('sprint-plan-agent-filter');
    const assignmentFilter = document.getElementById('sprint-plan-assignment-filter');
    const clearFiltersBtn = document.getElementById('sprint-plan-clear-filters');
    if (statusFilter) {
      statusFilter.addEventListener('change', () => applySprintPlanFilters({
        status: statusFilter.value,
        agent: agentFilter ? agentFilter.value : state.sprintPlanFilters.agent,
        assignment: assignmentFilter ? assignmentFilter.value : state.sprintPlanFilters.assignment,
      }));
    }
    if (agentFilter) {
      agentFilter.addEventListener('change', () => applySprintPlanFilters({
        status: statusFilter ? statusFilter.value : state.sprintPlanFilters.status,
        agent: agentFilter.value,
        assignment: assignmentFilter ? assignmentFilter.value : state.sprintPlanFilters.assignment,
      }));
    }
    if (assignmentFilter) {
      assignmentFilter.addEventListener('change', () => applySprintPlanFilters({
        status: statusFilter ? statusFilter.value : state.sprintPlanFilters.status,
        agent: agentFilter ? agentFilter.value : state.sprintPlanFilters.agent,
        assignment: assignmentFilter.value,
      }));
    }
    if (clearFiltersBtn) {
      clearFiltersBtn.addEventListener('click', () => applySprintPlanFilters({ status: '', agent: '', assignment: '' }));
    }

    mainPanel.querySelectorAll('[data-sprint-plan-select-key]').forEach(input => {
      input.addEventListener('change', () => toggleSprintPlanSelection(input.getAttribute('data-sprint-plan-select-key')));
    });

    mainPanel.querySelectorAll('[data-sprint-plan-key]').forEach(row => {
      row.addEventListener('click', () => {
        const key = row.getAttribute('data-sprint-plan-key');
        if (key) selectSprintItem(key);
      });
    });

    const stageBtn = document.getElementById('sprint-plan-stage-btn');
    const removeBtn = document.getElementById('sprint-plan-remove-btn');
    const readyBtn = document.getElementById('sprint-plan-ready-btn');
    const explicitAction = (label) => showToast(`${label} is explicit in Sprint Plan but not wired to a mutation path yet.`);
    if (stageBtn) stageBtn.addEventListener('click', () => explicitAction('Stage selected'));
    if (removeBtn) removeBtn.addEventListener('click', () => explicitAction('Remove selected'));
    if (readyBtn) readyBtn.addEventListener('click', () => explicitAction('Mark ready'));
  }

  const specModalClose = document.getElementById('spec-modal-close');
  if (specModalClose) specModalClose.addEventListener('click', closeSpecModal);
  const specModal = document.getElementById('spec-modal');
  if (specModal) specModal.addEventListener('click', e => { if (e.target === specModal) closeSpecModal(); });

  const specBtn = document.getElementById('sprint-spec-btn');
  if (specBtn && state.sprintSelectedKey) {
    specBtn.addEventListener('click', () => openSpecModal(state.sprintSelectedKey));
  }

  const openEntityBtn = document.getElementById('sprint-open-entity-btn');
  if (openEntityBtn && state.sprintSelectedKey) {
    openEntityBtn.addEventListener('click', () => {
      state.cameFromSprint = true;
      navigateToEntity(state.sprintSelectedKey, true);
    });
  }

  if (state.sprintSelectedKey) {
    loadSprintDetailDrawer(state.sprintSelectedKey);
  }
}

function renderSprintMode() {
  const content = document.getElementById('content');
  if (!content) return;

  const currentMainPlaceholder = state.sprintViewTab === 'plan'
    ? (state.sprintPlanLoading && !state.sprintPlanData ? 'Loading sprint plan…' : state.sprintPlanError || '')
    : state.sprintViewTab === 'report'
      ? (state.sprintReportLoading && !state.sprintReportData ? 'Loading sprint report…' : state.sprintReportError || '')
      : (state.sprintOverviewLoading && !state.sprintOverviewData ? 'Loading sprint overview…' : state.sprintOverviewError || '');

  content.innerHTML = `
    <div class="sprint-mode-shell">
      ${renderSprintModeControls()}
      <div class="sprint-shell">
        <div class="sprint-main-column">
          <div id="sprint-main-panel">
            ${currentMainPlaceholder ? `<div class="content-placeholder">${escapeHtml(currentMainPlaceholder)}</div>` : ''}
          </div>
        </div>
        <div class="sprint-detail-column">
          <div id="sprint-detail-panel">
            ${renderSprintDetailDrawer(state.sprintSelectedKey, state.sprintViewTab === 'plan' ? state.sprintPlanData || state.sprintOverviewData : state.sprintViewTab === 'report' ? state.sprintReportData || state.sprintOverviewData : state.sprintOverviewData)}
          </div>
        </div>
      </div>
    </div>`;

  const overviewTabBtn = document.getElementById('sprint-tab-overview');
  const planTabBtn = document.getElementById('sprint-tab-plan');
  const reportTabBtn = document.getElementById('sprint-tab-report');
  if (overviewTabBtn) overviewTabBtn.addEventListener('click', () => {
    if (state.sprintViewTab !== 'overview') {
      state.sprintViewTab = 'overview';
      actions.pushNavState();
      renderSprintMode();
    }
  });
  if (planTabBtn) planTabBtn.addEventListener('click', () => {
    if (state.sprintViewTab !== 'plan') {
      state.sprintViewTab = 'plan';
      actions.pushNavState();
      renderSprintMode();
    }
  });
  if (reportTabBtn) reportTabBtn.addEventListener('click', () => {
    if (state.sprintViewTab !== 'report') {
      state.sprintViewTab = 'report';
      actions.pushNavState();
      renderSprintMode();
    }
  });

  renderSprintModePanels();

  if (state.sprintViewTab === 'overview') {
    if (!state.sprintOverviewLoaded && !state.sprintOverviewLoading) {
      ensureSprintOverviewLoaded();
    }
  } else if (state.sprintViewTab === 'plan') {
    if (!state.sprintPlanLoaded && !state.sprintPlanLoading) {
      ensureSprintPlanLoaded();
    }
  } else if (state.sprintViewTab === 'report') {
    if (!state.sprintReportLoaded && !state.sprintReportLoading) {
      ensureSprintReportLoaded();
    }
  }
}

function selectSprintItem(key) {
  if (!key) return;
  state.sprintSelectedKey = key;
  state.selectedKey = key;
  state.cameFromSprint = false;
  if (state.appState !== 'sprint') {
    state.appState = 'sprint';
  }
  actions.replaceNavState();
  renderSprintModePanels();
}

export { renderSprintMode, renderSprintModeControls, renderSprintModePanels, selectSprintItem };
