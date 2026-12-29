import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, showToast } from '../components/ui.js';
import { renderUnifiedFilePreview } from '../components/file_preview.js';

let previewCache = null;
let previewRepoId = null;
let previewPath = null;
let previewLoading = false;
let collapsedFileDirs = new Set();
let extraNodesByDir = new Map();
let loadedLazyDirs = new Set();
let loadingLazyDirs = new Set();
let renderedPreviewKey = '';
let pendingAnchor = '';
let previewViewState = createDefaultPreviewState();

function createDefaultPreviewState() {
  return {
    mode: null,
    wrap: false,
    zoom: 'fit',
    checker: false,
    naturalWidth: 0,
    naturalHeight: 0,
  };
}

export function resetFilesState(keepCollapsed = false) {
  previewCache = null;
  previewRepoId = null;
  previewPath = null;
  previewLoading = false;
  renderedPreviewKey = '';
  pendingAnchor = '';
  previewViewState = createDefaultPreviewState();
  extraNodesByDir = new Map();
  loadedLazyDirs = new Set();
  loadingLazyDirs = new Set();
  if (!keepCollapsed) {
    collapsedFileDirs = new Set();
  }
}

export async function loadFilePreview(repoId, filePath, onDone, opts = {}) {
  if (!filePath) {
    previewCache = null;
    previewLoading = false;
    if (typeof onDone === 'function') onDone();
    return;
  }
  const force = !!opts.force;
  const switchingFile = previewRepoId !== repoId || previewPath !== filePath;
  if (!force && previewCache && !switchingFile) {
    if (typeof onDone === 'function') onDone();
    return;
  }
  previewRepoId = repoId;
  previewPath = filePath;
  if (switchingFile) {
    previewViewState = createDefaultPreviewState();
  }
  if (!opts.silent || switchingFile) {
    previewCache = null;
    previewLoading = true;
    renderedPreviewKey = '';
  }
  try {
    const res = await api.repoFile(repoId, filePath);
    if (store.activeRepoId === repoId && store.selectedFile === filePath) {
      previewCache = res;
      previewLoading = false;
      if (switchingFile && res?.kind === 'svg') {
        previewViewState.checker = true;
      }
      if (store.repoTab === 'overview' && typeof onDone === 'function') onDone();
    }
  } catch (err) {
    if (store.activeRepoId === repoId && store.selectedFile === filePath) {
      previewCache = {
        path: filePath,
        kind: 'code',
        language: 'text',
        content: err.message,
        is_markdown: false,
        is_binary: false,
        size: 0,
      };
      previewLoading = false;
      if (store.repoTab === 'overview' && typeof onDone === 'function') onDone();
    }
  }
}

function collectMergedFileNodes(detail) {
  const base = detail?.files || [];
  if (extraNodesByDir.size === 0) return base;
  const seen = new Map();
  for (const fn of base) {
    const key = String(fn.path || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
    if (key) seen.set(key, fn);
  }
  for (const list of extraNodesByDir.values()) {
    for (const fn of list) {
      const key = String(fn.path || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
      if (key && !seen.has(key)) {
        seen.set(key, fn);
      }
    }
  }
  return Array.from(seen.values());
}

function buildRepoFileHierarchy(nodes) {
  const root = { path: '', name: '', is_dir: true, has_more: false, dirs: [], files: [] };
  const dirMap = new Map([['', root]]);

  const ensureDir = (relPath) => {
    if (dirMap.has(relPath)) return dirMap.get(relPath);
    const parts = relPath.split('/');
    const name = parts[parts.length - 1];
    const parentPath = parts.slice(0, -1).join('/');
    const parent = ensureDir(parentPath);
    const node = { path: relPath, name, is_dir: true, has_more: false, dirs: [], files: [] };
    dirMap.set(relPath, node);
    parent.dirs.push(node);
    return node;
  };

  for (const fn of nodes) {
    const clean = String(fn.path || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
    if (!clean) continue;
    if (fn.is_dir) {
      const dirNode = ensureDir(clean);
      if (fn.has_more && !loadedLazyDirs.has(clean)) {
        dirNode.has_more = true;
      }
    } else {
      const idx = clean.lastIndexOf('/');
      const parentPath = idx > 0 ? clean.slice(0, idx) : '';
      const parent = ensureDir(parentPath);
      parent.files.push({ ...fn, path: clean });
    }
  }

  const expandableDirPaths = [];
  for (const [dirPath, node] of dirMap.entries()) {
    if (!dirPath) continue;
    const isUnloadedLazy = node.has_more && node.dirs.length === 0 && node.files.length === 0 && !loadingLazyDirs.has(dirPath);
    if (isUnloadedLazy) {
      collapsedFileDirs.add(dirPath);
    } else {
      expandableDirPaths.push(dirPath);
    }
  }

  return { root, allDirPaths: expandableDirPaths };
}

function expandAncestorDirs(filePath) {
  const parts = String(filePath || '').replace(/\\/g, '/').split('/').filter(Boolean);
  let cur = '';
  for (let i = 0; i < parts.length - 1; i++) {
    cur = cur ? `${cur}/${parts[i]}` : parts[i];
    collapsedFileDirs.delete(cur);
  }
}

async function navigateToRepoFile(targetPath, anchor, body, detail, ctx) {
  const clean = String(targetPath || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
  if (!clean || !detail?.repo) return;
  pendingAnchor = anchor || '';
  if (store.selectedFile === clean && previewCache && previewPath === clean) {
    if (pendingAnchor) {
      scrollPreviewToAnchor(body, pendingAnchor);
      pendingAnchor = '';
    }
    return;
  }
  store.selectedFile = clean;
  expandAncestorDirs(clean);
  previewCache = null;
  previewLoading = true;
  renderedPreviewKey = '';
  renderFileTreePanel(body, detail, ctx);
  renderFilePreviewPanel(body, detail, ctx);
  await loadFilePreview(detail.repo.id, clean, () => {
    renderFilePreviewPanel(body, detail, ctx);
    if (pendingAnchor) {
      scrollPreviewToAnchor(body, pendingAnchor);
      pendingAnchor = '';
    }
  });
}

function scrollPreviewToAnchor(body, anchorId) {
  if (!body || !anchorId) return;
  const md = body.querySelector('.md-view');
  if (!md) return;
  const target = md.querySelector(`[id="${CSS.escape(anchorId)}"]`);
  if (target) target.scrollIntoView({ behavior: 'smooth', block: 'start' });
}

export function renderFilePreviewPanel(body, detail = store.repoDetail, ctx = null) {
  if (!body) body = document.getElementById('rTabBody');
  const panel = body?.querySelector('#rFilePreviewPanel');
  if (!panel) return;

  const sel = store.selectedFile || '';
  const repoId = detail?.repo?.id || store.activeRepoId || '';
  const vs = previewViewState;
  const stateKey = previewCache
    ? [
        repoId,
        sel,
        previewCache.kind || '',
        previewCache.size || 0,
        previewCache.encoding || '',
        previewCache.raw_supported ? 1 : 0,
        previewCache.raw_too_large ? 1 : 0,
        previewCache.truncated ? 1 : 0,
        vs.mode || '',
        vs.wrap ? 1 : 0,
        vs.zoom,
        vs.checker ? 1 : 0,
        previewCache.content || '',
      ].join('|')
    : `${repoId}|${sel}|${previewLoading ? '__loading__' : '__empty__'}`;

  if (renderedPreviewKey === stateKey && panel.childElementCount > 0) {
    return;
  }
  renderedPreviewKey = stateKey;

  renderUnifiedFilePreview(panel, {
    repoId,
    filePath: sel,
    preview: previewCache,
    loading: previewLoading,
    state: previewViewState,
    onNavigateFile: (targetPath, anchor) => navigateToRepoFile(targetPath, anchor, body, detail || store.repoDetail, ctx),
    onRerender: () => {
      renderedPreviewKey = '';
      renderFilePreviewPanel(body, detail || store.repoDetail, ctx);
    },
  });
}

function renderFileTreePanel(body, detail, ctx) {
  const files = collectMergedFileNodes(detail);
  const { root, allDirPaths } = buildRepoFileHierarchy(files);
  const allCollapsed = allDirPaths.length > 0 && allDirPaths.every(p => collapsedFileDirs.has(p));

  const head = body.querySelector('#rFileTreeHead');
  const list = body.querySelector('#rFileTree');
  if (!head || !list) return;

  const prevScrollTop = list.scrollTop;

  head.innerHTML = `
    <span>文件树 <span class="mono muted">${files.length}${detail.files_truncated ? '+' : ''}</span></span>
    ${allDirPaths.length ? `<button id="rFileToggleAllBtn" class="text-btn">${allCollapsed ? '全部展开' : '全部折叠'}</button>` : ''}
  `;
  const toggleAllBtn = head.querySelector('#rFileToggleAllBtn');
  if (toggleAllBtn) {
    toggleAllBtn.onclick = () => {
      if (allCollapsed) collapsedFileDirs.clear();
      else collapsedFileDirs = new Set(allDirPaths);
      renderFileTreePanel(body, detail, ctx);
    };
  }

  list.innerHTML = '';
  if (!files.length) {
    list.innerHTML = '<div class="sub-row muted">空目录</div>';
    return;
  }

  const frag = document.createDocumentFragment();
  const walk = (node, depth) => {
    for (const dir of node.dirs) {
      const isLoadingDir = loadingLazyDirs.has(dir.path);
      const collapsed = collapsedFileDirs.has(dir.path);
      const row = document.createElement('button');
      row.type = 'button';
      row.className = 'sub-row tree-dir-row mono';
      row.style.paddingLeft = `${10 + depth * 14}px`;
      const caret = isLoadingDir ? '…' : (collapsed ? '▸' : '▾');
      row.innerHTML = `<span class="truncate"><span class="tree-caret">${caret}</span> ${escapeHtml(dir.name)}</span>`;
      row.onclick = async () => {
        if (isLoadingDir) return;
        const needsLazyLoad = dir.has_more && !loadedLazyDirs.has(dir.path);
        if (needsLazyLoad && collapsed) {
          loadingLazyDirs.add(dir.path);
          collapsedFileDirs.delete(dir.path);
          renderFileTreePanel(body, detail, ctx);
          try {
            const res = await api.repoTree(detail.repo.id, dir.path);
            if (store.activeRepoId !== detail.repo.id) return;
            extraNodesByDir.set(dir.path, res.nodes || []);
            loadedLazyDirs.add(dir.path);
          } catch (err) {
            collapsedFileDirs.add(dir.path);
            showToast(err.message);
          } finally {
            loadingLazyDirs.delete(dir.path);
            if (store.activeRepoId === detail.repo.id && store.repoTab === 'overview') {
              renderFileTreePanel(body, detail, ctx);
            }
          }
          return;
        }
        if (collapsedFileDirs.has(dir.path)) collapsedFileDirs.delete(dir.path);
        else collapsedFileDirs.add(dir.path);
        renderFileTreePanel(body, detail, ctx);
      };
      frag.appendChild(row);
      if (!collapsed && !isLoadingDir) {
        walk(dir, depth + 1);
      }
    }
    for (const fn of node.files) {
      const active = store.selectedFile === fn.path;
      const row = document.createElement('button');
      row.type = 'button';
      row.className = `sub-row mono ${active ? 'active' : ''}`;
      row.setAttribute('data-file-path', fn.path);
      row.style.paddingLeft = `${10 + depth * 14}px`;
      row.innerHTML = `<span class="truncate" title="${escapeHtml(fn.path)}">${escapeHtml(fn.name)}</span>`;
      row.onclick = async () => {
        if (store.selectedFile === fn.path && previewCache && previewPath === fn.path) return;
        store.selectedFile = fn.path;
        // 仅切换左侧选中高亮，不重建文件树，保留滚动位置
        list.querySelectorAll('.sub-row.active').forEach(el => el.classList.remove('active'));
        row.classList.add('active');
        previewCache = null;
        previewLoading = true;
        renderedPreviewKey = '';
        renderFilePreviewPanel(body, detail, ctx);
        await loadFilePreview(detail.repo.id, fn.path, () => renderFilePreviewPanel(body, detail, ctx));
      };
      frag.appendChild(row);
    }
  };

  walk(root, 0);
  list.appendChild(frag);
  list.scrollTop = prevScrollTop;
}

export function renderTabFiles(body, detail, ctx) {
  if (body.dataset.tabView !== 'overview' || !body.querySelector('#rFileTree')) {
    body.dataset.tabView = 'overview';
    renderedPreviewKey = '';
    body.innerHTML = `
      <div class="split-grid">
        <div class="subpanel">
          <div id="rFileTreeHead" class="subpanel-head"></div>
          <div id="rFileTree" class="subpanel-list"></div>
        </div>
        <div id="rFilePreviewPanel" class="subpanel"></div>
      </div>
    `;
  }

  renderFileTreePanel(body, detail, ctx);
  renderFilePreviewPanel(body, detail, ctx);
}
