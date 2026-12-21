import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, showToast } from '../components/ui.js';
import { computeGraphLayout, renderGraphRowSvg, GRAPH_ROW_H } from '../components/graph_svg.js';
import { renderRichDiffHtml, renderDiffModeToggleHtml, getDiffMode, setDiffMode } from '../components/diff.js';
import { buildFileTree, appendFileTreeDom } from '../components/file_tree.js';

let graphState = {
  repoId: null,
  commits: [],
  hasMore: false,
  loading: false,
  loadingMore: false,
  error: '',
  loadedOnce: false,
};

let commitInfoCache = null;
let commitInfoLoading = false;
let commitFileDiffCache = null;
let commitFileDiffLoading = false;
let collapsedCommitDirs = new Set();
let filterDebounce = null;

export function resetGraphState(keepFilters = false) {
  graphState = {
    repoId: null,
    commits: [],
    hasMore: false,
    loading: false,
    loadingMore: false,
    error: '',
    loadedOnce: false,
  };
  commitInfoCache = null;
  commitInfoLoading = false;
  commitFileDiffCache = null;
  commitFileDiffLoading = false;
  collapsedCommitDirs = new Set();
  if (!keepFilters) {
    store.graphScope = 'all';
    store.graphQuery = '';
    store.graphAuthor = '';
    store.graphPath = '';
    store.selectedCommitSha = null;
    store.selectedCommitFile = null;
  }
}

export async function ensureGraphLoaded(repoId, ctx, forceReload = false) {
  if (!forceReload && graphState.loadedOnce && graphState.repoId === repoId) {
    return;
  }
  await fetchGraphPage(repoId, false, ctx);
}

async function fetchGraphPage(repoId, append, ctx) {
  if (append) {
    graphState.loadingMore = true;
  } else {
    graphState.repoId = repoId;
    graphState.loading = true;
    graphState.error = '';
    commitInfoCache = null;
    commitFileDiffCache = null;
  }
  if (store.repoTab === 'history') ctx.rerenderTab();

  try {
    const skip = append ? graphState.commits.length : 0;
    const res = await api.repoLog({
      id: repoId,
      scope: store.graphScope || 'all',
      q: store.graphQuery,
      author: store.graphAuthor,
      path: store.graphPath,
      skip,
      limit: 100,
    });
    if (store.activeRepoId !== repoId) return;
    const incoming = res.commits || [];
    graphState.commits = append ? [...graphState.commits, ...incoming] : incoming;
    graphState.hasMore = !!res.has_more;
    graphState.loadedOnce = true;
    graphState.loading = false;
    graphState.loadingMore = false;

    if (!append) {
      const stillInList = graphState.commits.some(c => c.sha === store.selectedCommitSha);
      if (!stillInList) {
        store.selectedCommitSha = graphState.commits[0]?.sha || null;
        store.selectedCommitFile = null;
      }
      if (store.repoTab === 'history') ctx.rerenderTab();
      if (store.selectedCommitSha) {
        await loadCommitInfo(repoId, store.selectedCommitSha, ctx);
      }
    } else if (store.repoTab === 'history') {
      ctx.rerenderTab();
    }
  } catch (err) {
    if (store.activeRepoId !== repoId) return;
    graphState.loading = false;
    graphState.loadingMore = false;
    graphState.error = err.message;
    if (store.repoTab === 'history') ctx.rerenderTab();
  }
}

async function loadCommitInfo(repoId, sha, ctx) {
  if (!sha) {
    commitInfoCache = null;
    commitFileDiffCache = null;
    return;
  }
  commitInfoLoading = true;
  commitInfoCache = null;
  commitFileDiffCache = null;
  collapsedCommitDirs = new Set();
  if (store.repoTab === 'history') ctx.rerenderTab();

  try {
    const info = await api.repoCommitDetail(repoId, sha);
    if (store.activeRepoId !== repoId || store.selectedCommitSha !== sha) return;
    commitInfoCache = info;
    commitInfoLoading = false;
    const files = info.files || [];
    store.selectedCommitFile = files.length ? { path: files[0].path, old_path: files[0].old_path || '' } : null;
    if (store.repoTab === 'history') ctx.rerenderTab();
    if (store.selectedCommitFile) {
      await loadCommitFileDiff(repoId, sha, store.selectedCommitFile, ctx);
    }
  } catch (err) {
    if (store.activeRepoId !== repoId) return;
    commitInfoLoading = false;
    showToast(err.message);
    if (store.repoTab === 'history') ctx.rerenderTab();
  }
}

async function loadCommitFileDiff(repoId, sha, fileRef, ctx) {
  if (!fileRef) {
    commitFileDiffCache = null;
    return;
  }
  commitFileDiffLoading = true;
  commitFileDiffCache = null;
  if (store.repoTab === 'history') ctx.rerenderTab();

  try {
    const res = await api.repoCommitFileDiff(repoId, sha, fileRef.path, fileRef.old_path || '');
    if (
      store.activeRepoId !== repoId ||
      store.selectedCommitSha !== sha ||
      store.selectedCommitFile?.path !== fileRef.path
    ) {
      return;
    }
    commitFileDiffCache = res;
    commitFileDiffLoading = false;
    if (store.repoTab === 'history') ctx.rerenderTab();
  } catch (err) {
    if (store.activeRepoId !== repoId) return;
    commitFileDiffLoading = false;
    commitFileDiffCache = { diff: err.message, is_binary: false, truncated: false };
    if (store.repoTab === 'history') ctx.rerenderTab();
  }
}

function renderRefBadge(rb) {
  let cls = 'ref-badge ';
  if (rb.is_current) cls += 'ref-head';
  else if (rb.kind === 'tag') cls += 'ref-tag';
  else if (rb.kind === 'remote') cls += 'ref-remote';
  else cls += 'ref-local';
  const prefix = rb.kind === 'tag' ? '🏷 ' : rb.is_current ? '● ' : '';
  return `<span class="${cls} mono">${prefix}${escapeHtml(rb.name)}</span>`;
}

function fileStatusBadgeClass(st) {
  switch (st) {
    case 'A': return 'badge-success';
    case 'D': return 'badge-error';
    case 'R':
    case 'C': return 'badge-primary';
    default: return 'badge-warning';
  }
}

export function renderTabHistory(body, detail, ctx) {
  const r = detail.repo;
  const ov = detail.branches || { Locals: [], RemoteGroups: [] };
  const locals = ov.Locals || [];
  const remoteGroups = ov.RemoteGroups || [];

  const hasFilter = !!(store.graphQuery || store.graphAuthor || store.graphPath || (store.graphScope && store.graphScope !== 'all'));

  const scopeOptions = [
    `<option value="all" ${store.graphScope === 'all' ? 'selected' : ''}>全部分支</option>`,
    `<option value="head" ${store.graphScope === 'head' ? 'selected' : ''}>当前分支</option>`,
    ...locals.map(lb => {
      const val = `branch:${lb.Name}`;
      return `<option value="${escapeHtml(val)}" ${store.graphScope === val ? 'selected' : ''}>分支 · ${escapeHtml(lb.Name)}</option>`;
    }),
    ...remoteGroups.flatMap(g =>
      (g.Branches || []).map(rb => {
        const val = `branch:${rb.FullName}`;
        return `<option value="${escapeHtml(val)}" ${store.graphScope === val ? 'selected' : ''}>远端 · ${escapeHtml(rb.FullName)}</option>`;
      })
    ),
  ].join('');

  body.innerHTML = `
    <div class="graph-toolbar">
      <select id="gScopeSel" class="select">${scopeOptions}</select>
      <input id="gQueryInp" class="field-input graph-filter-inp" value="${escapeHtml(store.graphQuery || '')}" placeholder="搜索说明或 SHA..." />
      <input id="gAuthorInp" class="field-input graph-filter-sm" value="${escapeHtml(store.graphAuthor || '')}" placeholder="作者..." />
      <input id="gPathInp" class="field-input graph-filter-sm mono" value="${escapeHtml(store.graphPath || '')}" placeholder="路径..." />
      ${hasFilter ? '<button id="gResetBtn" class="btn btn-xs">重置</button>' : ''}
      <button id="gReloadBtn" class="btn btn-xs" style="margin-left:auto">↻</button>
    </div>

    <div class="graph-layout">
      <div class="subpanel graph-list-panel">
        <div class="subpanel-head">
          <span>提交树</span>
          <span class="mono muted">${graphState.commits.length}${graphState.hasMore ? '+' : ''}</span>
        </div>
        <div id="gCommitList" class="graph-list-scroll"></div>
      </div>

      <div class="subpanel graph-detail-panel">
        <div id="gCommitInspector" class="commit-inspector"></div>
      </div>
    </div>
  `;

  // Wire filter controls
  const triggerFilterReload = (immediate = false) => {
    clearTimeout(filterDebounce);
    const run = () => fetchGraphPage(r.id, false, ctx);
    if (immediate) run();
    else filterDebounce = setTimeout(run, 220);
  };

  body.querySelector('#gScopeSel').onchange = (e) => {
    store.graphScope = e.target.value;
    triggerFilterReload(true);
  };
  body.querySelector('#gQueryInp').oninput = (e) => {
    store.graphQuery = e.target.value;
    triggerFilterReload(false);
  };
  body.querySelector('#gAuthorInp').oninput = (e) => {
    store.graphAuthor = e.target.value;
    triggerFilterReload(false);
  };
  body.querySelector('#gPathInp').oninput = (e) => {
    store.graphPath = e.target.value;
    triggerFilterReload(false);
  };
  const resetBtn = body.querySelector('#gResetBtn');
  if (resetBtn) {
    resetBtn.onclick = () => {
      store.graphScope = 'all';
      store.graphQuery = '';
      store.graphAuthor = '';
      store.graphPath = '';
      triggerFilterReload(true);
    };
  }
  body.querySelector('#gReloadBtn').onclick = () => fetchGraphPage(r.id, false, ctx);

  // Render Commit List + SVG Graph
  const listEl = body.querySelector('#gCommitList');
  if (graphState.loading && !graphState.commits.length) {
    listEl.innerHTML = '<div class="code-view muted">加载提交树...</div>';
  } else if (graphState.error) {
    listEl.innerHTML = `<div class="code-view muted">${escapeHtml(graphState.error)}</div>`;
  } else if (!graphState.commits.length) {
    listEl.innerHTML = '<div class="code-view muted">无匹配提交</div>';
  } else {
    const layout = computeGraphLayout(graphState.commits);
    const frag = document.createDocumentFragment();
    graphState.commits.forEach((c, idx) => {
      const active = store.selectedCommitSha === c.sha;
      const row = document.createElement('div');
      row.className = `graph-row ${active ? 'active' : ''}`;
      row.style.height = `${GRAPH_ROW_H}px`;
      const refsHtml = (c.refs || []).map(renderRefBadge).join('');
      row.innerHTML = `
        <div class="graph-lane-cell" style="width:${layout.svgWidth}px">${renderGraphRowSvg(layout.rows[idx], layout.svgWidth)}</div>
        <div class="graph-main-cell">
          ${refsHtml}
          <span class="graph-subj truncate" title="${escapeHtml(c.subject)}">${escapeHtml(c.subject)}</span>
        </div>
        <div class="graph-meta-cell mono muted">
          <span class="graph-author truncate">${escapeHtml(c.author)}</span>
          <span class="graph-age">${escapeHtml(c.age)}</span>
          <span class="graph-sha">${escapeHtml(c.short)}</span>
        </div>
      `;
      row.onclick = async () => {
        if (store.selectedCommitSha === c.sha && commitInfoCache?.sha === c.sha) return;
        store.selectedCommitSha = c.sha;
        store.selectedCommitFile = null;
        renderTabHistory(body, detail, ctx);
        await loadCommitInfo(r.id, c.sha, ctx);
      };
      frag.appendChild(row);
    });
    listEl.appendChild(frag);

    if (graphState.hasMore) {
      const moreWrap = document.createElement('div');
      moreWrap.className = 'graph-more-wrap';
      moreWrap.innerHTML = `<button id="gMoreBtn" class="btn btn-xs" ${graphState.loadingMore ? 'disabled' : ''}>${graphState.loadingMore ? '加载中...' : '加载更多'}</button>`;
      moreWrap.querySelector('#gMoreBtn').onclick = () => fetchGraphPage(r.id, true, ctx);
      listEl.appendChild(moreWrap);
    }
  }

  // Render Right Inspector
  renderCommitInspector(body.querySelector('#gCommitInspector'), r, ctx);
}

function renderCommitInspector(container, r, ctx) {
  if (!store.selectedCommitSha) {
    container.innerHTML = '<div class="code-view muted">选择左侧提交查看详情</div>';
    return;
  }
  if (commitInfoLoading || !commitInfoCache) {
    container.innerHTML = '<div class="code-view muted">加载提交详情...</div>';
    return;
  }

  const info = commitInfoCache;
  const files = info.files || [];
  const selFile = store.selectedCommitFile;
  const diffMode = getDiffMode();

  const parentsHtml = (info.parents || []).map(p =>
    `<button class="text-btn mono g-jump-parent" data-sha="${escapeHtml(p)}">${escapeHtml(p.slice(0, 7))}</button>`
  ).join(' ');

  const canOp = typeof ctx.onCommitAction === 'function';
  const actionsHtml = `
    <button id="gCopyShaBtn" class="btn btn-xs">复制 SHA</button>
    ${canOp ? `
      <button id="gNewBrBtn" class="btn btn-xs">建分支</button>
      <button id="gNewTagBtn" class="btn btn-xs">打 Tag</button>
      <button id="gCherryBtn" class="btn btn-xs">Cherry-pick</button>
    ` : ''}
  `;

  const selFileObj = files.find(f => selFile && f.path === selFile.path);
  const diffTitle = selFileObj
    ? (selFileObj.old_path ? `${selFileObj.old_path} → ${selFileObj.path}` : selFileObj.path)
    : '-';

  let diffHtml = '<div class="code-view muted">选择文件查看差异</div>';
  if (selFile) {
    if (commitFileDiffLoading) {
      diffHtml = '<div class="code-view muted">加载差异...</div>';
    } else if (commitFileDiffCache) {
      diffHtml = renderRichDiffHtml(commitFileDiffCache.diff, {
        mode: diffMode,
        isBinary: commitFileDiffCache.is_binary,
        truncated: commitFileDiffCache.truncated,
      });
    }
  }

  container.innerHTML = `
    <div class="commit-meta-card">
      <div class="commit-meta-top">
        <div class="commit-subj">${escapeHtml(info.subject)}</div>
        <div class="commit-meta-actions">${actionsHtml}</div>
      </div>
      ${info.body ? `<pre class="commit-body">${escapeHtml(info.body)}</pre>` : ''}
      <div class="commit-meta-line mono muted">
        <span>${escapeHtml(info.short)}</span>
        <span>${escapeHtml(info.author)}${info.email ? ` &lt;${escapeHtml(info.email)}&gt;` : ''}</span>
        <span>${escapeHtml(info.age)}</span>
        ${parentsHtml ? `<span>父: ${parentsHtml}</span>` : '<span>初始提交</span>'}
      </div>
      ${(info.refs && info.refs.length) ? `<div class="commit-ref-row">${info.refs.map(renderRefBadge).join('')}</div>` : ''}
    </div>

    <div class="commit-files-box">
      <div class="subpanel-head">
        <span>变更文件 <span class="mono muted">${files.length}</span> <span class="mono stat-add">+${info.total_add || 0}</span> <span class="mono stat-del">-${info.total_del || 0}</span></span>
        <button id="gToggleFlatBtn" class="text-btn">${store.commitFilesFlat ? '树形' : '平铺'}</button>
      </div>
      <div id="gCommitFiles" class="commit-files-list"></div>
    </div>

    <div class="commit-diff-box">
      <div class="subpanel-head">
        <span class="mono truncate" title="${escapeHtml(diffTitle)}">${escapeHtml(diffTitle)}</span>
        ${renderDiffModeToggleHtml(diffMode)}
      </div>
      <div class="commit-diff-body">${diffHtml}</div>
    </div>
  `;

  // Wire header actions
  container.querySelector('#gCopyShaBtn').onclick = () => {
    if (navigator.clipboard) navigator.clipboard.writeText(info.sha).catch(() => {});
    showToast(`已复制 ${info.short}`);
  };
  if (canOp) {
    container.querySelector('#gNewBrBtn').onclick = () => ctx.onCommitAction('branch', info);
    container.querySelector('#gNewTagBtn').onclick = () => ctx.onCommitAction('tag', info);
    container.querySelector('#gCherryBtn').onclick = () => ctx.onCommitAction('cherry-pick', info);
  }
  container.querySelectorAll('.g-jump-parent').forEach(btn => {
    btn.onclick = async () => {
      const pSha = btn.getAttribute('data-sha');
      store.selectedCommitSha = pSha;
      store.selectedCommitFile = null;
      ctx.rerenderTab();
      await loadCommitInfo(r.id, pSha, ctx);
    };
  });

  // Wire flat/tree toggle
  container.querySelector('#gToggleFlatBtn').onclick = () => {
    store.commitFilesFlat = !store.commitFilesFlat;
    ctx.rerenderTab();
  };

  // Wire diff mode toggle
  container.querySelectorAll('[data-diff-mode]').forEach(btn => {
    btn.onclick = () => {
      setDiffMode(btn.getAttribute('data-diff-mode'));
      ctx.rerenderTab();
    };
  });

  // Render changed files (tree or flat)
  const filesEl = container.querySelector('#gCommitFiles');
  if (!files.length) {
    filesEl.innerHTML = '<div class="sub-row muted">无文件变更</div>';
    return;
  }

  const makeFileRow = (f, label, depth) => {
    const active = selFile && selFile.path === f.path;
    const row = document.createElement('button');
    row.type = 'button';
    row.className = `sub-row commit-file-row ${active ? 'active' : ''}`;
    row.style.paddingLeft = `${10 + depth * 14}px`;
    const statHtml = f.is_binary
      ? '<span class="badge mono">BIN</span>'
      : `<span class="mono file-stat">${f.additions ? `<span class="stat-add">+${f.additions}</span>` : ''}${f.deletions ? ` <span class="stat-del">-${f.deletions}</span>` : ''}</span>`;
    row.innerHTML = `
      <span class="file-row-main">
        <span class="badge mono ${fileStatusBadgeClass(f.status)}">${escapeHtml(f.status)}</span>
        <span class="mono truncate" title="${escapeHtml(f.old_path ? `${f.old_path} -> ${f.path}` : f.path)}">${escapeHtml(label)}</span>
      </span>
      ${statHtml}
    `;
    row.onclick = async () => {
      store.selectedCommitFile = { path: f.path, old_path: f.old_path || '' };
      commitFileDiffCache = null;
      ctx.rerenderTab();
      await loadCommitFileDiff(r.id, info.sha, store.selectedCommitFile, ctx);
    };
    return row;
  };

  if (store.commitFilesFlat) {
    for (const f of files) {
      filesEl.appendChild(makeFileRow(f, f.old_path ? `${f.old_path} → ${f.path}` : f.path, 0));
    }
  } else {
    const tree = buildFileTree(files, x => x.path);
    appendFileTreeDom(filesEl, tree, {
      collapsedSet: collapsedCommitDirs,
      renderFileRow: makeFileRow,
      onToggleDir: () => ctx.rerenderTab(),
    });
  }
}
