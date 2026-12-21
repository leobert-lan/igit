import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, renderMarkdownHtml } from '../components/ui.js';

let previewCache = null;
let previewRepoId = null;
let previewPath = null;

export function resetFilesState() {
  previewCache = null;
  previewRepoId = null;
  previewPath = null;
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

export function renderTabFiles(body, detail, ctx) {
  const files = detail.files || [];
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
          <span>文件树</span>
          <span class="mono muted">${files.length}${detail.files_truncated ? '+' : ''}</span>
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

  const list = body.querySelector('#rFileTree');
  for (const fn of files) {
    const row = document.createElement(fn.is_dir ? 'div' : 'button');
    const active = !fn.is_dir && store.selectedFile === fn.path;
    row.className = `sub-row mono ${active ? 'active' : ''}`;
    row.style.paddingLeft = `${10 + fn.depth * 14}px`;
    row.innerHTML = `<span class="truncate">${fn.is_dir ? '▸ ' : ''}${escapeHtml(fn.name)}</span>`;
    if (!fn.is_dir) {
      row.onclick = async () => {
        store.selectedFile = fn.path;
        previewCache = null;
        renderTabFiles(body, detail, ctx);
        await loadFilePreview(detail.repo.id, fn.path, () => ctx.rerenderTab());
      };
    }
    list.appendChild(row);
  }
}
