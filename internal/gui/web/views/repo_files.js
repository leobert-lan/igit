import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, renderMarkdownHtml } from '../components/ui.js';

let previewCache = null;
let previewRepoId = null;
let previewPath = null;
let collapsedFileDirs = new Set();
let renderedPreviewKey = '';

export function resetFilesState(keepCollapsed = false) {
  previewCache = null;
  previewRepoId = null;
  previewPath = null;
  renderedPreviewKey = '';
  if (!keepCollapsed) {
    collapsedFileDirs = new Set();
  }
}

export async function loadFilePreview(repoId, filePath, onDone, opts = {}) {
  if (!filePath) {
    previewCache = null;
    if (typeof onDone === 'function') onDone();
    return;
  }
  const force = !!opts.force;
  if (!force && previewCache && previewRepoId === repoId && previewPath === filePath) {
    if (typeof onDone === 'function') onDone();
    return;
  }
  previewRepoId = repoId;
  previewPath = filePath;
  if (!opts.silent) {
    previewCache = null;
    renderedPreviewKey = '';
  }
  try {
    const res = await api.repoFile(repoId, filePath);
    if (store.activeRepoId === repoId && store.selectedFile === filePath) {
      previewCache = res;
      if (store.repoTab === 'overview' && typeof onDone === 'function') onDone();
    }
  } catch (err) {
    if (store.activeRepoId === repoId && store.selectedFile === filePath) {
      previewCache = { path: filePath, content: err.message, is_markdown: false };
      if (store.repoTab === 'overview' && typeof onDone === 'function') onDone();
    }
  }
}

function buildRepoFileHierarchy(nodes) {
  const root = { path: '', name: '', is_dir: true, dirs: [], files: [] };
  const dirMap = new Map([['', root]]);

  const ensureDir = (relPath) => {
    if (dirMap.has(relPath)) return dirMap.get(relPath);
    const parts = relPath.split('/');
    const name = parts[parts.length - 1];
    const parentPath = parts.slice(0, -1).join('/');
    const parent = ensureDir(parentPath);
    const node = { path: relPath, name, is_dir: true, dirs: [], files: [] };
    dirMap.set(relPath, node);
    parent.dirs.push(node);
    return node;
  };

  for (const fn of nodes) {
    const clean = String(fn.path || '').replace(/\\/g, '/').replace(/^\/+|\/+$/g, '');
    if (!clean) continue;
    if (fn.is_dir) {
      ensureDir(clean);
    } else {
      const idx = clean.lastIndexOf('/');
      const parentPath = idx > 0 ? clean.slice(0, idx) : '';
      const parent = ensureDir(parentPath);
      parent.files.push({ ...fn, path: clean });
    }
  }
  return { root, allDirPaths: Array.from(dirMap.keys()).filter(Boolean) };
}

export function renderFilePreviewPanel(body) {
  if (!body) body = document.getElementById('rTabBody');
  const panel = body?.querySelector('#rFilePreviewPanel');
  if (!panel) return;

  const sel = store.selectedFile || '';
  const stateKey = previewCache
    ? `${sel}|${previewCache.is_binary ? 'bin' : ''}|${previewCache.is_markdown ? 'md' : 'txt'}|${previewCache.truncated ? 't' : ''}|${previewCache.content || ''}`
    : `${sel}|__loading__`;
  if (renderedPreviewKey === stateKey && panel.childElementCount > 0) {
    return;
  }
  renderedPreviewKey = stateKey;

  let previewHtml = '<div class="code-view muted">选择文件预览</div>';
  if (previewCache) {
    if (previewCache.is_binary) {
      previewHtml = '<div class="code-view muted">二进制文件</div>';
    } else if (previewCache.is_markdown) {
      previewHtml = renderMarkdownHtml(previewCache.content);
    } else {
      previewHtml = `<pre class="code-view">${escapeHtml(previewCache.content)}</pre>`;
    }
  } else if (sel) {
    previewHtml = '<div class="code-view muted">加载中...</div>';
  }

  panel.innerHTML = `
    <div class="subpanel-head">
      <span class="mono truncate" title="${escapeHtml(sel)}">${escapeHtml(sel || '-')}</span>
      ${previewCache?.truncated ? '<span class="badge">已截断</span>' : ''}
    </div>
    ${previewHtml}
  `;
}

function renderFileTreePanel(body, detail, ctx) {
  const files = detail.files || [];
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
      const collapsed = collapsedFileDirs.has(dir.path);
      const row = document.createElement('button');
      row.type = 'button';
      row.className = 'sub-row tree-dir-row mono';
      row.style.paddingLeft = `${10 + depth * 14}px`;
      row.innerHTML = `<span class="truncate"><span class="tree-caret">${collapsed ? '▸' : '▾'}</span> ${escapeHtml(dir.name)}</span>`;
      row.onclick = () => {
        if (collapsedFileDirs.has(dir.path)) collapsedFileDirs.delete(dir.path);
        else collapsedFileDirs.add(dir.path);
        renderFileTreePanel(body, detail, ctx);
      };
      frag.appendChild(row);
      if (!collapsed) {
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
        renderedPreviewKey = '';
        renderFilePreviewPanel(body);
        await loadFilePreview(detail.repo.id, fn.path, () => renderFilePreviewPanel(body));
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
  renderFilePreviewPanel(body);
}
