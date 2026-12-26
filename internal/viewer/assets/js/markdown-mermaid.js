'use strict';
import { escapeHtml, parseFrontmatter, renderFrontmatterTable } from './utils.js';

// ============================================================
// E27-F12: Mermaid diagram support
// ============================================================

let __mermaidInitialized = false;
const mermaidPanZoomRegistry = new Map();
const mermaidViewerRegistry = new Map();
let activeMermaidOverlayId = '';
const resizeMermaidObserver = (typeof ResizeObserver !== 'undefined')
  ? new ResizeObserver((entries) => {
      for (const entry of entries) {
        const viewer = entry.target && entry.target.closest
          ? entry.target.closest('.mermaid-viewer')
          : null;
        if (!viewer || viewer.classList.contains('is-collapsed')) continue;
        const instance = mermaidPanZoomRegistry.get(viewer.dataset.mermaidId || '');
        if (!instance) continue;
        instance.resize();
        instance.fit();
        instance.center();
        syncMermaidZoomState(viewer);
      }
    })
  : null;

/**
 * One-time Mermaid initialization. Idempotent. Safe to call repeatedly.
 * Guards against CDN unavailability (REQ-F-004).
 */
function initMermaid() {
  if (__mermaidInitialized) return;
  if (typeof mermaid === 'undefined') return; // CDN unavailable; REQ-F-004
  mermaid.initialize({
    startOnLoad: false,      // D3: SPA mode — manual render per pane
    theme: 'dark',           // REQ-F-007
    securityLevel: 'strict', // REQ-F-008, D4
    // Settings a diagram cannot change. The theme is ours: a light theme's text is
    // unreadable on the viewer's dark page. The rest repeat Mermaid's main defaults.
    secure: ['secure', 'securityLevel', 'startOnLoad', 'maxTextSize', 'suppressErrorRendering', 'maxEdges', 'theme'],
    themeVariables: {
      // Align with --bg-2 / --fg / --accent / --border (REQ-NF-006, viewer.html:12-32)
      background:         '#161920',
      primaryColor:       '#1e222b',
      primaryTextColor:   '#e8eaf0',
      primaryBorderColor: '#2a2f3d',
      lineColor:          '#8a8f9e',
      secondaryColor:     '#252a35',
      tertiaryColor:      '#0d0f12',
      // Mermaid 13's dark theme has its own purple, teal and yellow for these.
      mainBkg:               '#1e222b',
      nodeBorder:            '#4d77ff',
      actorTextColor:        '#e8eaf0', // else a diagram's dark text colour lands on our dark box
      clusterBkg:            '#0d0f12',
      clusterBorder:         '#8a8f9e',
      activationBorderColor: '#4d77ff',
      noteBkgColor:          '#252a35',
      noteTextColor:         '#e8eaf0',
      noteBorderColor:       '#8a8f9e'
    }
  });
  __mermaidInitialized = true;
}

// Mermaid outlines boxes from a colour list; without it most use nodeBorder.
// These diagram types keep the list: colour helps tell their parts apart, and
// json and yaml outlines are almost invisible without it.
const COLOUR_CODED_DIAGRAMS = /^(gitGraph|mindmap|timeline|venn|pie|treemap|kanban|json|yaml)/;

function mermaidRenderOptions(source) {
  if (COLOUR_CODED_DIAGRAMS.test(mermaid.detectType(source))) return undefined;
  return { config: { themeVariables: { borderColorArray: [] } } };
}

function destroyMermaidPanZoom(viewerId) {
  const instance = mermaidPanZoomRegistry.get(viewerId);
  if (instance && typeof instance.destroy === 'function') {
    instance.destroy();
  }
  mermaidPanZoomRegistry.delete(viewerId);
}

function setMermaidPanZoomControlsEnabled(viewer, enabled) {
  if (!viewer) return;
  viewer.querySelectorAll('[data-requires-panzoom="true"]').forEach((button) => {
    button.disabled = !enabled;
  });
}

function syncMermaidZoomState(viewer) {
  if (!viewer) return;
  const instance = mermaidPanZoomRegistry.get(viewer.dataset.mermaidId || '');
  if (!instance) return;
  const pan = instance.getPan ? instance.getPan() : { x: 0, y: 0 };
  const zoom = instance.getZoom ? instance.getZoom() : 0;
  viewer.dataset.zoom = String(zoom);
  viewer.dataset.panX = String(pan.x || 0);
  viewer.dataset.panY = String(pan.y || 0);
}

function scheduleMermaidZoomStateSync(viewer) {
  if (!viewer || viewer.__mermaidSyncScheduled) return;
  viewer.__mermaidSyncScheduled = true;
  window.requestAnimationFrame(() => {
    viewer.__mermaidSyncScheduled = false;
    syncMermaidZoomState(viewer);
  });
}

function resetMermaidZoom(viewerOrId) {
  const viewer = typeof viewerOrId === 'string'
    ? document.querySelector(`.mermaid-viewer[data-mermaid-id="${viewerOrId}"]`)
    : viewerOrId;
  if (!viewer) return;
  const instance = mermaidPanZoomRegistry.get(viewer.dataset.mermaidId || '');
  if (!instance) return;
  instance.resize();
  instance.fit();
  instance.center();
  syncMermaidZoomState(viewer);
}

function initMermaidPanZoom(viewer) {
  if (!viewer) return;
  const viewerId = viewer.dataset.mermaidId || '';
  const svg = viewer.querySelector('.mermaid-viewport svg');
  if (!viewerId || !svg) return;

  destroyMermaidPanZoom(viewerId);

  if (typeof svgPanZoom === 'undefined') {
    viewer.dataset.panZoomReady = 'false';
    setMermaidPanZoomControlsEnabled(viewer, false);
    return;
  }

  svg.removeAttribute('height');
  svg.removeAttribute('width');
  svg.style.width = '100%';
  svg.style.height = '100%';

  const instance = svgPanZoom(svg, {
    panEnabled: true,
    zoomEnabled: true,
    mouseWheelZoomEnabled: true,
    controlIconsEnabled: false,
    dblClickZoomEnabled: true,
    fit: true,
    center: true,
    minZoom: 0.2,
    maxZoom: 20,
    onPan: () => scheduleMermaidZoomStateSync(viewer),
    onZoom: () => scheduleMermaidZoomStateSync(viewer)
  });
  mermaidPanZoomRegistry.set(viewerId, instance);
  viewer.dataset.panZoomReady = 'true';
  setMermaidPanZoomControlsEnabled(viewer, true);
  resetMermaidZoom(viewer);

  const viewport = viewer.querySelector('.mermaid-viewport');
  if (viewport && resizeMermaidObserver) {
    resizeMermaidObserver.observe(viewport);
  }
}

function createMermaidViewer(viewerId, source, svg, options = {}) {
  const wrapper = document.createElement('div');
  wrapper.className = 'mermaid-render-container mermaid-viewer' + (options.overlay ? ' mermaid-viewer-overlay' : '');
  wrapper.dataset.mermaidId = viewerId;
  wrapper.dataset.zoom = '0';
  wrapper.dataset.panX = '0';
  wrapper.dataset.panY = '0';
  wrapper.dataset.panZoomReady = 'false';
  mermaidViewerRegistry.set(viewerId, { source, svg, overlay: !!options.overlay });

  const overlayControls = options.overlay
    ? ''
    : `
        <button class="mermaid-toolbar-btn mermaid-maximize" type="button" data-mermaid-action="maximize" aria-label="Maximize diagram" title="Maximize diagram">⛶</button>
        <button class="mermaid-toolbar-btn mermaid-collapse" type="button" data-mermaid-action="collapse" aria-label="Collapse diagram" title="Collapse diagram" aria-expanded="true">▾</button>
      `;
  wrapper.innerHTML = `
    <div class="mermaid-toolbar" role="toolbar" aria-label="Mermaid diagram controls">
      <button class="mermaid-toolbar-btn mermaid-zoom-in" type="button" data-mermaid-action="zoom-in" data-requires-panzoom="true" aria-label="Zoom in" title="Zoom in">+</button>
      <button class="mermaid-toolbar-btn mermaid-zoom-out" type="button" data-mermaid-action="zoom-out" data-requires-panzoom="true" aria-label="Zoom out" title="Zoom out">−</button>
      <button class="mermaid-toolbar-btn mermaid-reset" type="button" data-mermaid-action="reset" data-requires-panzoom="true" aria-label="Reset zoom" title="Reset zoom">⟲</button>
      ${overlayControls}
    </div>
    <div class="mermaid-viewport" data-mermaid-viewport></div>
  `;
  const viewport = wrapper.querySelector('.mermaid-viewport');
  if (viewport) viewport.innerHTML = svg;
  wireMermaidViewerControls(wrapper);
  return wrapper;
}

function wireMermaidViewerControls(viewer) {
  if (!viewer) return;
  viewer.querySelectorAll('[data-mermaid-action]').forEach((button) => {
    button.addEventListener('click', () => {
      const action = button.getAttribute('data-mermaid-action');
      const instance = mermaidPanZoomRegistry.get(viewer.dataset.mermaidId || '');
      if (action === 'zoom-in' && instance) {
        instance.zoomIn();
        syncMermaidZoomState(viewer);
      } else if (action === 'zoom-out' && instance) {
        instance.zoomOut();
        syncMermaidZoomState(viewer);
      } else if (action === 'reset') {
        resetMermaidZoom(viewer);
      } else if (action === 'maximize') {
        openMermaidOverlay(viewer);
      } else if (action === 'collapse') {
        toggleMermaidCollapse(viewer);
      }
    });
  });
}

function toggleMermaidCollapse(viewer) {
  if (!viewer) return;
  const collapsed = !viewer.classList.contains('is-collapsed');
  viewer.classList.toggle('is-collapsed', collapsed);
  const button = viewer.querySelector('[data-mermaid-action="collapse"]');
  if (button) {
    button.setAttribute('aria-expanded', collapsed ? 'false' : 'true');
    button.setAttribute('aria-label', collapsed ? 'Expand diagram' : 'Collapse diagram');
    button.setAttribute('title', collapsed ? 'Expand diagram' : 'Collapse diagram');
    button.textContent = collapsed ? '▸' : '▾';
  }
  if (!collapsed) resetMermaidZoom(viewer);
}

function openMermaidOverlay(viewerOrId) {
  const viewer = typeof viewerOrId === 'string'
    ? document.querySelector(`.mermaid-viewer[data-mermaid-id="${viewerOrId}"]`)
    : viewerOrId;
  if (!viewer) return;
  const sourceId = viewer.dataset.mermaidId || '';
  const meta = mermaidViewerRegistry.get(sourceId);
  if (!meta) return;

  closeMermaidOverlay();
  const overlayId = sourceId + '-overlay';
  activeMermaidOverlayId = overlayId;

  const overlay = document.createElement('div');
  overlay.className = 'mermaid-overlay';
  overlay.setAttribute('role', 'dialog');
  overlay.setAttribute('aria-modal', 'true');
  overlay.innerHTML = `
    <div class="mermaid-overlay-shell">
      <div class="mermaid-overlay-header">
        <button class="mermaid-overlay-close" type="button" aria-label="Close maximized diagram">Close</button>
      </div>
      <div class="mermaid-overlay-body"></div>
    </div>
  `;

  const overlayBody = overlay.querySelector('.mermaid-overlay-body');
  const overlayViewer = createMermaidViewer(overlayId, meta.source, meta.svg, { overlay: true });
  if (overlayBody) overlayBody.appendChild(overlayViewer);
  document.body.appendChild(overlay);
  overlay.querySelector('.mermaid-overlay-close')?.addEventListener('click', closeMermaidOverlay);
  overlay.addEventListener('click', (event) => {
    if (event.target === overlay) closeMermaidOverlay();
  });
  initMermaidPanZoom(overlayViewer);
}

function closeMermaidOverlay() {
  const overlay = document.querySelector('.mermaid-overlay');
  if (!overlay) return;
  if (activeMermaidOverlayId) {
    destroyMermaidPanZoom(activeMermaidOverlayId);
    mermaidViewerRegistry.delete(activeMermaidOverlayId);
    activeMermaidOverlayId = '';
  }
  overlay.remove();
}

/**
 * Post-processes all <pre><code class="language-mermaid"> blocks inside rootEl,
 * replacing each with a rendered SVG in a .mermaid-render-container div.
 * Per-block try/catch ensures one bad block never breaks siblings (REQ-F-002, D6).
 * Falls through silently when Mermaid CDN is unavailable (REQ-F-004).
 * @param {HTMLElement} rootEl
 */
async function renderMermaidIn(rootEl) {
  if (!rootEl) return;
  if (typeof mermaid === 'undefined') return; // REQ-F-004: leave <pre><code> as-is
  initMermaid();

  const codeBlocks = rootEl.querySelectorAll('pre > code.language-mermaid');
  for (const codeEl of codeBlocks) {
    const preEl = codeEl.parentElement;
    const source = codeEl.textContent || '';

    try {
      const id = 'mmd-' + Math.random().toString(36).slice(2, 10);
      const { svg } = await mermaid.render(id, source, mermaidRenderOptions(source));
      const wrapper = createMermaidViewer(id, source, svg);
      preEl.parentElement.replaceChild(wrapper, preEl);
      initMermaidPanZoom(wrapper);
    } catch (err) {
      // REQ-F-003: per-block fallback — show escaped raw source + error banner
      const wrapper = document.createElement('div');
      wrapper.className = 'mermaid-render-container';
      wrapper.innerHTML =
        '<div class="mermaid-error-banner">Mermaid render failed: ' +
          escapeHtml(String(err && err.message || err)) +
        '</div>' +
        '<pre style="white-space:pre-wrap">' + escapeHtml(source) + '</pre>';
      preEl.parentElement.replaceChild(wrapper, preEl);
    }
  }
}

function renderMarkdownFromString(rawContent, paneEl) {
  if (!paneEl) return;

  const { frontmatter, body } = parseFrontmatter(rawContent);

  // Build main content area.
  const contentWrapper = document.createElement('div');
  contentWrapper.className = 'edit-content-wrapper';

  if (typeof marked === 'undefined') {
    // Fallback: Markdown renderer unavailable — show escaped raw text with warning banner.
    contentWrapper.innerHTML = `
      <div class="error-banner" style="margin-bottom:12px">
        <span class="error-banner-msg">Markdown renderer unavailable. Showing raw content.</span>
      </div>
      <pre class="markdown-body" style="white-space:pre-wrap">${escapeHtml(rawContent)}</pre>`;
  } else if (typeof DOMPurify === 'undefined') {
    // Fail closed: refuse to render HTML when DOMPurify is missing.
    contentWrapper.innerHTML = `
      <div class="error-banner" style="margin-bottom:12px">
        <span class="error-banner-msg">HTML sanitizer unavailable (DOMPurify missing). Refusing to render Markdown content.</span>
      </div>`;
  } else {
    const mdDiv = document.createElement('div');
    mdDiv.className = 'markdown-body';
    const sanitizeOpts = { FORBID_TAGS: ['style'], FORBID_ATTR: ['style'], USE_PROFILES: { html: true } };
    if (frontmatter) {
      mdDiv.innerHTML = renderFrontmatterTable(frontmatter) + DOMPurify.sanitize(marked.parse(body), sanitizeOpts);
    } else {
      mdDiv.innerHTML = DOMPurify.sanitize(marked.parse(rawContent), sanitizeOpts);
    }
    contentWrapper.appendChild(mdDiv);
    // E27-F12: post-process mermaid fences after marked has produced
    // <pre><code class="language-mermaid"> blocks. Async, fire-and-forget;
    // failures are isolated per block (REQ-F-002, REQ-F-003).
    renderMermaidIn(mdDiv);
  }

  // Populate pane with content.
  paneEl.innerHTML = '';
  paneEl.appendChild(contentWrapper);

  // Update the inline Edit button label back to '✎ Edit' (view mode restored).
  // The button lives in the parent spec-pane-header, not in the toggle bar (AC-002.1).
  const inlineEditBtn = document.getElementById('ev-inline-edit');
  if (inlineEditBtn) {
    inlineEditBtn.textContent = '\u270e Edit';
    inlineEditBtn.disabled = false;
  }
}

export { __mermaidInitialized, activeMermaidOverlayId, closeMermaidOverlay, createMermaidViewer, destroyMermaidPanZoom, initMermaid, initMermaidPanZoom, mermaidPanZoomRegistry, mermaidRenderOptions, mermaidViewerRegistry, openMermaidOverlay, renderMarkdownFromString, renderMermaidIn, resetMermaidZoom, resizeMermaidObserver, scheduleMermaidZoomStateSync, setMermaidPanZoomControlsEnabled, syncMermaidZoomState, toggleMermaidCollapse, wireMermaidViewerControls };
