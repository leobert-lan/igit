import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, showToast, openModal, closeModal } from '../components/ui.js';
import { renderRichDiffHtml, renderDiffModeToggleHtml, getDiffMode, setDiffMode } from '../components/diff.js';
import { buildFileTree, appendFileTreeDom } from '../components/file_tree.js';
import { openQuickIgnoreModal, openIgnoreManagerModal } from '../components/ignore_modal.js';
import { openCommitModal } from '../components/commit_modal.js';

let diffCache = null;
let diffTargetKey = '';
let renderedDiffSig = '';
let collapsedChangeDirs = new Set();

export function resetChangesState() {
  diffCache = null;
  diffTargetKey = '';
  renderedDiffSig = '';
}

export function invalidateChangeDiff() {
  diffTargetKey = '';
}

export function firstChangeTarget(changes) {
  if (!changes) return null;
  if (changes.conflicts?.length) return { section: 'conflict', path: changes.conflicts[0].path };
  if (changes.staged?.length) return { section: 'staged', path: changes.staged[0].path };
  if (changes.unstaged?.length) return { section: 'unstaged', path: changes.unstaged[0].path };
  if (changes.untracked?.length) return { section: 'untracked', path: changes.untracked[0].path };
  return null;
}

export function findBestChangeTarget(changes, prevTarget) {
  if (!changes) return null;
  const sections = [
    ['conflict', changes.conflicts || []],
    ['staged', changes.staged || []],
    ['unstaged', changes.unstaged || []],
    ['untracked', changes.untracked || []],
  ];
  if (prevTarget) {
    const exactList = sections.find(([sec]) => sec === prevTarget.section)?.[1] || [];
    if (exactList.some(x => x.path === prevTarget.path)) {
      return prevTarget;
    }
    // 文件在 staged/unstaged 间移动时（例如点击 + 暂存），优先跟随同一路径
    for (const [sec, list] of sections) {
      if (list.some(x => x.path === prevTarget.path)) {
        return { section: sec, path: prevTarget.path };
      }
    }
  }
  return firstChangeTarget(changes);
}

export async function loadSelectedChangeDiff(repoId, ctx, opts = {}) {
  const sel = store.selectedDiff;
  const body = document.getElementById('rTabBody');
  if (!sel) {
    diffCache = null;
    diffTargetKey = '';
    if (store.repoTab === 'changes' && store.repoDetail) {
      renderChangesDiffPanel(body, store.repoDetail, ctx);
    }
    return;
  }
  const key = `${repoId}:${sel.section}:${sel.path}`;
  if (!opts.force && diffCache && diffTargetKey === key) {
    if (store.repoTab === 'changes' && store.repoDetail) {
      renderChangesDiffPanel(body, store.repoDetail, ctx);
    }
    return;
  }
  const sameTarget = diffTargetKey === key;
  diffTargetKey = key;
  if (!opts.silent || !sameTarget) {
    diffCache = null;
    renderedDiffSig = '';
  }
  try {
    const res = await api.repoDiff(repoId, sel.path, sel.section);
    if (store.activeRepoId === repoId && store.selectedDiff?.path === sel.path && store.selectedDiff?.section === sel.section) {
      diffCache = res;
      if (store.repoTab === 'changes' && store.repoDetail) {
        renderChangesDiffPanel(document.getElementById('rTabBody'), store.repoDetail, ctx);
      }
    }
  } catch (err) {
    if (store.activeRepoId === repoId) {
      diffCache = { diff: err.message };
      if (store.repoTab === 'changes' && store.repoDetail) {
        renderChangesDiffPanel(document.getElementById('rTabBody'), store.repoDetail, ctx);
      }
    }
  }
}

function confirmDiscard(repoId, item, ctx) {
  const isUntracked = item.section === 'untracked';
  openModal(`
    <div class="modal-head"><span>${isUntracked ? '删除未跟踪文件' : '丢弃工作区改动'}</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div class="warn-box">此操作不可撤销</div>
      <div class="mono" style="word-break:break-all">${escapeHtml(item.path)}</div>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-danger">${isUntracked ? '确认删除' : '确认丢弃'}</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      if (isUntracked) {
        await api.discardFiles(repoId, [], [item.path]);
        showToast(`已删除 ${item.path}`);
      } else {
        await api.discardFiles(repoId, [item.path], []);
        showToast(`已还原 ${item.path}`);
      }
      closeModal();
      await ctx.reloadRepo(true, { touchedPaths: [item.path] });
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

function renderSectionHeader(title, count, badgeCls, actionBtnHtml) {
  const el = document.createElement('div');
  el.className = 'chg-sec-head';
  el.innerHTML = `
    <span style="display:flex;align-items:center;gap:6px">
      <span>${escapeHtml(title)}</span>
      <span class="badge mono ${badgeCls}">${count}</span>
    </span>
    <span class="chg-sec-acts">${actionBtnHtml || ''}</span>
  `;
  return el;
}

function collectTreeDirKeys(section, items) {
  const tree = buildFileTree(items, x => x.path);
  const out = [];
  const walk = (n) => {
    for (const d of n.dirs) {
      out.push(`${section}:${d.fullPath}`);
      walk(d);
    }
  };
  walk(tree);
  return out;
}

function renderChangesTopbar(body, detail, ctx) {
  const r = detail.repo;
  const ch = detail.changes || { conflicts: [], staged: [], unstaged: [], untracked: [] };
  const conflicts = ch.conflicts || [];
  const staged = ch.staged || [];
  const unstaged = ch.unstaged || [];
  const untracked = ch.untracked || [];
  const total = conflicts.length + staged.length + unstaged.length + untracked.length;
  const hasConflicts = conflicts.length > 0;
  const commitBtnLabel = staged.length > 0 ? `提交暂存 (${staged.length})` : `提交改动 (${total})`;

  const bar = body.querySelector('#rChangesTopbar');
  if (!bar) return;
  bar.innerHTML = `
    <button id="rOpenCommitBtn" class="btn btn-primary" ${hasConflicts ? 'disabled' : ''}>${escapeHtml(commitBtnLabel)}</button>
    ${unstaged.length + untracked.length > 0 ? '<button id="rStageAllTopBtn" class="btn">全部暂存</button>' : ''}
    ${staged.length > 0 ? '<button id="rUnstageAllTopBtn" class="btn">全部取消暂存</button>' : ''}
    <button id="rManageIgnBtn" class="btn" style="margin-left:auto">.gitignore</button>
  `;

  bar.querySelector('#rOpenCommitBtn').onclick = () => openCommitModal(detail, ctx);
  const stAllTop = bar.querySelector('#rStageAllTopBtn');
  if (stAllTop) {
    stAllTop.onclick = async () => {
      try { await api.stageFiles(r.id, [], true); await ctx.reloadRepo(true, { forceDiff: true }); }
      catch (err) { showToast(err.message); }
    };
  }
  const unstAllTop = bar.querySelector('#rUnstageAllTopBtn');
  if (unstAllTop) {
    unstAllTop.onclick = async () => {
      try { await api.unstageFiles(r.id, [], true); await ctx.reloadRepo(true, { forceDiff: true }); }
      catch (err) { showToast(err.message); }
    };
  }
  bar.querySelector('#rManageIgnBtn').onclick = () => openIgnoreManagerModal(r.id, ctx);
}

function renderChangesDiffPanel(body, detail, ctx) {
  const panel = body?.querySelector('#rChgDiffPanel');
  if (!panel) return;
  const sel = store.selectedDiff;
  const diffMode = getDiffMode();
  const isConflictDiff = sel?.section === 'conflict';

  const sig = `${sel?.section || ''}|${sel?.path || ''}|${isConflictDiff ? 'conflict' : diffMode}|${diffCache ? (diffCache.truncated ? '1:' : '0:') + (diffCache.diff || '') : '__loading__'}`;
  if (renderedDiffSig === sig && panel.childElementCount > 0) {
    return;
  }
  const prevDiffScroll = panel.querySelector('.diff-scroll')?.scrollTop || 0;
  const sameFile = renderedDiffSig.startsWith(`${sel?.section || ''}|${sel?.path || ''}|`);
  renderedDiffSig = sig;

  panel.innerHTML = `
    <div class="subpanel-head">
      <span class="mono truncate" title="${escapeHtml(sel?.path || '')}">${escapeHtml(sel?.path || '-')}</span>
      <div style="display:flex;align-items:center;gap:6px;flex-shrink:0">
        ${isConflictDiff && typeof ctx.onConflictAction === 'function' ? `
          <button class="btn btn-xs r-cf-ours">采用本地</button>
          <button class="btn btn-xs r-cf-theirs">采用对方</button>
          <button class="btn btn-xs btn-primary r-cf-mark">标记已解决</button>
        ` : ''}
        ${!isConflictDiff ? renderDiffModeToggleHtml(diffMode) : ''}
      </div>
    </div>
    ${diffCache
      ? renderRichDiffHtml(diffCache.diff, { mode: isConflictDiff ? 'unified' : diffMode, truncated: diffCache.truncated, isConflict: isConflictDiff })
      : '<div class="code-view muted">加载中...</div>'}
  `;

  if (sameFile && prevDiffScroll > 0) {
    const sc = panel.querySelector('.diff-scroll');
    if (sc) sc.scrollTop = prevDiffScroll;
  }

  panel.querySelectorAll('[data-diff-mode]').forEach(btn => {
    btn.onclick = () => {
      setDiffMode(btn.getAttribute('data-diff-mode'));
      renderChangesDiffPanel(body, detail, ctx);
    };
  });

  if (isConflictDiff && typeof ctx.onConflictAction === 'function') {
    panel.querySelector('.r-cf-ours').onclick = () => ctx.onConflictAction(sel.path, 'ours');
    panel.querySelector('.r-cf-theirs').onclick = () => ctx.onConflictAction(sel.path, 'theirs');
    panel.querySelector('.r-cf-mark').onclick = () => ctx.onConflictAction(sel.path, 'mark');
  }
}

function renderChangesFileList(body, detail, ctx) {
  const r = detail.repo;
  const ch = detail.changes || { conflicts: [], staged: [], unstaged: [], untracked: [] };
  const conflicts = ch.conflicts || [];
  const staged = ch.staged || [];
  const unstaged = ch.unstaged || [];
  const untracked = ch.untracked || [];
  const total = conflicts.length + staged.length + unstaged.length + untracked.length;
  const sel = store.selectedDiff;

  const allDirKeys = [
    ...collectTreeDirKeys('conflict', conflicts),
    ...collectTreeDirKeys('staged', staged),
    ...collectTreeDirKeys('unstaged', unstaged),
    ...collectTreeDirKeys('untracked', untracked),
  ];
  const allDirsCollapsed = allDirKeys.length > 0 && allDirKeys.every(k => collapsedChangeDirs.has(k));

  const head = body.querySelector('#rChgLeftHead');
  const list = body.querySelector('#rChgList');
  if (!head || !list) return;

  const prevScrollTop = list.scrollTop;

  head.innerHTML = `
    <span>改动 <span class="mono muted">${total}</span></span>
    <div style="display:flex;align-items:center;gap:6px">
      ${!store.changesFlat && allDirKeys.length ? `<button id="rChgFoldAllBtn" class="text-btn">${allDirsCollapsed ? '展开' : '折叠'}</button>` : ''}
      <button id="rChgFlatBtn" class="text-btn">${store.changesFlat ? '树形' : '平铺'}</button>
    </div>
  `;

  head.querySelector('#rChgFlatBtn').onclick = () => {
    store.changesFlat = !store.changesFlat;
    renderChangesFileList(body, detail, ctx);
  };
  const foldAllBtn = head.querySelector('#rChgFoldAllBtn');
  if (foldAllBtn) {
    foldAllBtn.onclick = () => {
      if (allDirsCollapsed) collapsedChangeDirs.clear();
      else collapsedChangeDirs = new Set(allDirKeys);
      renderChangesFileList(body, detail, ctx);
    };
  }

  list.innerHTML = '';

  const renderRowFactory = (section, badgeCls) => (item, label, depth) => {
    const active = sel && sel.section === section && sel.path === item.path;
    const row = document.createElement('div');
    row.className = `sub-row chg-row ${active ? 'active' : ''}`;
    row.style.paddingLeft = `${10 + depth * 14}px`;

    let rowActs = '';
    if (section === 'conflict') {
      rowActs = `<button class="row-act-btn r-act-mark" title="标记已解决">✓</button>`;
    } else if (section === 'staged') {
      rowActs = `<button class="row-act-btn r-act-unstage" title="取消暂存">−</button>`;
    } else if (section === 'unstaged') {
      rowActs = `
        <button class="row-act-btn r-act-stage" title="暂存">+</button>
        <button class="row-act-btn r-act-discard" title="丢弃改动">↩</button>
        <button class="row-act-btn r-act-ign" title="忽略...">⊘</button>
      `;
    } else {
      rowActs = `
        <button class="row-act-btn r-act-stage" title="暂存">+</button>
        <button class="row-act-btn r-act-discard" title="删除文件">✕</button>
        <button class="row-act-btn r-act-ign" title="忽略...">⊘</button>
      `;
    }

    const codeLabel = section === 'untracked' ? '?' : (item.code || 'M');
    row.innerHTML = `
      <span class="file-row-main">
        <span class="badge mono ${badgeCls}">${escapeHtml(codeLabel)}</span>
        <span class="mono truncate" title="${escapeHtml(item.path)}">${escapeHtml(label)}</span>
      </span>
      <span class="chg-row-acts">${rowActs}</span>
    `;

    row.onclick = async (e) => {
      if (e.target.closest('.row-act-btn')) return;
      if (store.selectedDiff?.section === section && store.selectedDiff?.path === item.path && diffCache) {
        return;
      }
      store.selectedDiff = { section, path: item.path };
      // 仅更新左侧选中态，不重建文件列表，保留滚动位置
      list.querySelectorAll('.chg-row.active').forEach(el => el.classList.remove('active'));
      row.classList.add('active');
      diffCache = null;
      diffTargetKey = '';
      renderedDiffSig = '';
      renderChangesDiffPanel(body, detail, ctx);
      await loadSelectedChangeDiff(r.id, ctx);
    };

    const bind = (selCls, fn) => {
      const b = row.querySelector(selCls);
      if (b) b.onclick = async (e) => { e.stopPropagation(); await fn(); };
    };
    bind('.r-act-stage', async () => {
      try { await api.stageFiles(r.id, [item.path], false); await ctx.reloadRepo(true, { touchedPaths: [item.path] }); }
      catch (err) { showToast(err.message); }
    });
    bind('.r-act-unstage', async () => {
      try { await api.unstageFiles(r.id, [item.path], false); await ctx.reloadRepo(true, { touchedPaths: [item.path] }); }
      catch (err) { showToast(err.message); }
    });
    bind('.r-act-discard', async () => confirmDiscard(r.id, { section, ...item }, ctx));
    bind('.r-act-ign', async () => openQuickIgnoreModal(r.id, { section, ...item }, ctx));
    bind('.r-act-mark', async () => {
      if (typeof ctx.onConflictAction === 'function') await ctx.onConflictAction(item.path, 'mark');
    });
    return row;
  };

  const renderSection = (section, title, items, badgeCls, headerBtn) => {
    if (!items.length) return;
    const headEl = renderSectionHeader(title, items.length, badgeCls, headerBtn?.html);
    if (headerBtn?.selector) {
      const btn = headEl.querySelector(headerBtn.selector);
      if (btn) btn.onclick = headerBtn.onClick;
    }
    list.appendChild(headEl);

    const makeRow = renderRowFactory(section, badgeCls);
    if (store.changesFlat) {
      for (const it of items) list.appendChild(makeRow(it, it.path, 0));
    } else {
      const tree = buildFileTree(items, x => x.path);
      const secCollapsed = new Set(
        Array.from(collapsedChangeDirs)
          .filter(k => k.startsWith(section + ':'))
          .map(k => k.slice(section.length + 1))
      );
      appendFileTreeDom(list, tree, {
        collapsedSet: secCollapsed,
        renderFileRow: makeRow,
        onToggleDir: () => {
          for (const k of Array.from(collapsedChangeDirs)) {
            if (k.startsWith(section + ':')) collapsedChangeDirs.delete(k);
          }
          for (const p of secCollapsed) collapsedChangeDirs.add(`${section}:${p}`);
          renderChangesFileList(body, detail, ctx);
        },
      });
    }
  };

  renderSection('conflict', '冲突', conflicts, 'badge-error', null);
  renderSection('staged', '已暂存', staged, 'badge-success', {
    html: '<button class="text-btn r-unstage-all">全部取消</button>',
    selector: '.r-unstage-all',
    onClick: async () => {
      try { await api.unstageFiles(r.id, [], true); await ctx.reloadRepo(true, { forceDiff: true }); }
      catch (err) { showToast(err.message); }
    },
  });
  renderSection('unstaged', '未暂存', unstaged, 'badge-warning', {
    html: '<button class="text-btn r-stage-unstaged">全部暂存</button>',
    selector: '.r-stage-unstaged',
    onClick: async () => {
      try { await api.stageFiles(r.id, unstaged.map(x => x.path), false); await ctx.reloadRepo(true, { forceDiff: true }); }
      catch (err) { showToast(err.message); }
    },
  });
  renderSection('untracked', '未跟踪', untracked, '', {
    html: '<button class="text-btn r-stage-untracked">全部暂存</button>',
    selector: '.r-stage-untracked',
    onClick: async () => {
      try { await api.stageFiles(r.id, untracked.map(x => x.path), false); await ctx.reloadRepo(true, { forceDiff: true }); }
      catch (err) { showToast(err.message); }
    },
  });

  list.scrollTop = prevScrollTop;
}

export function renderTabChanges(body, detail, ctx) {
  const r = detail.repo;
  const ch = detail.changes || { conflicts: [], staged: [], unstaged: [], untracked: [] };
  const total = (ch.conflicts?.length || 0) + (ch.staged?.length || 0) + (ch.unstaged?.length || 0) + (ch.untracked?.length || 0);

  if (!total) {
    body.dataset.tabView = 'changes-empty';
    renderedDiffSig = '';
    body.innerHTML = `
      <div class="empty-box">
        <div class="badge badge-success">工作区干净</div>
        <div style="display:flex;gap:8px;margin-top:4px">
          <button id="rEmptyIgnBtn" class="btn btn-xs">管理 .gitignore</button>
          <button id="rEmptyAmendBtn" class="btn btn-xs">修订上次提交 (Amend)</button>
        </div>
      </div>
    `;
    body.querySelector('#rEmptyIgnBtn').onclick = () => openIgnoreManagerModal(r.id, ctx);
    body.querySelector('#rEmptyAmendBtn').onclick = () => openCommitModal(detail, ctx);
    return;
  }

  store.selectedDiff = findBestChangeTarget(ch, store.selectedDiff);

  if (body.dataset.tabView !== 'changes' || !body.querySelector('#rChgList') || !body.querySelector('#rChgDiffPanel')) {
    body.dataset.tabView = 'changes';
    renderedDiffSig = '';
    body.innerHTML = `
      <div id="rChangesTopbar" class="changes-topbar"></div>
      <div class="split-grid-wide">
        <div class="subpanel changes-left-panel">
          <div id="rChgLeftHead" class="subpanel-head"></div>
          <div id="rChgList" class="subpanel-list changes-list-scroll"></div>
        </div>
        <div id="rChgDiffPanel" class="subpanel"></div>
      </div>
    `;
  }

  renderChangesTopbar(body, detail, ctx);
  renderChangesFileList(body, detail, ctx);
  renderChangesDiffPanel(body, detail, ctx);
}
