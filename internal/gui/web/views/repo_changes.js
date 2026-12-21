import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, showToast, openModal, closeModal } from '../components/ui.js';
import { renderRichDiffHtml, renderDiffModeToggleHtml, getDiffMode, setDiffMode } from '../components/diff.js';
import { buildFileTree, appendFileTreeDom } from '../components/file_tree.js';
import { openQuickIgnoreModal, openIgnoreManagerModal } from '../components/ignore_modal.js';

let diffCache = null;
let diffTargetKey = '';
let collapsedChangeDirs = new Set();

export function resetChangesState() {
  diffCache = null;
  diffTargetKey = '';
}

function getDraft(repoId) {
  if (!store.commitDraftByRepo.has(repoId)) {
    store.commitDraftByRepo.set(repoId, { message: '', amend: false });
  }
  return store.commitDraftByRepo.get(repoId);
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

export function renderTabChanges(body, detail, ctx) {
  const r = detail.repo;
  const ch = detail.changes || { conflicts: [], staged: [], unstaged: [], untracked: [] };
  const conflicts = ch.conflicts || [];
  const staged = ch.staged || [];
  const unstaged = ch.unstaged || [];
  const untracked = ch.untracked || [];
  const remotes = detail.remotes || [];
  const total = conflicts.length + staged.length + unstaged.length + untracked.length;
  const draft = getDraft(r.id);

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
    body.querySelector('#rEmptyAmendBtn').onclick = async () => {
      try {
        const res = await api.repoHeadMessage(r.id);
        openAmendOnlyModal(r, res.message || '', ctx);
      } catch (err) {
        showToast(err.message);
      }
    };
    return;
  }

  const sel = store.selectedDiff || firstChangeTarget(ch);
  store.selectedDiff = sel;
  const diffMode = getDiffMode();
  const isConflictDiff = sel?.section === 'conflict';

  const commitCount = draft.amend ? (staged.length || 0) : (staged.length > 0 ? staged.length : (unstaged.length + untracked.length));
  let primaryLabel = staged.length > 0 ? `提交暂存 ${staged.length}` : `全部暂存并提交 ${commitCount}`;
  if (draft.amend) {
    primaryLabel = staged.length > 0 ? `修订提交 (+${staged.length})` : '修订提交';
  }
  const hasConflicts = conflicts.length > 0;

  body.innerHTML = `
    <div class="split-grid-wide">
      <div class="subpanel changes-left-panel">
        <div class="subpanel-head">
          <span>改动 <span class="mono muted">${total}</span></span>
          <div style="display:flex;align-items:center;gap:6px">
            <button id="rChgFlatBtn" class="text-btn">${store.changesFlat ? '树形' : '平铺'}</button>
            <button id="rManageIgnBtn" class="text-btn">.gitignore</button>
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

    <div class="commit-composer">
      <textarea id="rCommitMsg" class="commit-textarea" rows="3" placeholder="提交说明（首行摘要，空行后可写正文；Ctrl/Cmd+Enter 提交）...">${escapeHtml(draft.message)}</textarea>
      <div class="commit-composer-foot">
        <div class="commit-opts">
          <label class="chk-row">
            <input type="checkbox" id="rAmendChk" ${draft.amend ? 'checked' : ''} ${hasConflicts ? 'disabled' : ''} />
            <span>Amend</span>
          </label>
          ${draft.amend && r.has_upstream && !r.ahead ? '<span class="badge badge-warning">上次提交已推送</span>' : ''}
          ${hasConflicts ? '<span class="badge badge-error">请先解决冲突</span>' : ''}
        </div>
        <div class="commit-btns">
          ${remotes.length ? `<button id="rCommitPushBtn" class="btn" ${hasConflicts ? 'disabled' : ''}>提交并推送</button>` : ''}
          <button id="rCommitBtn" class="btn btn-primary" ${hasConflicts ? 'disabled' : ''}>${escapeHtml(primaryLabel)}</button>
        </div>
      </div>
    </div>
  `;

  body.querySelector('#rChgFlatBtn').onclick = () => {
    store.changesFlat = !store.changesFlat;
    ctx.rerenderTab();
  };
  body.querySelector('#rManageIgnBtn').onclick = () => openIgnoreManagerModal(r.id, ctx);
  body.querySelectorAll('[data-diff-mode]').forEach(btn => {
    btn.onclick = () => {
      setDiffMode(btn.getAttribute('data-diff-mode'));
      ctx.rerenderTab();
    };
  });

  // Conflict quick actions in diff header (wired in Stage 3)
  if (isConflictDiff && typeof ctx.onConflictAction === 'function') {
    body.querySelector('.r-cf-ours').onclick = () => ctx.onConflictAction(sel.path, 'ours');
    body.querySelector('.r-cf-theirs').onclick = () => ctx.onConflictAction(sel.path, 'theirs');
    body.querySelector('.r-cf-mark').onclick = () => ctx.onConflictAction(sel.path, 'mark');
  }

  // Render partitioned lists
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
      try {
        await api.stageFiles(r.id, [item.path], false);
        await ctx.reloadRepo(true);
      } catch (err) { showToast(err.message); }
    });
    bind('.r-act-unstage', async () => {
      try {
        await api.unstageFiles(r.id, [item.path], false);
        await ctx.reloadRepo(true);
      } catch (err) { showToast(err.message); }
    });
    bind('.r-act-discard', async () => confirmDiscard(r.id, { section, ...item }, ctx));
    bind('.r-act-ign', async () => openQuickIgnoreModal(r.id, { section, ...item }, ctx));
    bind('.r-act-mark', async () => {
      if (typeof ctx.onConflictAction === 'function') {
        await ctx.onConflictAction(item.path, 'mark');
      }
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
          // Sync section-scoped collapsed keys back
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

  // Wire commit composer
  const msgInp = body.querySelector('#rCommitMsg');
  msgInp.oninput = () => { draft.message = msgInp.value; };

  const amendChk = body.querySelector('#rAmendChk');
  amendChk.onchange = async () => {
    draft.amend = amendChk.checked;
    if (draft.amend && !draft.message.trim()) {
      try {
        const res = await api.repoHeadMessage(r.id);
        if (res.message) draft.message = res.message;
      } catch (err) {
        showToast(err.message);
      }
    }
    ctx.rerenderTab();
  };

  const executeCommit = async (pushRemotes = []) => {
    const msg = draft.message.trim();
    if (!msg) { showToast('请输入提交说明'); msgInp.focus(); return; }
    const btn = body.querySelector('#rCommitBtn');
    const pushBtn = body.querySelector('#rCommitPushBtn');
    btn.disabled = true;
    if (pushBtn) pushBtn.disabled = true;
    try {
      const payload = {
        message: msg,
        amend: !!draft.amend,
        staged_only: draft.amend || staged.length > 0,
        stage_all: !draft.amend && staged.length === 0,
        push_remotes: pushRemotes,
      };
      await api.commitFlexible(r.id, payload);
      draft.message = '';
      draft.amend = false;
      showToast(pushRemotes.length ? `已提交并推送至 ${pushRemotes.join(', ')}` : '提交完成');
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      await ctx.reloadRepo(true);
    }
  };

  body.querySelector('#rCommitBtn').onclick = () => executeCommit([]);
  const cpBtn = body.querySelector('#rCommitPushBtn');
  if (cpBtn) {
    cpBtn.onclick = () => {
      if (remotes.length === 1) {
        executeCommit([remotes[0].name]);
      } else {
        openCommitPushPicker(remotes, (picked) => executeCommit(picked));
      }
    };
  }
  msgInp.onkeydown = (e) => {
    if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && !hasConflicts) executeCommit([]);
  };
}

function openCommitPushPicker(remotes, onConfirm) {
  openModal(`
    <div class="modal-head"><span>选择推送远端</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      ${remotes.map((rm, i) => `
        <label class="modal-row" style="cursor:pointer">
          <span style="display:flex;align-items:center;gap:8px;min-width:0">
            <input type="checkbox" class="cp-chk" value="${escapeHtml(rm.name)}" ${i === 0 ? 'checked' : ''} />
            <span class="mono" style="font-weight:600">${escapeHtml(rm.name)}</span>
            <span class="mono muted truncate">${escapeHtml(rm.push_url || rm.fetch_url)}</span>
          </span>
        </label>
      `).join('')}
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">提交并推送</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = () => {
    const picked = Array.from(document.querySelectorAll('.cp-chk:checked')).map(x => x.value);
    if (!picked.length) { showToast('请选择远端'); return; }
    closeModal();
    onConfirm(picked);
  };
}

function openAmendOnlyModal(r, currentMsg, ctx) {
  openModal(`
    <div class="modal-head"><span>修订上次提交说明 (Amend)</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      ${r.has_upstream && !r.ahead ? '<div class="warn-box">上次提交已推送至远端，修订将改写提交哈希</div>' : ''}
      <textarea id="amendMsgInp" class="field-input" rows="5">${escapeHtml(currentMsg)}</textarea>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">保存修订</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const msg = document.getElementById('amendMsgInp').value.trim();
    if (!msg) { showToast('提交说明不能为空'); return; }
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.commitFlexible(r.id, { message: msg, amend: true, staged_only: true });
      closeModal();
      showToast('已修订上次提交');
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}
