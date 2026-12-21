import { api } from '../api.js';
import { store, currentScopeLabel } from '../store.js';
import { escapeHtml, showToast, openModal, closeModal } from '../components/ui.js';
import { resetFilesState, loadFilePreview, renderTabFiles } from './repo_files.js';
import { resetChangesState, firstChangeTarget, loadSelectedChangeDiff, renderTabChanges } from './repo_changes.js';
import { resetGraphState, ensureGraphLoaded, renderTabHistory } from './repo_graph.js';
import { renderTabBranches, openCreateBranchModal, openCreateTagModal } from './repo_branches.js';
import { openCommitModal } from '../components/commit_modal.js';

let loadingRepoId = null;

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

function makeCtx(repoId, actions) {
  const ctx = {
    actions,
    rerenderTab: () => renderTabBody(actions),
    rerenderAll: () => renderRepoWorkbench(actions),
    reloadRepo: (keepTab = true) => loadAndRenderRepo(repoId, actions, keepTab),
    switchTab: async (tabId) => {
      store.repoTab = tabId;
      renderRepoWorkbench(actions);
      await loadActiveTabContent(actions);
    },
    onConflictAction: async (path, strategy) => {
      try {
        await api.resolveConflict(repoId, path, strategy);
        const label = strategy === 'ours' ? '已采用本地版本' : strategy === 'theirs' ? '已采用对方版本' : '已标记解决';
        showToast(`${label} · ${path}`);
        await loadAndRenderRepo(repoId, actions, true);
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
            <div>将 <span class="badge mono">${escapeHtml(commitInfo.short)}</span> 挑拣到当前分支 <span class="badge badge-primary mono">${escapeHtml(detail.repo.branch || 'HEAD')}</span>？</div>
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
              showToast(`Cherry-pick 产生 ${res.conflicts?.length || 1} 个冲突，已切至改动面板`);
              store.repoTab = 'changes';
            } else {
              showToast(`Cherry-pick 完成 · ${commitInfo.short}`);
            }
            await loadAndRenderRepo(repoId, actions, true);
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

export async function loadAndRenderRepo(repoId, actions, keepTab = false) {
  const switchingRepo = loadingRepoId !== repoId || !keepTab;
  loadingRepoId = repoId;
  resetFilesState(keepTab && !switchingRepo);
  resetChangesState();
  resetGraphState(keepTab && !switchingRepo);

  const container = document.getElementById('repoWorkbench');
  if (!keepTab) {
    container.innerHTML = `<div class="repo-scroll"><div class="empty-box muted">加载中...</div></div>`;
  }

  try {
    const detail = await api.repoDetail(repoId);
    if (store.activeRepoId !== repoId || loadingRepoId !== repoId) return;
    store.repoDetail = detail;

    if (!keepTab) {
      store.repoTab = detail.smart_tab || 'overview';
      store.selectedFile = detail.default_file || null;
      store.selectedDiff = firstChangeTarget(detail.changes);
    } else {
      if (!store.selectedFile && detail.default_file) store.selectedFile = detail.default_file;
      const curTarget = store.selectedDiff;
      if (!curTarget || !hasChangeTarget(detail.changes, curTarget)) {
        store.selectedDiff = firstChangeTarget(detail.changes);
      }
    }

    renderRepoWorkbench(actions);
    await loadActiveTabContent(actions, true);
  } catch (err) {
    if (store.activeRepoId === repoId) {
      showToast(err.message);
      actions.exitRepo();
    }
  }
}

function hasChangeTarget(changes, target) {
  if (!changes || !target) return false;
  const map = {
    conflict: changes.conflicts || [],
    staged: changes.staged || [],
    unstaged: changes.unstaged || [],
    untracked: changes.untracked || [],
  };
  return (map[target.section] || []).some(x => x.path === target.path);
}

async function loadActiveTabContent(actions, forceGraph = false) {
  const detail = store.repoDetail;
  if (!detail) return;
  const repoId = detail.repo.id;
  const ctx = makeCtx(repoId, actions);

  if (store.repoTab === 'overview' && store.selectedFile) {
    await loadFilePreview(repoId, store.selectedFile, () => ctx.rerenderTab());
  } else if (store.repoTab === 'changes' && store.selectedDiff) {
    await loadSelectedChangeDiff(repoId, ctx);
  } else if (store.repoTab === 'history') {
    await ensureGraphLoaded(repoId, ctx, forceGraph);
  }
}

export function renderRepoWorkbench(actions) {
  const container = document.getElementById('repoWorkbench');
  const detail = store.repoDetail;
  if (!detail) return;

  const r = detail.repo;
  const op = detail.op_state || { kind: '', conflict_count: 0 };
  const idx = store.repoQueueIds.indexOf(r.id);
  const totalQueue = store.repoQueueIds.length || 1;
  const posText = idx >= 0 ? `${idx + 1} / ${totalQueue}` : '1 / 1';
  const chg = detail.changes || {};
  const conflictCount = chg.conflicts?.length || 0;
  const chgTotal = conflictCount + (chg.staged?.length || 0) + (chg.unstaged?.length || 0) + (chg.untracked?.length || 0);
  const dupeNestedTotal = (detail.dupes?.length || 0) + (detail.nested?.length || 0);

  const brLabel = r.detached ? 'detached' : (r.branch || '-');
  let syncHtml = '<span class="badge">无上游</span>';
  if (r.has_upstream) {
    if (r.ahead > 0 || r.behind > 0) {
      syncHtml = `<span class="badge badge-primary mono">↑${r.ahead} ↓${r.behind}</span>`;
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

  const tabs = [
    { id: 'overview', label: '文件' },
    { id: 'changes', label: chgTotal > 0 ? `改动 ${chgTotal}` : '改动' },
    { id: 'history', label: '提交树' },
    { id: 'branches', label: '分支与远端' },
    { id: 'dupes', label: dupeNestedTotal > 0 ? `副本 ${dupeNestedTotal}` : '副本' },
  ];

  const activeTags = r.tags || [];
  const activeTagLow = new Set(activeTags.map(t => t.toLowerCase()));
  const poolTags = (detail.global_tags || [])
    .slice()
    .sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));

  const opBannerHtml = op.kind ? `
    <div class="op-banner ${op.conflict_count > 0 ? 'op-banner-conflict' : 'op-banner-ready'}">
      <div class="op-banner-info">
        <span class="badge ${op.conflict_count > 0 ? 'badge-error' : 'badge-success'}">${escapeHtml(opKindLabel(op.kind))}</span>
        ${op.target_ref ? `<span class="mono truncate">${escapeHtml(op.target_ref)}</span>` : ''}
        <span class="muted">${op.conflict_count > 0 ? `剩余 ${op.conflict_count} 个冲突文件` : '冲突已全部解决'}</span>
      </div>
      <div class="op-banner-acts">
        ${store.repoTab !== 'changes' ? '<button id="opGoChgBtn" class="btn btn-xs">查看冲突</button>' : ''}
        <button id="opContinueBtn" class="btn btn-xs btn-primary" ${op.conflict_count > 0 ? 'disabled' : ''}>完成并继续</button>
        <button id="opAbortBtn" class="btn btn-xs btn-danger">中止</button>
      </div>
    </div>
  ` : '';

  container.innerHTML = `
    <div class="repo-bar">
      <div class="repo-bar-left">
        <button id="rBackBtn" class="btn">← ${escapeHtml(currentScopeLabel())}</button>
        <button id="rPrevBtn" class="btn btn-xs" ${idx <= 0 ? 'disabled' : ''}>←</button>
        <span class="mono muted" style="font-size:12px">${posText}</span>
        <button id="rNextBtn" class="btn btn-xs" ${idx < 0 || idx >= totalQueue - 1 ? 'disabled' : ''}>→</button>
      </div>
      <div class="repo-bar-right">
        <button id="rCommitTopBtn" class="btn ${chgTotal > 0 ? 'btn-primary' : ''}">${chgTotal > 0 ? `提交 ${chgTotal}` : '提交'}</button>
        <button id="rOpenBtn" class="btn">Open</button>
        <button id="rTigBtn" class="btn">Tig</button>
        <button id="rRefreshBtn" class="btn">↻ 刷新</button>
      </div>
    </div>

    <div class="repo-scroll">
      <section class="portrait">
        <div class="portrait-top">
          <div>
            <div class="portrait-title">
              <h2>${escapeHtml(r.name)}</h2>
              ${r.kind && r.kind !== 'repo' ? `<span class="badge mono">${escapeHtml(r.kind)}</span>` : ''}
              <span class="badge badge-primary mono">${escapeHtml(brLabel)}</span>
              ${syncHtml}
              ${dirtyHtml}
            </div>
            <div class="portrait-sub mono">
              <span>${escapeHtml(r.path)}</span>
              <button id="rCopyPathBtn" class="text-btn">复制</button>
              ${r.size_human ? `<span>${escapeHtml(r.size_human)}</span>` : ''}
            </div>
          </div>
          <select id="rGroupSelect" class="select">
            <option value="">未分组</option>
            ${(detail.groups || []).map(g => `<option value="${escapeHtml(g)}" ${(r.group || '').toLowerCase() === g.toLowerCase() ? 'selected' : ''}>${escapeHtml(g)}</option>`).join('')}
          </select>
        </div>

        <div class="note-row">
          <input id="rNoteInput" class="note-input" value="${escapeHtml(r.note || '')}" placeholder="备注..." />
        </div>

        <div class="tag-editor">
          <div class="tag-row">
            ${activeTags.map(t => `<button class="chip active r-rm-tag" data-tag="${escapeHtml(t)}">#${escapeHtml(t)} ×</button>`).join('')}
            <form id="rAddTagForm" style="display:inline-flex">
              <input id="rAddTagInput" class="tag-input" placeholder="+ 标签" autocomplete="off" />
            </form>
          </div>
          ${poolTags.length ? `
          <div class="tag-row">
            ${poolTags.map(t => {
              const on = activeTagLow.has(t.name.toLowerCase());
              return `<button class="chip ${on ? 'active' : ''} r-toggle-tag" data-tag="${escapeHtml(t.name)}">${on ? '✓ ' : ''}#${escapeHtml(t.name)}</button>`;
            }).join('')}
          </div>` : ''}
        </div>
      </section>

      ${opBannerHtml}

      <section class="tabs-card">
        <div class="tab-strip">
          ${tabs.map(t => `<button class="tab-btn ${store.repoTab === t.id ? 'active' : ''}" data-rtab="${t.id}">${escapeHtml(t.label)}</button>`).join('')}
        </div>
        <div id="rTabBody" class="tab-body"></div>
      </section>
    </div>
  `;

  // Wire operation banner controls
  if (op.kind) {
    const goChg = document.getElementById('opGoChgBtn');
    if (goChg) {
      goChg.onclick = async () => {
        store.repoTab = 'changes';
        renderRepoWorkbench(actions);
        await loadActiveTabContent(actions);
      };
    }
    document.getElementById('opContinueBtn').onclick = async () => {
      const btn = document.getElementById('opContinueBtn');
      btn.disabled = true;
      try {
        await api.opContinue(r.id);
        showToast(`${opKindName(op.kind)}已完成`);
        await loadAndRenderRepo(r.id, actions, true);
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
          showToast('已中止操作');
          await loadAndRenderRepo(r.id, actions, true);
        } catch (err) {
          showToast(err.message);
          btn.disabled = false;
        }
      };
    };
  }

  document.getElementById('rBackBtn').onclick = actions.exitRepo;
  document.getElementById('rPrevBtn').onclick = () => actions.stepRepo(-1);
  document.getElementById('rNextBtn').onclick = () => actions.stepRepo(1);
  document.getElementById('rCommitTopBtn').onclick = () => openCommitModal(detail, makeCtx(r.id, actions));
  document.getElementById('rCopyPathBtn').onclick = () => {
    if (navigator.clipboard) navigator.clipboard.writeText(r.path).catch(() => {});
    showToast('已复制路径');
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
    try {
      await api.refreshRepo(r.id);
      await loadAndRenderRepo(r.id, actions, true);
      showToast('已刷新');
    } catch (err) {
      showToast(err.message);
    }
  };

  const gSel = document.getElementById('rGroupSelect');
  gSel.onchange = () => {
    const next = gSel.value;
    gSel.value = r.group || '';
    actions.onMoveToGroup([r.id], next);
  };

  const noteInp = document.getElementById('rNoteInput');
  const saveNote = async () => {
    const next = noteInp.value.trim();
    if (next === (r.note || '')) return;
    try {
      await api.setNote(r.id, next);
      r.note = next;
      showToast('备注已保存');
    } catch (err) {
      showToast(err.message);
    }
  };
  noteInp.onblur = saveNote;
  noteInp.onkeydown = (e) => { if (e.key === 'Enter') { saveNote(); noteInp.blur(); } };

  const toggleTag = async (tag) => {
    try {
      await api.toggleTag(r.id, tag);
      await loadAndRenderRepo(r.id, actions, true);
    } catch (err) {
      showToast(err.message);
    }
  };
  container.querySelectorAll('.r-rm-tag, .r-toggle-tag').forEach(btn => {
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

  container.querySelectorAll('[data-rtab]').forEach(btn => {
    btn.onclick = async () => {
      store.repoTab = btn.getAttribute('data-rtab');
      renderRepoWorkbench(actions);
      await loadActiveTabContent(actions);
    };
  });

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
  const dupes = detail.dupes || [];
  const nested = detail.nested || [];
  body.innerHTML = `
    <div class="branch-stack">
      <div class="subpanel">
        <div class="subpanel-head"><span>同源副本</span><span class="mono muted">${dupes.length}</span></div>
        ${dupes.length ? dupes.map(d => `
          <div class="sub-row">
            <div style="min-width:0">
              <div style="font-weight:600">${escapeHtml(d.name)} ${d.group ? `<span class="badge badge-primary">${escapeHtml(d.group)}</span>` : ''}</div>
              <div class="mono muted truncate">${escapeHtml(d.path)} · ${escapeHtml(d.commit_age || '')}</div>
            </div>
            <button class="btn btn-xs r-jump" data-id="${escapeHtml(d.id)}">查看</button>
          </div>
        `).join('') : '<div class="sub-row muted">无</div>'}
      </div>
      <div class="subpanel">
        <div class="subpanel-head"><span>嵌套子仓</span><span class="mono muted">${nested.length}</span></div>
        ${nested.length ? nested.map(n => `
          <div class="sub-row">
            <div style="min-width:0">
              <div style="font-weight:600">${escapeHtml(n.name)} <span class="badge mono">${escapeHtml(n.kind || 'repo')}</span></div>
              <div class="mono muted truncate">${escapeHtml(n.path)}</div>
            </div>
            <button class="btn btn-xs r-jump" data-id="${escapeHtml(n.id)}">进入</button>
          </div>
        `).join('') : '<div class="sub-row muted">无</div>'}
      </div>
    </div>
  `;
  body.querySelectorAll('.r-jump').forEach(btn => {
    btn.onclick = () => actions.enterRepo(btn.getAttribute('data-id'), store.repoQueueIds);
  });
}
