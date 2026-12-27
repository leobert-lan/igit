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
  version: 0,
};

let commitInfoCache = null;
let commitInfoLoading = false;
let commitFileDiffCache = null;
let commitFileDiffLoading = false;
let collapsedCommitDirs = new Set();
let filterDebounce = null;
let lastScopeOptionsSig = '';
let lastGraphListSig = '';
let lastInspectorSig = '';

export function resetGraphState(keepFilters = false) {
  graphState = {
    repoId: null,
    commits: [],
    hasMore: false,
    loading: false,
    loadingMore: false,
    error: '',
    loadedOnce: false,
    version: 0,
  };
  commitInfoCache = null;
  commitInfoLoading = false;
  commitFileDiffCache = null;
  commitFileDiffLoading = false;
  collapsedCommitDirs = new Set();
  lastScopeOptionsSig = '';
  lastGraphListSig = '';
  lastInspectorSig = '';
  if (!keepFilters) {
    store.graphScope = 'all';
    store.graphQuery = '';
    store.graphAuthor = '';
    store.graphPath = '';
    store.selectedCommitSha = null;
    store.selectedCommitFile = null;
  }
}

export function markGraphStale() {
  graphState.loadedOnce = false;
}

export async function ensureGraphLoaded(repoId, ctx, forceReload = false) {
  if (!forceReload && graphState.loadedOnce && graphState.repoId === repoId) {
    return;
  }
  await fetchGraphPage(repoId, false, ctx);
}

function activeGraphBody() {
  if (store.repoTab !== 'history') return null;
  const body = document.getElementById('rTabBody');
  return body && body.dataset.tabView === 'history' ? body : null;
}

async function fetchGraphPage(repoId, append, ctx) {
  const prevSelected = store.selectedCommitSha;
  if (append) {
    graphState.loadingMore = true;
    const moreBtn = document.getElementById('gMoreBtn');
    if (moreBtn) {
      moreBtn.disabled = true;
      moreBtn.textContent = '加载中...';
    }
  } else {
    graphState.repoId = repoId;
    graphState.loading = true;
    graphState.error = '';
    const body = activeGraphBody();
    if (body && !graphState.commits.length) {
      renderGraphListPanel(body, store.repoDetail?.repo, ctx, { preserveScroll: false });
    }
  }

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
    graphState.version++;

    const body = activeGraphBody();
    const repoObj = store.repoDetail?.repo;

    if (!append) {
      const stillInList = graphState.commits.some(c => c.sha === store.selectedCommitSha);
      if (!stillInList) {
        store.selectedCommitSha = graphState.commits[0]?.sha || null;
        store.selectedCommitFile = null;
        commitInfoCache = null;
        commitFileDiffCache = null;
      }
      if (body && repoObj) {
        renderGraphListPanel(body, repoObj, ctx, { preserveScroll: stillInList && prevSelected === store.selectedCommitSha, force: true });
      }
      if (store.selectedCommitSha) {
        if (!commitInfoCache || commitInfoCache.sha !== store.selectedCommitSha) {
          await loadCommitInfo(repoId, store.selectedCommitSha, ctx);
        } else if (body && repoObj) {
          // 同步最新 refs（例如刚打完 Tag 或建完分支）
          const matched = graphState.commits.find(c => c.sha === store.selectedCommitSha);
          if (matched && JSON.stringify(matched.refs || []) !== JSON.stringify(commitInfoCache.refs || [])) {
            commitInfoCache.refs = matched.refs || [];
            lastInspectorSig = '';
          }
          renderCommitInspector(body.querySelector('#gCommitInspector'), repoObj, ctx);
        }
      } else if (body && repoObj) {
        renderCommitInspector(body.querySelector('#gCommitInspector'), repoObj, ctx);
      }
    } else if (body && repoObj) {
      renderGraphListPanel(body, repoObj, ctx, { preserveScroll: true, force: true });
    }
  } catch (err) {
    if (store.activeRepoId !== repoId) return;
    graphState.loading = false;
    graphState.loadingMore = false;
    graphState.error = err.message;
    const body = activeGraphBody();
    if (body && store.repoDetail?.repo) {
      renderGraphListPanel(body, store.repoDetail.repo, ctx, { preserveScroll: false });
    }
  }
}

async function loadCommitInfo(repoId, sha, ctx) {
  const updateInspectorOnly = () => {
    const body = activeGraphBody();
    if (body && store.repoDetail?.repo) {
      renderCommitInspector(body.querySelector('#gCommitInspector'), store.repoDetail.repo, ctx);
    }
  };

  if (!sha) {
    commitInfoCache = null;
    commitFileDiffCache = null;
    updateInspectorOnly();
    return;
  }
  commitInfoLoading = true;
  commitInfoCache = null;
  commitFileDiffCache = null;
  collapsedCommitDirs = new Set();
  updateInspectorOnly();

  try {
    const info = await api.repoCommitDetail(repoId, sha);
    if (store.activeRepoId !== repoId || store.selectedCommitSha !== sha) return;
    commitInfoCache = info;
    commitInfoLoading = false;
    const files = info.files || [];
    store.selectedCommitFile = files.length ? { path: files[0].path, old_path: files[0].old_path || '' } : null;
    updateInspectorOnly();
    if (store.selectedCommitFile) {
      await loadCommitFileDiff(repoId, sha, store.selectedCommitFile, ctx);
    }
  } catch (err) {
    if (store.activeRepoId !== repoId) return;
    commitInfoLoading = false;
    showToast(err.message);
    updateInspectorOnly();
  }
}

async function loadCommitFileDiff(repoId, sha, fileRef, ctx) {
  const updateDiffOnly = () => {
    const body = activeGraphBody();
    const inspector = body?.querySelector('#gCommitInspector');
    if (inspector) renderCommitDiffBox(inspector);
  };

  if (!fileRef) {
    commitFileDiffCache = null;
    updateDiffOnly();
    return;
  }
  commitFileDiffLoading = true;
  commitFileDiffCache = null;
  updateDiffOnly();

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
    updateDiffOnly();
  } catch (err) {
    if (store.activeRepoId !== repoId) return;
    commitFileDiffLoading = false;
    commitFileDiffCache = { diff: err.message, is_binary: false, truncated: false };
    updateDiffOnly();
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

function syncGraphToolbar(body, detail) {
  const ov = detail.branches || { Locals: [], RemoteGroups: [] };
  const locals = ov.Locals || [];
  const remoteGroups = ov.RemoteGroups || [];

  const optSig = JSON.stringify([
    locals.map(x => x.Name),
    remoteGroups.map(g => (g.Branches || []).map(b => b.FullName)),
  ]);
  const scopeSel = body.querySelector('#gScopeSel');
  if (scopeSel && optSig !== lastScopeOptionsSig) {
    lastScopeOptionsSig = optSig;
    scopeSel.innerHTML = [
      '<option value="all">全部分支</option>',
      '<option value="head">当前分支</option>',
      ...locals.map(lb => `<option value="${escapeHtml(`branch:${lb.Name}`)}">分支 · ${escapeHtml(lb.Name)}</option>`),
      ...remoteGroups.flatMap(g =>
        (g.Branches || []).map(rb => `<option value="${escapeHtml(`branch:${rb.FullName}`)}">远端 · ${escapeHtml(rb.FullName)}</option>`)
      ),
    ].join('');
  }
  if (scopeSel && scopeSel.value !== (store.graphScope || 'all')) {
    scopeSel.value = store.graphScope || 'all';
  }

  const syncInp = (id, val) => {
    const el = body.querySelector(id);
    if (el && document.activeElement !== el && el.value !== val) {
      el.value = val;
    }
  };
  syncInp('#gQueryInp', store.graphQuery || '');
  syncInp('#gAuthorInp', store.graphAuthor || '');
  syncInp('#gPathInp', store.graphPath || '');

  const hasFilter = !!(store.graphQuery || store.graphAuthor || store.graphPath || (store.graphScope && store.graphScope !== 'all'));
  const resetBtn = body.querySelector('#gResetBtn');
  if (resetBtn) resetBtn.classList.toggle('hidden', !hasFilter);
}

function currentGraphListSig() {
  return [
    graphState.repoId || '',
    graphState.version,
    graphState.loading ? 1 : 0,
    graphState.loadingMore ? 1 : 0,
    graphState.hasMore ? 1 : 0,
    graphState.error || '',
    graphState.commits.length,
    store.selectedCommitSha || '',
  ].join('|');
}

function renderGraphListPanel(body, r, ctx, opts = {}) {
  const countEl = body.querySelector('#gCommitCount');
  const listEl = body.querySelector('#gCommitList');
  if (!listEl) return;

  const listSig = currentGraphListSig();
  if (!opts.force && listSig === lastGraphListSig && listEl.childElementCount > 0) {
    return;
  }
  lastGraphListSig = listSig;

  const prevScrollTop = opts.preserveScroll ? listEl.scrollTop : 0;
  if (countEl) {
    countEl.textContent = `${graphState.commits.length}${graphState.hasMore ? '+' : ''}`;
  }

  listEl.innerHTML = '';
  if (graphState.loading && !graphState.commits.length) {
    listEl.innerHTML = '<div class="code-view muted">加载提交树...</div>';
    return;
  }
  if (graphState.error) {
    listEl.innerHTML = `<div class="code-view muted">${escapeHtml(graphState.error)}</div>`;
    return;
  }
  if (!graphState.commits.length) {
    listEl.innerHTML = '<div class="code-view muted">无匹配提交</div>';
    return;
  }

  const layout = computeGraphLayout(graphState.commits);
  const frag = document.createDocumentFragment();
  graphState.commits.forEach((c, idx) => {
    const active = store.selectedCommitSha === c.sha;
    const row = document.createElement('div');
    row.className = `graph-row ${active ? 'active' : ''}`;
    row.setAttribute('data-sha', c.sha);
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
      // 仅切换左侧提交列表选中态，不重建 SVG 与提交列表，保留滚动位置
      listEl.querySelectorAll('.graph-row.active').forEach(el => el.classList.remove('active'));
      row.classList.add('active');
      lastGraphListSig = currentGraphListSig();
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

  if (opts.preserveScroll) {
    listEl.scrollTop = prevScrollTop;
  }
}

export function renderTabHistory(body, detail, ctx) {
  const r = detail.repo;

  if (body.dataset.tabView !== 'history' || !body.querySelector('#gCommitList')) {
    body.dataset.tabView = 'history';
    lastScopeOptionsSig = '';
    lastGraphListSig = '';
    lastInspectorSig = '';
    body.innerHTML = `
      <div class="graph-toolbar">
        <select id="gScopeSel" class="select"></select>
        <input id="gQueryInp" class="field-input graph-filter-inp" placeholder="搜索说明或 SHA..." />
        <input id="gAuthorInp" class="field-input graph-filter-sm" placeholder="作者..." />
        <input id="gPathInp" class="field-input graph-filter-sm mono" placeholder="路径..." />
        <button id="gResetBtn" class="btn btn-xs hidden">重置</button>
        <button id="gReloadBtn" class="btn btn-xs" style="margin-left:auto">↻</button>
      </div>

      <div class="graph-layout">
        <div class="subpanel graph-list-panel">
          <div class="subpanel-head">
            <span>提交树</span>
            <span id="gCommitCount" class="mono muted">0</span>
          </div>
          <div id="gCommitList" class="graph-list-scroll"></div>
        </div>

        <div class="subpanel graph-detail-panel">
          <div id="gCommitInspector" class="commit-inspector"></div>
        </div>
      </div>
    `;

    const triggerFilterReload = (immediate = false) => {
      syncGraphToolbar(body, store.repoDetail || detail);
      clearTimeout(filterDebounce);
      const run = () => {
        const curRepo = store.repoDetail?.repo;
        if (curRepo) fetchGraphPage(curRepo.id, false, ctx);
      };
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
    body.querySelector('#gResetBtn').onclick = () => {
      store.graphScope = 'all';
      store.graphQuery = '';
      store.graphAuthor = '';
      store.graphPath = '';
      triggerFilterReload(true);
    };
    body.querySelector('#gReloadBtn').onclick = () => {
      const curRepo = store.repoDetail?.repo;
      if (curRepo) fetchGraphPage(curRepo.id, false, ctx);
    };
  }

  syncGraphToolbar(body, detail);
  renderGraphListPanel(body, r, ctx, { preserveScroll: true });
  renderCommitInspector(body.querySelector('#gCommitInspector'), r, ctx);
}

function renderCommitDiffBox(inspector) {
  const diffBox = inspector?.querySelector('#gCommitDiffBox');
  if (!diffBox || !commitInfoCache) return;

  const files = commitInfoCache.files || [];
  const selFile = store.selectedCommitFile;
  const diffMode = getDiffMode();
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

  diffBox.innerHTML = `
    <div class="subpanel-head">
      <span class="mono truncate" title="${escapeHtml(diffTitle)}">${escapeHtml(diffTitle)}</span>
      ${renderDiffModeToggleHtml(diffMode)}
    </div>
    <div class="commit-diff-body">${diffHtml}</div>
  `;

  diffBox.querySelectorAll('[data-diff-mode]').forEach(btn => {
    btn.onclick = () => {
      setDiffMode(btn.getAttribute('data-diff-mode'));
      renderCommitDiffBox(inspector);
    };
  });
}

function renderCommitFilesPanel(inspector, r, ctx) {
  const filesEl = inspector?.querySelector('#gCommitFiles');
  const toggleBtn = inspector?.querySelector('#gToggleFlatBtn');
  if (!filesEl || !commitInfoCache) return;

  const info = commitInfoCache;
  const files = info.files || [];
  const selFile = store.selectedCommitFile;
  const prevScrollTop = filesEl.scrollTop;

  if (toggleBtn) {
    toggleBtn.textContent = store.commitFilesFlat ? '树形' : '平铺';
  }

  filesEl.innerHTML = '';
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
      if (store.selectedCommitFile?.path === f.path && commitFileDiffCache) return;
      store.selectedCommitFile = { path: f.path, old_path: f.old_path || '' };
      // 仅更新变更文件列表的选中态，只刷新下方 Diff 面板
      filesEl.querySelectorAll('.commit-file-row.active').forEach(el => el.classList.remove('active'));
      row.classList.add('active');
      commitFileDiffCache = null;
      renderCommitDiffBox(inspector);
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
      onToggleDir: () => renderCommitFilesPanel(inspector, r, ctx),
    });
  }
  filesEl.scrollTop = prevScrollTop;
}

function renderCommitInspector(container, r, ctx) {
  if (!container) return;
  const sig = [
    r?.id || '',
    store.selectedCommitSha || '',
    commitInfoLoading ? 1 : 0,
    commitInfoCache?.sha || '',
    commitInfoCache?.files?.length || 0,
  ].join('|');
  if (sig === lastInspectorSig && container.childElementCount > 0) {
    return;
  }
  lastInspectorSig = sig;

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

    <div id="gCommitDiffBox" class="commit-diff-box"></div>
  `;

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
      const listEl = document.getElementById('gCommitList');
      if (listEl) {
        listEl.querySelectorAll('.graph-row.active').forEach(el => el.classList.remove('active'));
        const targetRow = listEl.querySelector(`.graph-row[data-sha="${CSS.escape(pSha)}"]`);
        if (targetRow) {
          targetRow.classList.add('active');
          targetRow.scrollIntoView({ block: 'nearest' });
        }
      }
      lastGraphListSig = currentGraphListSig();
      await loadCommitInfo(r.id, pSha, ctx);
    };
  });

  container.querySelector('#gToggleFlatBtn').onclick = () => {
    store.commitFilesFlat = !store.commitFilesFlat;
    renderCommitFilesPanel(container, r, ctx);
  };

  renderCommitFilesPanel(container, r, ctx);
  renderCommitDiffBox(container);
}
