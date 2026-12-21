import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, renderMarkdownHtml } from '../components/ui.js';

let previewCache = null;
let previewRepoId = null;
let previewPath = null;
let collapsedFileDirs = new Set();

export function resetFilesState(keepCollapsed = false) {
  previewCache = null;
  previewRepoId = null;
  previewPath = null;
  if (!keepCollapsed) {
    collapsedFileDirs = new Set();
  }
}

export async function loadFilePreview(repoId, filePath, onDone) {
  if (!filePath) {
    previewCache = null;
    return;
  }
  if (previewCache && previewRepoId === repoId && previewPath === filePath) {
    return;
  }
  previewRepoId = repoId;
  previewPath = filePath;
  previewCache = null;
  try {
    const res = await api.repoFile(repoId, filePath);
    if (store.activeRepoId === repoId && store.selectedFile === filePath) {
      previewCache = res;
      if (store.repoTab === 'overview') onDone();
    }
  } catch (err) {
    if (store.activeRepoId === repoId && store.selectedFile === filePath) {
      previewCache = { path: filePath, content: err.message, is_markdown: false };
      if (store.repoTab === 'overview') onDone();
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

export function renderTabFiles(body, detail, ctx) {
  const files = detail.files || [];
  const { root, allDirPaths } = buildRepoFileHierarchy(files);
  const allCollapsed = allDirPaths.length > 0 && allDirPaths.every(p => collapsedFileDirs.has(p));

  let previewHtml = '<div class="code-view muted">选择文件预览</div>';
  if (previewCache) {
    if (previewCache.is_binary) {
      previewHtml = '<div class="code-view muted">二进制文件</div>';
    } else if (previewCache.is_markdown) {
      previewHtml = renderMarkdownHtml(previewCache.content);
    } else {
      previewHtml = `<pre class="code-view">${escapeHtml(previewCache.content)}</pre>`;
    }
  } else if (store.selectedFile) {
    previewHtml = '<div class="code-view muted">加载中...</div>';
  }

  body.innerHTML = `
    <div class="split-grid">
      <div class="subpanel">
        <div class="subpanel-head">
          <span>文件树 <span class="mono muted">${files.length}${detail.files_truncated ? '+' : ''}</span></span>
          ${allDirPaths.length ? `<button id="rFileToggleAllBtn" class="text-btn">${allCollapsed ? '全部展开' : '全部折叠'}</button>` : ''}
        </div>
        <div id="rFileTree" class="subpanel-list"></div>
      </div>
      <div class="subpanel">
        <div class="subpanel-head">
          <span class="mono truncate">${escapeHtml(store.selectedFile || '-')}</span>
          ${previewCache?.truncated ? '<span class="badge">已截断</span>' : ''}
        </div>
        ${previewHtml}
      </div>
    </div>
  `;

  const toggleAllBtn = body.querySelector('#rFileToggleAllBtn');
  if (toggleAllBtn) {
    toggleAllBtn.onclick = () => {
      if (allCollapsed) {
        collapsedFileDirs.clear();
      } else {
        collapsedFileDirs = new Set(allDirPaths);
      }
      renderTabFiles(body, detail, ctx);
    };
  }

  const list = body.querySelector('#rFileTree');
  if (!files.length) {
    list.innerHTML = '<div class="sub-row muted">空目录</div>';
    return;
  }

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
        renderTabFiles(body, detail, ctx);
      };
      list.appendChild(row);
      if (!collapsed) {
        walk(dir, depth + 1);
      }
    }
    for (const fn of node.files) {
      const active = store.selectedFile === fn.path;
      const row = document.createElement('button');
      row.type = 'button';
      row.className = `sub-row mono ${active ? 'active' : ''}`;
      row.style.paddingLeft = `${10 + depth * 14}px`;
      row.innerHTML = `<span class="truncate" title="${escapeHtml(fn.path)}">${escapeHtml(fn.name)}</span>`;
      row.onclick = async () => {
        store.selectedFile = fn.path;
        previewCache = null;
        renderTabFiles(body, detail, ctx);
        await loadFilePreview(detail.repo.id, fn.path, () => ctx.rerenderTab());
      };
      list.appendChild(row);
    }
  };

  walk(root, 0);
}
