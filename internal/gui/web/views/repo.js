import { api } from '../api.js';
import { store, currentScopeLabel, patchStoreRepo } from '../store.js';
import { escapeHtml, showToast, openModal, closeModal } from '../components/ui.js';
import { resetFilesState, loadFilePreview, renderTabFiles, renderFilePreviewPanel } from './repo_files.js';
import { resetChangesState, firstChangeTarget, findBestChangeTarget, loadSelectedChangeDiff, renderTabChanges } from './repo_changes.js';
import { resetGraphState, markGraphStale, ensureGraphLoaded, renderTabHistory } from './repo_graph.js';
import {
  renderTabBranches,
  runSmartUpdate,
  runFetchRemotes,
  openPushModal,
  openCheckoutModal,
  openCreateBranchModal,
  openCreateTagModal,
  openStashPushModal,
  openStashDiffModal,
} from './repo_branches.js';
import { openCommitModal } from '../components/commit_modal.js';
import { openShareModal } from '../components/share_modal.js';
import { openSettingsModal } from './settings.js';

let loadingRepoId = null;
let mountedRepoId = null;
let lastTagEditorSig = '';
let lastOpBannerSig = '';
let openPopoverId = null;
let popoverDismissWired = false;

function closeBarPopovers() {
  openPopoverId = null;
  document.querySelectorAll('#repoWorkbench .bar-popover').forEach(el => el.classList.add('hidden'));
}

function ensurePopoverDismiss() {
  if (popoverDismissWired) return;
  popoverDismissWired = true;
  document.addEventListener('click', (e) => {
    if (!openPopoverId) return;
    if (!e.target.closest('.bar-menu-wrap')) {
      closeBarPopovers();
    }
  });
  document.addEventListener('keydown', (e) => {
    if (e.key === 'Escape' && openPopoverId) {
      closeBarPopovers();
    }
  });
}

export function unmountRepoWorkbench() {
  closeBarPopovers();
  mountedRepoId = null;
  loadingRepoId = null;
  lastTagEditorSig = '';
  lastOpBannerSig = '';
}

export function updateActiveRepoGroup(newGroup) {
  if (!store.repoDetail?.repo) return;
  store.repoDetail.repo.group = newGroup || '';
  if (newGroup && !(store.repoDetail.groups || []).some(g => g.toLowerCase() === newGroup.toLowerCase())) {
    store.repoDetail.groups = [...(store.repoDetail.groups || []), newGroup].sort();
  }
  const gSel = document.getElementById('rGroupSelect');
  if (gSel) {
    renderGroupSelectOptions(gSel, store.repoDetail);
  }
}

function opKindName(kind) {
  switch (kind) {
    case 'merge': return '合并';
    case 'rebase': return '变基';
    case 'cherry-pick': return 'Cherry-pick';
    case 'revert': return '回滚';
    default: return kind || '';
  }
}

function opKindLabel(kind) {
  const name = opKindName(kind);
  return name ? `${name}中` : '';
}

function computeGraphSignature(detail) {
  if (!detail?.repo) return '';
  const r = detail.repo;
  const ov = detail.branches || { Locals: [], RemoteGroups: [] };
  const locals = (ov.Locals || []).map(b => `${b.Name}:${b.Commit}:${b.IsCurrent ? 1 : 0}`).join(',');
  const remotes = (ov.RemoteGroups || [])
    .map(g => `${g.Remote}[${(g.Branches || []).map(b => `${b.FullName}:${b.Commit}`).join(',')}]`)
    .join(';');
  const tags = (detail.tags || []).map(t => `${t.name}:${t.commit}`).join(',');
  return `${r.branch}|${r.detached}|${r.commit}|${locals}|${remotes}|${tags}`;
}

function changeTotalOf(detail) {
  const chg = detail?.changes || {};
  return (chg.conflicts?.length || 0) + (chg.staged?.length || 0) + (chg.unstaged?.length || 0) + (chg.untracked?.length || 0);
}

function makeCtx(repoId, actions) {
  const ctx = {
    actions,
    rerenderTab: () => renderTabBody(actions),
    rerenderAll: () => renderRepoWorkbench(actions),
    reloadRepo: (keepTab = true, opts = {}) => loadAndRenderRepo(repoId, actions, keepTab, opts),
    switchTab: async (tabId) => {
      if (store.repoTab === tabId) return;
      store.repoTab = tabId;
      const detail = store.repoDetail;
      if (detail) {
        updateTabStrip(detail);
        updateOpBanner(detail, actions);
        renderTabBody(actions);
        await loadActiveTabContent(actions, false);
      }
    },
    onConflictAction: async (path, strategy) => {
      try {
        await api.resolveConflict(repoId, path, strategy);
        const label = strategy === 'ours' ? '已采用本地版本' : strategy === 'theirs' ? '已采用对方版本' : '已标记解决';
        showToast(`${label} · ${path}`);
        await loadAndRenderRepo(repoId, actions, true, { touchedPaths: [path] });
      } catch (err) {
        showToast(err.message);
      }
    },
    onCommitAction: async (kind, commitInfo) => {
      const detail = store.repoDetail;
      if (!detail) return;
      if (kind === 'branch') {
        openCreateBranchModal(detail.repo, ctx, commitInfo.sha);
      } else if (kind === 'tag') {
        openCreateTagModal(detail.repo, ctx, commitInfo.sha, `${commitInfo.short} · ${commitInfo.subject}`, detail.remotes || []);
      } else if (kind === 'cherry-pick') {
        openModal(`
          <div class="modal-head"><span>Cherry-pick</span><button id="mX" class="mini-btn">✕</button></div>
          <div class="modal-body field-stack">
            <div>将 <span class="badge mono">${escapeHtml(commitInfo.short)}</span> 挑拣到 <span class="badge badge-primary mono">${escapeHtml(detail.repo.branch || 'HEAD')}</span>？</div>
            <div class="muted">${escapeHtml(commitInfo.subject)}</div>
          </div>
          <div class="modal-foot">
            <button id="mC" class="btn">取消</button>
            <button id="mO" class="btn btn-primary">确认挑拣</button>
          </div>
        `);
        document.getElementById('mX').onclick = closeModal;
        document.getElementById('mC').onclick = closeModal;
        document.getElementById('mO').onclick = async () => {
          const btn = document.getElementById('mO');
          btn.disabled = true;
          try {
            const res = await api.cherryPick(repoId, commitInfo.sha);
            closeModal();
            if (res.status === 'conflict') {
              showToast(`Cherry-pick 产生 ${res.conflicts?.length || 1} 个冲突`);
              store.repoTab = 'changes';
            } else {
              showToast(`已挑拣 ${commitInfo.short}`);
            }
            await loadAndRenderRepo(repoId, actions, true, { forceDiff: true });
          } catch (err) {
            showToast(err.message);
            btn.disabled = false;
          }
        };
      }
    },
  };
  return ctx;
}

export async function loadAndRenderRepo(repoId, actions, keepTab = false, opts = {}) {
  const switchingRepo = mountedRepoId !== repoId || !keepTab;
  const prevDetail = switchingRepo ? null : store.repoDetail;
  const prevGraphSig = computeGraphSignature(prevDetail);
  const prevDiffTarget = store.selectedDiff ? { ...store.selectedDiff } : null;

  loadingRepoId = repoId;

  const container = document.getElementById('repoWorkbench');
  if (switchingRepo) {
    mountedRepoId = null;
    resetFilesState(false);
    resetChangesState();
    resetGraphState(false);
    container.innerHTML = `<div class="repo-scroll"><div class="empty-box muted">加载中...</div></div>`;
  }

  try {
    const detail = await api.repoDetail(repoId);
    if (store.activeRepoId !== repoId || loadingRepoId !== repoId) return;
    store.repoDetail = detail;
    patchStoreRepo(detail.repo);
    if (keepTab) store.workspaceDirty = true;

    const nextGraphSig = computeGraphSignature(detail);
    const graphChanged = !switchingRepo && nextGraphSig !== prevGraphSig;
    if (graphChanged) {
      markGraphStale();
    }

    if (switchingRepo) {
      store.repoTab = detail.smart_tab || 'overview';
      store.selectedFile = detail.default_file || null;
      store.selectedDiff = firstChangeTarget(detail.changes);
    } else {
      if (!store.selectedFile && detail.default_file) store.selectedFile = detail.default_file;
      store.selectedDiff = findBestChangeTarget(detail.changes, store.selectedDiff);
    }

    const touchedPaths = opts.touchedPaths || null;
    const selPath = store.selectedDiff?.path || '';
    const diffTargetChanged =
      !prevDiffTarget ||
      prevDiffTarget.section !== store.selectedDiff?.section ||
      prevDiffTarget.path !== selPath;
    const needDiffReload =
      switchingRepo ||
      !!opts.forceDiff ||
      diffTargetChanged ||
      !touchedPaths ||
      (selPath && touchedPaths.includes(selPath));

    renderRepoWorkbench(actions);
    await loadActiveTabContent(actions, graphChanged || switchingRepo, {
      needDiffReload,
      silentDiff: !switchingRepo && !diffTargetChanged,
      forcePreview: !switchingRepo && store.repoTab === 'overview',
    });
  } catch (err) {
    if (store.activeRepoId === repoId) {
      showToast(err.message);
      actions.exitRepo();
    }
  }
}

async function loadActiveTabContent(actions, forceGraph = false, opts = {}) {
  const detail = store.repoDetail;
  if (!detail) return;
  const repoId = detail.repo.id;
  const ctx = makeCtx(repoId, actions);

  if (store.repoTab === 'overview' && store.selectedFile) {
    await loadFilePreview(
      repoId,
      store.selectedFile,
      () => renderFilePreviewPanel(document.getElementById('rTabBody')),
      { force: !!opts.forcePreview, silent: !!opts.forcePreview }
    );
  } else if (store.repoTab === 'changes' && store.selectedDiff) {
    if (opts.needDiffReload !== false) {
      await loadSelectedChangeDiff(repoId, ctx, {
        force: true,
        silent: !!opts.silentDiff,
      });
    }
  } else if (store.repoTab === 'history') {
    await ensureGraphLoaded(repoId, ctx, forceGraph);
  }
}

function buildStatusBadgesHtml(detail) {
  const r = detail.repo;
  const chg = detail.changes || {};
  const conflictCount = chg.conflicts?.length || 0;
  const chgTotal = changeTotalOf(detail);
  const brLabel = r.detached ? 'detached' : (r.branch || '-');

  const ahead = r.ahead || 0;
  const behind = r.behind || 0;
  let syncHtml = '<span class="badge">无上游</span>';
  if (r.has_upstream) {
    if (ahead > 0 || behind > 0) {
      const parts = [];
      if (ahead > 0) parts.push(`↑${ahead}`);
      if (behind > 0) parts.push(`↓${behind}`);
      syncHtml = `<span class="badge badge-primary mono">${parts.join(' ')}</span>`;
    } else {
      syncHtml = '<span class="badge badge-success">已同步</span>';
    }
  }

  let dirtyHtml = '<span class="badge badge-success">干净</span>';
  if (conflictCount > 0) {
    dirtyHtml = `<span class="badge badge-error mono">冲突 ${conflictCount}</span>`;
  } else if (r.dirty || chgTotal > 0) {
    const bits = [];
    if (chg.staged?.length) bits.push(`+${chg.staged.length}`);
    if (chg.unstaged?.length) bits.push(`~${chg.unstaged.length}`);
    if (chg.untracked?.length) bits.push(`?${chg.untracked.length}`);
    dirtyHtml = `<span class="badge badge-warning mono">${bits.join(' ') || '脏'}</span>`;
  }

  return `
    <h2>${escapeHtml(r.name)}</h2>
    ${r.kind && r.kind !== 'repo' ? `<span class="badge mono">${escapeHtml(r.kind)}</span>` : ''}
    <span class="badge badge-primary mono">${escapeHtml(brLabel)}</span>
    ${syncHtml}
    ${dirtyHtml}
  `;
}

function renderGroupSelectOptions(gSel, detail) {
  const r = detail.repo;
  const html = '<option value="">未分组</option>' +
    (detail.groups || []).map(g =>
      `<option value="${escapeHtml(g)}" ${(r.group || '').toLowerCase() === g.toLowerCase() ? 'selected' : ''}>${escapeHtml(g)}</option>`
    ).join('');
  if (gSel.innerHTML !== html) {
    gSel.innerHTML = html;
  }
  const matched = (detail.groups || []).find(g => g.toLowerCase() === (r.group || '').toLowerCase()) || '';
  if (gSel.value !== matched) gSel.value = matched;
  gSel.classList.toggle('has-group', !!matched);
}

function renderBranchPopover(detail, actions) {
  const menu = document.getElementById('rBranchMenu');
  if (!menu) return;
  const r = detail.repo;
  const locals = detail.branches?.Locals || [];
  const hasDirty = r.dirty || changeTotalOf(detail) > 0;
  const ctx = makeCtx(r.id, actions);

  menu.innerHTML = `
    <div class="pop-sec-head">本地分支</div>
    <div class="pop-scroll">
      ${locals.length ? locals.map(lb => `
        <button class="pop-item ${lb.IsCurrent ? 'active' : ''}" data-sw-br="${escapeHtml(lb.Name)}" ${lb.IsCurrent ? 'disabled' : ''}>
          <span class="mono truncate">${lb.IsCurrent ? '● ' : ''}${escapeHtml(lb.Name)}</span>
          ${lb.Track ? `<span class="badge mono">${escapeHtml(lb.Track)}</span>` : (lb.IsCurrent ? '<span class="badge badge-primary">当前</span>' : '')}
        </button>
      `).join('') : '<div class="pop-empty muted">无本地分支</div>'}
    </div>
    <div class="pop-divider"></div>
    <button id="rPopNewBranch" class="pop-item">+ 新建分支</button>
    <button id="rPopManageBranches" class="pop-item">分支与远端管理…</button>
  `;

  menu.querySelectorAll('[data-sw-br]').forEach(btn => {
    btn.onclick = () => {
      closeBarPopovers();
      openCheckoutModal(r, hasDirty, { isRemote: false, name: btn.getAttribute('data-sw-br') }, ctx);
    };
  });
  menu.querySelector('#rPopNewBranch').onclick = () => {
    closeBarPopovers();
    openCreateBranchModal(r, ctx, '');
  };
  menu.querySelector('#rPopManageBranches').onclick = () => {
    closeBarPopovers();
    ctx.switchTab('branches');
  };
}

function renderStashPopover(detail, actions) {
  const menu = document.getElementById('rStashMenu');
  if (!menu) return;
  const r = detail.repo;
  const stashes = detail.stashes || [];
  const hasDirty = r.dirty || changeTotalOf(detail) > 0;
  const ctx = makeCtx(r.id, actions);

  menu.innerHTML = `
    <button id="rPopStashPush" class="pop-item" ${hasDirty ? '' : 'disabled'}>+ 贮藏当前改动</button>
    ${stashes.length ? `
      <div class="pop-divider"></div>
      <div class="pop-sec-head">贮藏列表 (${stashes.length})</div>
      <div class="pop-scroll">
        ${stashes.slice(0, 6).map(st => `
          <div class="pop-stash-row">
            <div class="pop-stash-info">
              <span class="mono" style="font-weight:600">${escapeHtml(st.ref)}</span>
              <span class="muted truncate" title="${escapeHtml(st.message)}">${escapeHtml(st.message)}</span>
            </div>
            <div class="row-btn-group">
              <button class="btn btn-xs r-pop-st-diff" data-ref="${escapeHtml(st.ref)}">Diff</button>
              <button class="btn btn-xs btn-primary r-pop-st-pop" data-ref="${escapeHtml(st.ref)}">Pop</button>
            </div>
          </div>
        `).join('')}
      </div>
    ` : ''}
    <div class="pop-divider"></div>
    <button id="rPopManageStashes" class="pop-item">管理全部…</button>
  `;

  menu.querySelector('#rPopStashPush').onclick = () => {
    closeBarPopovers();
    openStashPushModal(r, ctx);
  };
  menu.querySelectorAll('.r-pop-st-diff').forEach(btn => {
    btn.onclick = () => {
      closeBarPopovers();
      openStashDiffModal(r.id, btn.getAttribute('data-ref'));
    };
  });
  menu.querySelectorAll('.r-pop-st-pop').forEach(btn => {
    btn.onclick = async () => {
      closeBarPopovers();
      const ref = btn.getAttribute('data-ref');
      try {
        await api.stashApply(r.id, ref, true);
        showToast(`已弹出 ${ref}`);
        await ctx.reloadRepo(true);
      } catch (err) {
        showToast(err.message);
      }
    };
  });
  menu.querySelector('#rPopManageStashes').onclick = () => {
    closeBarPopovers();
    ctx.switchTab('branches');
  };
}

function updateRepoBar(detail, actions) {
  const r = detail.repo;
  const idx = store.repoQueueIds.indexOf(r.id);
  const totalQueue = store.repoQueueIds.length || 1;
  const posText = idx >= 0 ? `${idx + 1} / ${totalQueue}` : '1 / 1';
  const chgTotal = changeTotalOf(detail);
  const remotes = detail.remotes || [];
  const hasRemote = remotes.length > 0;
  const stashes = detail.stashes || [];
  const brLabel = r.detached ? 'detached' : (r.branch || '-');

  const posEl = document.getElementById('rPosText');
  if (posEl) posEl.textContent = posText;
  const prevBtn = document.getElementById('rPrevBtn');
  if (prevBtn) prevBtn.disabled = idx <= 0;
  const nextBtn = document.getElementById('rNextBtn');
  if (nextBtn) nextBtn.disabled = idx < 0 || idx >= totalQueue - 1;

  const brBtn = document.getElementById('rBranchQuickBtn');
  if (brBtn) {
    brBtn.querySelector('.br-quick-name').textContent = brLabel;
  }

  const updateBtn = document.getElementById('rUpdateBtn');
  const updateMoreBtn = document.getElementById('rUpdateMoreBtn');
  if (updateBtn) {
    updateBtn.disabled = !hasRemote;
    updateBtn.textContent = r.behind > 0 ? `↓ Update ${r.behind}` : '↓ Update';
    updateBtn.classList.toggle('btn-primary', hasRemote && r.behind > 0 && chgTotal === 0);
  }
  if (updateMoreBtn) {
    updateMoreBtn.disabled = !hasRemote;
  }

  const commitBtn = document.getElementById('rCommitTopBtn');
  if (commitBtn) {
    commitBtn.textContent = chgTotal > 0 ? `提交 ${chgTotal}` : '提交';
    commitBtn.classList.toggle('btn-primary', chgTotal > 0);
  }

  const pushBtn = document.getElementById('rPushTopBtn');
  if (pushBtn) {
    pushBtn.disabled = !hasRemote;
    pushBtn.textContent = r.ahead > 0 ? `↑ Push ${r.ahead}` : '↑ Push';
    pushBtn.classList.toggle('btn-primary', hasRemote && r.ahead > 0 && chgTotal === 0);
  }

  const stashBtn = document.getElementById('rStashTopBtn');
  if (stashBtn) {
    stashBtn.textContent = stashes.length > 0 ? `Stash ${stashes.length} ▾` : 'Stash ▾';
  }

  if (openPopoverId === 'rBranchMenu') renderBranchPopover(detail, actions);
  if (openPopoverId === 'rStashMenu') renderStashPopover(detail, actions);
}

function updatePortraitHeader(detail) {
  const titleEl = document.getElementById('rPortraitTitle');
  if (titleEl) {
    const html = buildStatusBadgesHtml(detail);
    if (titleEl.innerHTML !== html) titleEl.innerHTML = html;
  }
  const gSel = document.getElementById('rGroupSelect');
  if (gSel && document.activeElement !== gSel) {
    renderGroupSelectOptions(gSel, detail);
  }
}

function updateNoteInput(detail) {
  const noteInp = document.getElementById('rNoteInput');
  if (noteInp && document.activeElement !== noteInp) {
    const val = detail.repo.note || '';
    if (noteInp.value !== val) noteInp.value = val;
  }
}

function updateTagEditor(detail, actions, force = false) {
  const el = document.getElementById('rTagEditor');
  if (!el) return;
  const r = detail.repo;
  const activeTags = r.tags || [];
  const activeTagLow = new Set(activeTags.map(t => t.toLowerCase()));
  const poolTags = (detail.global_tags || [])
    .slice()
    .sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));

  const sig = JSON.stringify([r.id, activeTags, poolTags]);
  if (!force && sig === lastTagEditorSig && el.childElementCount > 0) {
    return;
  }
  lastTagEditorSig = sig;

  const prevInput = document.getElementById('rAddTagInput');
  const hadFocus = document.activeElement === prevInput;
  const prevDraft = prevInput ? prevInput.value : '';
  const prevFlowScroll = el.querySelector('.tag-flow')?.scrollTop || 0;

  // 已选标签置前，其余全局标签紧随其后，避免在限高流式区域内重复占位
  const restPool = poolTags.filter(t => !activeTagLow.has(t.name.toLowerCase()));

  const totalTagCount = activeTags.length + restPool.length;

  el.innerHTML = `
    <div class="tag-add-row">
      <span class="tag-add-title">标签 <span class="mono muted">${activeTags.length ? `${activeTags.length}/${totalTagCount}` : totalTagCount}</span></span>
      <form id="rAddTagForm" class="tag-add-form">
        <input id="rAddTagInput" class="tag-input" placeholder="+ 标签" autocomplete="off" value="${escapeHtml(prevDraft)}" />
      </form>
    </div>
    <div class="tag-flow">
      ${activeTags.map(t => `<button class="chip active r-rm-tag" data-tag="${escapeHtml(t)}">#${escapeHtml(t)} ×</button>`).join('')}
      ${restPool.map(t => `<button class="chip r-toggle-tag" data-tag="${escapeHtml(t.name)}">#${escapeHtml(t.name)}</button>`).join('')}
    </div>
  `;

  if (prevFlowScroll > 0) {
    const flow = el.querySelector('.tag-flow');
    if (flow) flow.scrollTop = prevFlowScroll;
  }

  if (hadFocus) {
    const nextInput = document.getElementById('rAddTagInput');
    if (nextInput) {
      nextInput.focus();
      nextInput.setSelectionRange(nextInput.value.length, nextInput.value.length);
    }
  }

  const toggleTag = async (tag) => {
    try {
      const res = await api.toggleTag(r.id, tag);
      const nextTags = res.tags || [];
      detail.repo.tags = nextTags;
      const low = tag.toLowerCase();
      const list = (detail.global_tags || []).map(x => ({ ...x }));
      const idx = list.findIndex(x => x.name.toLowerCase() === low);
      if (res.active) {
        if (idx >= 0) list[idx].count += 1;
        else list.push({ name: nextTags.find(t => t.toLowerCase() === low) || tag, count: 1 });
      } else if (idx >= 0) {
        list[idx].count = Math.max(0, list[idx].count - 1);
        if (list[idx].count === 0) list.splice(idx, 1);
      }
      detail.global_tags = list;
      patchStoreRepo(detail.repo);
      store.workspaceDirty = true;
      updateTagEditor(detail, actions, true);
    } catch (err) {
      showToast(err.message);
    }
  };

  el.querySelectorAll('.r-rm-tag, .r-toggle-tag').forEach(btn => {
    btn.onclick = () => toggleTag(btn.getAttribute('data-tag'));
  });
  document.getElementById('rAddTagForm').onsubmit = async (e) => {
    e.preventDefault();
    const inp = document.getElementById('rAddTagInput');
    const val = inp.value.trim();
    if (!val) return;
    inp.value = '';
    if (!activeTagLow.has(val.toLowerCase())) {
      await toggleTag(val);
    }
  };
}

function updateOpBanner(detail, actions) {
  const slot = document.getElementById('rOpBannerSlot');
  if (!slot) return;
  const r = detail.repo;
  const op = detail.op_state || { kind: '', conflict_count: 0 };
  const sig = `${r.id}|${op.kind || ''}|${op.conflict_count || 0}|${op.target_ref || ''}|${store.repoTab === 'changes' ? 1 : 0}`;
  if (sig === lastOpBannerSig) {
    return;
  }
  lastOpBannerSig = sig;

  if (!op.kind) {
    slot.innerHTML = '';
    return;
  }

  slot.innerHTML = `
    <div class="op-banner ${op.conflict_count > 0 ? 'op-banner-conflict' : 'op-banner-ready'}">
      <div class="op-banner-info">
        <span class="badge ${op.conflict_count > 0 ? 'badge-error' : 'badge-success'}">${escapeHtml(opKindLabel(op.kind))}</span>
        ${op.target_ref ? `<span class="mono truncate">${escapeHtml(op.target_ref)}</span>` : ''}
        <span class="muted">${op.conflict_count > 0 ? `剩余 ${op.conflict_count} 个冲突` : '冲突已全部解决'}</span>
      </div>
      <div class="op-banner-acts">
        ${store.repoTab !== 'changes' ? '<button id="opGoChgBtn" class="btn btn-xs">查看冲突</button>' : ''}
        <button id="opContinueBtn" class="btn btn-xs btn-primary" ${op.conflict_count > 0 ? 'disabled' : ''}>完成并继续</button>
        <button id="opAbortBtn" class="btn btn-xs btn-danger">中止</button>
      </div>
    </div>
  `;

  const goChg = document.getElementById('opGoChgBtn');
  if (goChg) {
    goChg.onclick = () => makeCtx(r.id, actions).switchTab('changes');
  }
  document.getElementById('opContinueBtn').onclick = async () => {
    const btn = document.getElementById('opContinueBtn');
    btn.disabled = true;
    try {
      await api.opContinue(r.id);
      showToast(`${opKindName(op.kind)}已完成`);
      await loadAndRenderRepo(r.id, actions, true, { forceDiff: true });
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
  document.getElementById('opAbortBtn').onclick = () => {
    openModal(`
      <div class="modal-head"><span>中止${escapeHtml(opKindName(op.kind))}</span><button id="mX" class="mini-btn">✕</button></div>
      <div class="modal-body">确认中止当前操作并恢复操作前状态？</div>
      <div class="modal-foot">
        <button id="mC" class="btn">取消</button>
        <button id="mO" class="btn btn-danger">确认中止</button>
      </div>
    `);
    document.getElementById('mX').onclick = closeModal;
    document.getElementById('mC').onclick = closeModal;
    document.getElementById('mO').onclick = async () => {
      const btn = document.getElementById('mO');
      btn.disabled = true;
      try {
        await api.opAbort(r.id);
        closeModal();
        showToast('已中止');
        await loadAndRenderRepo(r.id, actions, true, { forceDiff: true });
      } catch (err) {
        showToast(err.message);
        btn.disabled = false;
      }
    };
  };
}

function updateTabStrip(detail) {
  const strip = document.getElementById('rTabStrip');
  if (!strip) return;
  const chgTotal = changeTotalOf(detail);
  const dupeNestedTotal = (detail.dupes?.length || 0) + (detail.nested?.length || 0);
  const labels = {
    overview: '文件',
    changes: chgTotal > 0 ? `改动 ${chgTotal}` : '改动',
    history: '提交树',
    branches: '分支与远端',
    dupes: dupeNestedTotal > 0 ? `副本 ${dupeNestedTotal}` : '副本',
  };
  strip.querySelectorAll('[data-rtab]').forEach((btn) => {
    const id = btn.getAttribute('data-rtab');
    if (labels[id] && btn.textContent !== labels[id]) {
      btn.textContent = labels[id];
    }
    btn.classList.toggle('active', store.repoTab === id);
  });
}

function toggleBarPopover(id, onOpen) {
  const el = document.getElementById(id);
  if (!el) return;
  const willOpen = openPopoverId !== id;
  closeBarPopovers();
  if (willOpen) {
    if (typeof onOpen === 'function') onOpen();
    openPopoverId = id;
    el.classList.remove('hidden');
  }
}

function mountRepoShell(container, detail, actions) {
  ensurePopoverDismiss();
  const r = detail.repo;
  mountedRepoId = r.id;
  lastTagEditorSig = '';
  lastOpBannerSig = '';
  closeBarPopovers();

  container.innerHTML = `
    <div class="repo-bar">
      <div class="repo-bar-left">
        <button id="rBackBtn" class="btn">← ${escapeHtml(currentScopeLabel())}</button>
        <button id="rPrevBtn" class="btn btn-xs">←</button>
        <span id="rPosText" class="mono muted" style="font-size:12px">1 / 1</span>
        <button id="rNextBtn" class="btn btn-xs">→</button>
      </div>

      <div class="repo-bar-actions">
        <div class="repo-bar-group" aria-label="Git 操作">
          <div class="bar-menu-wrap">
            <button id="rBranchQuickBtn" class="btn mono" title="切换或新建分支">
              <span class="br-quick-ico">⎇</span>
              <span class="br-quick-name truncate"></span>
              <span class="muted">▾</span>
            </button>
            <div id="rBranchMenu" class="bar-popover hidden"></div>
          </div>

          <div class="bar-menu-wrap split-btn-group">
            <button id="rUpdateBtn" class="btn split-btn-main" title="Fetch 并智能快进或合并">↓ Update</button>
            <button id="rUpdateMoreBtn" class="btn split-btn-caret" aria-label="更多更新方式">▾</button>
            <div id="rUpdateMenu" class="bar-popover hidden">
              <button class="pop-item" data-upd-act="smart">智能更新（Fetch + FF / Merge）</button>
              <button class="pop-item" data-upd-act="ff-only">仅快进更新（FF-only）</button>
              <button class="pop-item" data-upd-act="rebase">变基更新（Rebase）</button>
              <button class="pop-item" data-upd-act="autostash">自动 Stash 并更新</button>
              <div class="pop-divider"></div>
              <button class="pop-item" data-upd-act="fetch">仅 Fetch</button>
              <button class="pop-item" data-upd-act="fetch-prune">Fetch --prune</button>
            </div>
          </div>

          <button id="rCommitTopBtn" class="btn">提交</button>
          <button id="rPushTopBtn" class="btn">↑ Push</button>

          <div class="bar-menu-wrap">
            <button id="rStashTopBtn" class="btn">Stash ▾</button>
            <div id="rStashMenu" class="bar-popover hidden"></div>
          </div>
        </div>

        <span class="repo-bar-sep" aria-hidden="true"></span>

        <div class="repo-bar-group" aria-label="辅助工具">
          <button id="rShareBtn" class="btn">分享</button>
          <button id="rOpenBtn" class="btn">Open</button>
          <button id="rTigBtn" class="btn">Tig</button>
          <button id="rRefreshBtn" class="btn" title="刷新状态">↻</button>
        </div>
      </div>
    </div>

    <div class="repo-scroll">
      <section class="portrait">
        <div class="portrait-layout">
          <div class="portrait-left">
            <div class="portrait-head-row">
              <div id="rPortraitTitle" class="portrait-title"></div>
              <select id="rGroupSelect" class="select group-pill-select" title="所属分组"></select>
            </div>
            <div class="portrait-sub mono">
              <span class="truncate" title="${escapeHtml(r.path)}">${escapeHtml(r.path)}</span>
              <button id="rCopyPathBtn" class="text-btn">复制</button>
              ${r.size_human ? `<span>${escapeHtml(r.size_human)}</span>` : ''}
            </div>
            <div class="portrait-note-row">
              <input id="rNoteInput" class="note-input note-inline" value="${escapeHtml(r.note || '')}" placeholder="添加备注..." />
            </div>
          </div>

          <div id="rTagEditor" class="portrait-tags"></div>
        </div>
      </section>

      <div id="rOpBannerSlot"></div>

      <section class="tabs-card">
        <div id="rTabStrip" class="tab-strip">
          <button class="tab-btn" data-rtab="overview">文件</button>
          <button class="tab-btn" data-rtab="changes">改动</button>
          <button class="tab-btn" data-rtab="history">提交树</button>
          <button class="tab-btn" data-rtab="branches">分支与远端</button>
          <button class="tab-btn" data-rtab="dupes">副本</button>
        </div>
        <div id="rTabBody" class="tab-body"></div>
      </section>
    </div>
  `;

  // Navigation
  document.getElementById('rBackBtn').onclick = actions.exitRepo;
  document.getElementById('rPrevBtn').onclick = () => actions.stepRepo(-1);
  document.getElementById('rNextBtn').onclick = () => actions.stepRepo(1);

  // Primary Git actions
  document.getElementById('rBranchQuickBtn').onclick = (e) => {
    e.stopPropagation();
    toggleBarPopover('rBranchMenu', () => {
      if (store.repoDetail) renderBranchPopover(store.repoDetail, actions);
    });
  };
  document.getElementById('rUpdateBtn').onclick = (e) => {
    closeBarPopovers();
    if (!store.repoDetail) return;
    runSmartUpdate(store.repoDetail.repo, makeCtx(r.id, actions), {
      strategy: 'smart',
      btnEl: e.currentTarget,
    });
  };
  document.getElementById('rUpdateMoreBtn').onclick = (e) => {
    e.stopPropagation();
    toggleBarPopover('rUpdateMenu');
  };
  document.querySelectorAll('#rUpdateMenu [data-upd-act]').forEach(btn => {
    btn.onclick = () => {
      closeBarPopovers();
      if (!store.repoDetail) return;
      const act = btn.getAttribute('data-upd-act');
      const ctx = makeCtx(r.id, actions);
      const updBtn = document.getElementById('rUpdateBtn');
      if (act === 'fetch') runFetchRemotes(store.repoDetail.repo, '', false, ctx, updBtn);
      else if (act === 'fetch-prune') runFetchRemotes(store.repoDetail.repo, '', true, ctx, updBtn);
      else if (act === 'autostash') runSmartUpdate(store.repoDetail.repo, ctx, { strategy: 'smart', autoStash: true, btnEl: updBtn });
      else runSmartUpdate(store.repoDetail.repo, ctx, { strategy: act, btnEl: updBtn });
    };
  });
  document.getElementById('rCommitTopBtn').onclick = () => {
    closeBarPopovers();
    if (store.repoDetail) openCommitModal(store.repoDetail, makeCtx(r.id, actions));
  };
  document.getElementById('rPushTopBtn').onclick = () => {
    closeBarPopovers();
    if (!store.repoDetail) return;
    openPushModal(store.repoDetail.repo, store.repoDetail.remotes || [], makeCtx(r.id, actions));
  };
  document.getElementById('rStashTopBtn').onclick = (e) => {
    e.stopPropagation();
    toggleBarPopover('rStashMenu', () => {
      if (store.repoDetail) renderStashPopover(store.repoDetail, actions);
    });
  };

  // Utility actions
  document.getElementById('rShareBtn').onclick = () => {
    closeBarPopovers();
    if (!store.repoDetail) return;
    openShareModal(store.repoDetail.repo, {
      onShared: async () => {
        await loadAndRenderRepo(r.id, actions, true, { forceDiff: true });
      },
      onOpenSettings: () => openSettingsModal(actions, 'providers'),
    });
  };
  document.getElementById('rCopyPathBtn').onclick = () => {
    if (navigator.clipboard) navigator.clipboard.writeText(r.path).catch(() => {});
    showToast('已复制');
  };
  document.getElementById('rOpenBtn').onclick = async () => {
    try { await api.openDir(r.id); } catch (err) { showToast(err.message); }
  };
  document.getElementById('rTigBtn').onclick = async () => {
    try {
      const res = await api.launchTig(r.id, 'auto');
      showToast(`Tig · ${res.view}`);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('rRefreshBtn').onclick = async () => {
    const btn = document.getElementById('rRefreshBtn');
    btn.disabled = true;
    try {
      await api.refreshRepo(r.id);
      await loadAndRenderRepo(r.id, actions, true, { forceDiff: true });
      showToast('已刷新');
    } catch (err) {
      showToast(err.message);
    } finally {
      if (btn.isConnected) btn.disabled = false;
    }
  };

  const gSel = document.getElementById('rGroupSelect');
  gSel.onchange = () => {
    const cur = store.repoDetail?.repo;
    const next = gSel.value;
    if (cur) gSel.value = cur.group || '';
    actions.onMoveToGroup([r.id], next);
  };

  const noteInp = document.getElementById('rNoteInput');
  let savingNote = false;
  const saveNote = async () => {
    if (savingNote) return;
    const cur = store.repoDetail?.repo;
    if (!cur) return;
    const next = noteInp.value.trim();
    if (next === (cur.note || '')) return;
    savingNote = true;
    try {
      await api.setNote(r.id, next);
      cur.note = next;
      patchStoreRepo({ id: r.id, note: next });
      store.workspaceDirty = true;
      showToast('已保存');
    } catch (err) {
      showToast(err.message);
    } finally {
      savingNote = false;
    }
  };
  noteInp.onblur = saveNote;
  noteInp.onkeydown = (e) => { if (e.key === 'Enter') { e.preventDefault(); noteInp.blur(); } };

  container.querySelectorAll('[data-rtab]').forEach(btn => {
    btn.onclick = () => makeCtx(r.id, actions).switchTab(btn.getAttribute('data-rtab'));
  });
}

export function renderRepoWorkbench(actions) {
  const container = document.getElementById('repoWorkbench');
  const detail = store.repoDetail;
  if (!detail) return;

  if (mountedRepoId !== detail.repo.id || !document.getElementById('rTabBody')) {
    mountRepoShell(container, detail, actions);
  }

  updateRepoBar(detail, actions);
  updatePortraitHeader(detail);
  updateNoteInput(detail);
  updateTagEditor(detail, actions);
  updateOpBanner(detail, actions);
  updateTabStrip(detail);
  renderTabBody(actions);
}

function renderTabBody(actions) {
  const body = document.getElementById('rTabBody');
  const detail = store.repoDetail;
  if (!body || !detail) return;
  const ctx = makeCtx(detail.repo.id, actions);

  switch (store.repoTab) {
    case 'overview': renderTabFiles(body, detail, ctx); break;
    case 'changes': renderTabChanges(body, detail, ctx); break;
    case 'history': renderTabHistory(body, detail, ctx); break;
    case 'branches': renderTabBranches(body, detail, ctx); break;
    case 'dupes': renderTabDupes(body, detail, actions); break;
  }
}

function renderTabDupes(body, detail, actions) {
  body.dataset.tabView = 'dupes';
  const dupes = detail.dupes || [];
  const nested = detail.nested || [];
  body.innerHTML = `
    <div class="branch-workbench-grid">
      <div class="subpanel">
        <div class="subpanel-head"><span>同源副本</span><span class="mono muted">${dupes.length}</span></div>
        ${dupes.length ? dupes.map(d => `
          <div class="ref-item">
            <div class="ref-item-top">
              <div class="ref-item-title">
                <span style="font-weight:600">${escapeHtml(d.name)}</span>
                ${d.group ? `<span class="badge badge-primary">${escapeHtml(d.group)}</span>` : ''}
              </div>
              <button class="btn btn-xs r-jump" data-id="${escapeHtml(d.id)}">查看</button>
            </div>
            <div class="ref-item-sub mono muted">
              <span class="truncate" title="${escapeHtml(d.path)}">${escapeHtml(d.path)}</span>
              ${d.commit_age ? `<span style="flex-shrink:0">${escapeHtml(d.commit_age)}</span>` : ''}
            </div>
          </div>
        `).join('') : '<div class="sub-row muted">无</div>'}
      </div>
      <div class="subpanel">
        <div class="subpanel-head"><span>嵌套子仓</span><span class="mono muted">${nested.length}</span></div>
        ${nested.length ? nested.map(n => `
          <div class="ref-item">
            <div class="ref-item-top">
              <div class="ref-item-title">
                <span style="font-weight:600">${escapeHtml(n.name)}</span>
                <span class="badge mono">${escapeHtml(n.kind || 'repo')}</span>
              </div>
              <button class="btn btn-xs r-jump" data-id="${escapeHtml(n.id)}">进入</button>
            </div>
            <div class="ref-item-sub mono muted">
              <span class="truncate" title="${escapeHtml(n.path)}">${escapeHtml(n.path)}</span>
            </div>
          </div>
        `).join('') : '<div class="sub-row muted">无</div>'}
      </div>
    </div>
  `;
  body.querySelectorAll('.r-jump').forEach(btn => {
    btn.onclick = () => actions.enterRepo(btn.getAttribute('data-id'), store.repoQueueIds);
  });
}
