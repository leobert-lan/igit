import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, showToast, openModal, closeModal } from '../components/ui.js';
import { renderRichDiffHtml, renderDiffModeToggleHtml, getDiffMode, setDiffMode } from '../components/diff.js';
import { buildFileTree, appendFileTreeDom } from '../components/file_tree.js';
import { openQuickIgnoreModal, openIgnoreManagerModal } from '../components/ignore_modal.js';
import { openCommitModal } from '../components/commit_modal.js';

let diffCache = null;
let diffTargetKey = '';
let collapsedChangeDirs = new Set();

export function resetChangesState() {
  diffCache = null;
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

export async function loadSelectedChangeDiff(repoId, ctx) {
  const sel = store.selectedDiff;
  if (!sel) {
    diffCache = null;
    return;
  }
  const key = `${repoId}:${sel.section}:${sel.path}`;
  if (diffCache && diffTargetKey === key) return;
  diffTargetKey = key;
  diffCache = null;
  try {
    const res = await api.repoDiff(repoId, sel.path, sel.section);
    if (store.activeRepoId === repoId && store.selectedDiff?.path === sel.path && store.selectedDiff?.section === sel.section) {
      diffCache = res;
      if (store.repoTab === 'changes') ctx.rerenderTab();
    }
  } catch (err) {
    if (store.activeRepoId === repoId) {
      diffCache = { diff: err.message };
      if (store.repoTab === 'changes') ctx.rerenderTab();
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
      await ctx.reloadRepo(true);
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

export function renderTabChanges(body, detail, ctx) {
  const r = detail.repo;
  const ch = detail.changes || { conflicts: [], staged: [], unstaged: [], untracked: [] };
  const conflicts = ch.conflicts || [];
  const staged = ch.staged || [];
  const unstaged = ch.unstaged || [];
  const untracked = ch.untracked || [];
  const total = conflicts.length + staged.length + unstaged.length + untracked.length;

  if (!total) {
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

  const sel = store.selectedDiff || firstChangeTarget(ch);
  store.selectedDiff = sel;
  const diffMode = getDiffMode();
  const isConflictDiff = sel?.section === 'conflict';
  const hasConflicts = conflicts.length > 0;

  const allDirKeys = [
    ...collectTreeDirKeys('conflict', conflicts),
    ...collectTreeDirKeys('staged', staged),
    ...collectTreeDirKeys('unstaged', unstaged),
    ...collectTreeDirKeys('untracked', untracked),
  ];
  const allDirsCollapsed = allDirKeys.length > 0 && allDirKeys.every(k => collapsedChangeDirs.has(k));

  const commitBtnLabel = staged.length > 0 ? `提交暂存 (${staged.length})` : `提交改动 (${total})`;

  body.innerHTML = `
    <div class="changes-topbar">
      <button id="rOpenCommitBtn" class="btn btn-primary" ${hasConflicts ? 'disabled' : ''}>${escapeHtml(commitBtnLabel)}</button>
      ${unstaged.length + untracked.length > 0 ? '<button id="rStageAllTopBtn" class="btn">全部暂存</button>' : ''}
      ${staged.length > 0 ? '<button id="rUnstageAllTopBtn" class="btn">全部取消暂存</button>' : ''}
      <button id="rManageIgnBtn" class="btn" style="margin-left:auto">.gitignore</button>
    </div>

    <div class="split-grid-wide">
      <div class="subpanel changes-left-panel">
        <div class="subpanel-head">
          <span>改动 <span class="mono muted">${total}</span></span>
          <div style="display:flex;align-items:center;gap:6px">
            ${!store.changesFlat && allDirKeys.length ? `<button id="rChgFoldAllBtn" class="text-btn">${allDirsCollapsed ? '展开' : '折叠'}</button>` : ''}
            <button id="rChgFlatBtn" class="text-btn">${store.changesFlat ? '树形' : '平铺'}</button>
          </div>
        </div>
        <div id="rChgList" class="subpanel-list changes-list-scroll"></div>
      </div>

      <div class="subpanel">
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
      </div>
    </div>
  `;

  body.querySelector('#rOpenCommitBtn').onclick = () => openCommitModal(detail, ctx);
  const stAllTop = body.querySelector('#rStageAllTopBtn');
  if (stAllTop) {
    stAllTop.onclick = async () => {
      try { await api.stageFiles(r.id, [], true); await ctx.reloadRepo(true); }
      catch (err) { showToast(err.message); }
    };
  }
  const unstAllTop = body.querySelector('#rUnstageAllTopBtn');
  if (unstAllTop) {
    unstAllTop.onclick = async () => {
      try { await api.unstageFiles(r.id, [], true); await ctx.reloadRepo(true); }
      catch (err) { showToast(err.message); }
    };
  }
  body.querySelector('#rManageIgnBtn').onclick = () => openIgnoreManagerModal(r.id, ctx);
  body.querySelector('#rChgFlatBtn').onclick = () => {
    store.changesFlat = !store.changesFlat;
    ctx.rerenderTab();
  };
  const foldAllBtn = body.querySelector('#rChgFoldAllBtn');
  if (foldAllBtn) {
    foldAllBtn.onclick = () => {
      if (allDirsCollapsed) collapsedChangeDirs.clear();
      else collapsedChangeDirs = new Set(allDirKeys);
      ctx.rerenderTab();
    };
  }
  body.querySelectorAll('[data-diff-mode]').forEach(btn => {
    btn.onclick = () => {
      setDiffMode(btn.getAttribute('data-diff-mode'));
      ctx.rerenderTab();
    };
  });

  if (isConflictDiff && typeof ctx.onConflictAction === 'function') {
    body.querySelector('.r-cf-ours').onclick = () => ctx.onConflictAction(sel.path, 'ours');
    body.querySelector('.r-cf-theirs').onclick = () => ctx.onConflictAction(sel.path, 'theirs');
    body.querySelector('.r-cf-mark').onclick = () => ctx.onConflictAction(sel.path, 'mark');
  }

  const list = body.querySelector('#rChgList');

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
      store.selectedDiff = { section, path: item.path };
      diffCache = null;
      diffTargetKey = '';
      renderTabChanges(body, detail, ctx);
      await loadSelectedChangeDiff(r.id, ctx);
    };

    const bind = (selCls, fn) => {
      const b = row.querySelector(selCls);
      if (b) b.onclick = async (e) => { e.stopPropagation(); await fn(); };
    };
    bind('.r-act-stage', async () => {
      try { await api.stageFiles(r.id, [item.path], false); await ctx.reloadRepo(true); }
      catch (err) { showToast(err.message); }
    });
    bind('.r-act-unstage', async () => {
      try { await api.unstageFiles(r.id, [item.path], false); await ctx.reloadRepo(true); }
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
    const head = renderSectionHeader(title, items.length, badgeCls, headerBtn?.html);
    if (headerBtn?.selector) {
      const btn = head.querySelector(headerBtn.selector);
      if (btn) btn.onclick = headerBtn.onClick;
    }
    list.appendChild(head);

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
          ctx.rerenderTab();
        },
      });
    }
  };

  renderSection('conflict', '冲突', conflicts, 'badge-error', null);
  renderSection('staged', '已暂存', staged, 'badge-success', {
    html: '<button class="text-btn r-unstage-all">全部取消</button>',
    selector: '.r-unstage-all',
    onClick: async () => {
      try { await api.unstageFiles(r.id, [], true); await ctx.reloadRepo(true); }
      catch (err) { showToast(err.message); }
    },
  });
  renderSection('unstaged', '未暂存', unstaged, 'badge-warning', {
    html: '<button class="text-btn r-stage-unstaged">全部暂存</button>',
    selector: '.r-stage-unstaged',
    onClick: async () => {
      try { await api.stageFiles(r.id, unstaged.map(x => x.path), false); await ctx.reloadRepo(true); }
      catch (err) { showToast(err.message); }
    },
  });
  renderSection('untracked', '未跟踪', untracked, '', {
    html: '<button class="text-btn r-stage-untracked">全部暂存</button>',
    selector: '.r-stage-untracked',
    onClick: async () => {
      try { await api.stageFiles(r.id, untracked.map(x => x.path), false); await ctx.reloadRepo(true); }
      catch (err) { showToast(err.message); }
    },
  });
}
