import { api } from '../api.js';
import { escapeHtml, showToast, openModal, closeModal } from '../components/ui.js';
import { renderRichDiffHtml } from '../components/diff.js';

export function renderTabBranches(body, detail, ctx) {
  const r = detail.repo;
  const ov = detail.branches || { Locals: [], RemoteGroups: [] };
  const locals = ov.Locals || [];
  const remoteGroups = ov.RemoteGroups || [];
  const remotes = detail.remotes || [];
  const stashes = detail.stashes || [];
  const tags = detail.tags || [];
  const curBranch = r.detached ? 'HEAD' : (r.branch || '');
  const hasDirty = r.dirty || ((detail.changes?.staged?.length || 0) + (detail.changes?.unstaged?.length || 0) + (detail.changes?.untracked?.length || 0) > 0);

  const localsHtml = locals.length ? locals.map(lb => `
    <div class="sub-row">
      <div style="display:flex;flex-wrap:wrap;align-items:center;gap:7px;min-width:0;flex:1">
        <span class="mono" style="font-weight:600">${lb.IsCurrent ? '● ' : ''}${escapeHtml(lb.Name)}</span>
        ${lb.Upstream ? `<span class="badge mono">${escapeHtml(lb.Upstream)}${lb.Track ? ' · ' + escapeHtml(lb.Track) : ''}</span>` : '<span class="badge">无上游</span>'}
        <span class="mono muted">${escapeHtml(lb.Commit)}</span>
        <span class="muted truncate">${escapeHtml(lb.Subject)}</span>
      </div>
      <div class="row-btn-group">
        ${lb.IsCurrent ? '<span class="badge badge-primary">当前</span>' : `
          <button class="btn btn-xs r-co-local" data-br="${escapeHtml(lb.Name)}">切换</button>
          <button class="btn btn-xs r-merge-ref" data-ref="${escapeHtml(lb.Name)}">合并</button>
        `}
        <button class="btn btn-xs r-ren-local" data-br="${escapeHtml(lb.Name)}">改名</button>
        ${lb.IsCurrent ? '' : `<button class="btn btn-xs btn-danger r-del-local" data-br="${escapeHtml(lb.Name)}">删</button>`}
      </div>
    </div>
  `).join('') : '<div class="sub-row muted">无本地分支</div>';

  const remoteBrHtml = remoteGroups.map(grp => `
    <div class="subpanel">
      <div class="subpanel-head">
        <span>远端分支 · ${escapeHtml(grp.Remote)} <span class="mono muted">${grp.Branches.length}</span></span>
        <button class="text-btn r-fetch-one" data-rm="${escapeHtml(grp.Remote)}">Fetch</button>
      </div>
      ${grp.Branches.map(rb => `
        <div class="sub-row">
          <div style="display:flex;flex-wrap:wrap;align-items:center;gap:7px;min-width:0;flex:1">
            <span class="mono">${escapeHtml(rb.FullName)}</span>
            ${rb.HasLocalTracking
              ? `<span class="badge badge-success">${escapeHtml(rb.LocalBranch)}</span>`
              : '<span class="badge badge-warning">无本地追溯</span>'}
            <span class="mono muted">${escapeHtml(rb.Commit)}</span>
            <span class="muted truncate">${escapeHtml(rb.Subject)}</span>
          </div>
          <div class="row-btn-group">
            <button class="btn btn-xs r-co-remote" data-full="${escapeHtml(rb.FullName)}">切换</button>
            <button class="btn btn-xs r-merge-ref" data-ref="${escapeHtml(rb.FullName)}">合并</button>
          </div>
        </div>
      `).join('')}
    </div>
  `).join('');

  const remotesHtml = remotes.length ? remotes.map(rm => `
    <div class="sub-row">
      <div style="min-width:0;flex:1">
        <div style="display:flex;align-items:center;gap:6px">
          <span class="mono" style="font-weight:600">${escapeHtml(rm.name)}</span>
          ${rm.user ? `<span class="badge mono">${escapeHtml(rm.user)}</span>` : ''}
          <span class="badge ${rm.token_source ? 'badge-success' : ''}">${rm.token_source === 'repo' ? '仓库令牌' : rm.token_source === 'host' ? '域名令牌' : '无令牌'}</span>
        </div>
        <div class="mono muted truncate" style="font-size:12px;margin-top:2px">${escapeHtml(rm.push_url || rm.fetch_url)}</div>
      </div>
      <div class="row-btn-group">
        <button class="btn btn-xs r-fetch-one" data-rm="${escapeHtml(rm.name)}">Fetch</button>
        <button class="btn btn-xs r-rm-url" data-rm="${escapeHtml(rm.name)}">URL</button>
        <button class="btn btn-xs r-rm-ren" data-rm="${escapeHtml(rm.name)}">改名</button>
        <button class="btn btn-xs r-rm-cfg" data-rm="${escapeHtml(rm.name)}">凭据</button>
        <button class="btn btn-xs btn-danger r-rm-del" data-rm="${escapeHtml(rm.name)}">删</button>
      </div>
    </div>
  `).join('') : '<div class="sub-row muted">无远端</div>';

  const stashesHtml = stashes.length ? stashes.map(st => `
    <div class="sub-row">
      <div style="min-width:0;flex:1">
        <div style="display:flex;align-items:center;gap:7px">
          <span class="badge mono">${escapeHtml(st.ref)}</span>
          <span class="truncate">${escapeHtml(st.message)}</span>
        </div>
        <div class="mono muted" style="font-size:11.5px;margin-top:2px">${escapeHtml(st.age)}</div>
      </div>
      <div class="row-btn-group">
        <button class="btn btn-xs r-st-diff" data-ref="${escapeHtml(st.ref)}">Diff</button>
        <button class="btn btn-xs r-st-apply" data-ref="${escapeHtml(st.ref)}">Apply</button>
        <button class="btn btn-xs btn-primary r-st-pop" data-ref="${escapeHtml(st.ref)}">Pop</button>
        <button class="btn btn-xs btn-danger r-st-drop" data-ref="${escapeHtml(st.ref)}">删</button>
      </div>
    </div>
  `).join('') : '<div class="sub-row muted">暂无 Stash 记录</div>';

  const tagsHtml = tags.length ? tags.map(t => `
    <div class="sub-row">
      <div style="display:flex;flex-wrap:wrap;align-items:center;gap:7px;min-width:0;flex:1">
        <span class="ref-badge ref-tag mono">🏷 ${escapeHtml(t.name)}</span>
        <span class="mono muted">${escapeHtml(t.commit)}</span>
        <span class="muted truncate">${escapeHtml(t.subject || '')}</span>
        <span class="mono muted" style="font-size:11.5px">${escapeHtml(t.age || '')}</span>
      </div>
      <div class="row-btn-group">
        ${remotes.length ? `<button class="btn btn-xs r-tag-push" data-tag="${escapeHtml(t.name)}">推送</button>` : ''}
        <button class="btn btn-xs btn-danger r-tag-del" data-tag="${escapeHtml(t.name)}">删</button>
      </div>
    </div>
  `).join('') : '<div class="sub-row muted">暂无本地 Tag</div>';

  body.innerHTML = `
    <div class="gitops-strip">
      <button id="gFetchBtn" class="btn">Fetch</button>
      <button id="gFetchPruneBtn" class="btn" title="清理远端已删分支">Fetch --prune</button>
      <button id="gPullBtn" class="btn">Pull</button>
      <button id="gPushBtn" class="btn btn-primary">Push</button>
      <div style="display:flex;gap:6px;margin-left:auto;flex-wrap:wrap">
        <button id="gNewBranchBtn" class="btn">+ 分支</button>
        <button id="gStashPushBtn" class="btn" ${hasDirty ? '' : 'disabled'}>+ Stash</button>
        <button id="gAddRemoteBtn" class="btn">+ 远端</button>
      </div>
    </div>
    <div class="branch-stack">
      <div class="subpanel">
        <div class="subpanel-head"><span>本地分支</span><span class="mono muted">${locals.length}</span></div>
        ${localsHtml}
      </div>
      ${remoteBrHtml}
      <div class="subpanel">
        <div class="subpanel-head"><span>远端</span><span class="mono muted">${remotes.length}</span></div>
        ${remotesHtml}
      </div>
      <div class="two-col-panels">
        <div class="subpanel">
          <div class="subpanel-head">
            <span>Stash 贮藏 <span class="mono muted">${stashes.length}</span></span>
            ${hasDirty ? '<button id="gStashHeadBtn" class="text-btn">+ 贮藏</button>' : ''}
          </div>
          <div class="subpanel-list" style="max-height:260px">${stashesHtml}</div>
        </div>
        <div class="subpanel">
          <div class="subpanel-head">
            <span>Git Tags <span class="mono muted">${tags.length}</span></span>
            <button id="gNewTagBtn" class="text-btn">+ 新建</button>
          </div>
          <div class="subpanel-list" style="max-height:260px">${tagsHtml}</div>
        </div>
      </div>
    </div>
  `;

  // Sync actions
  const runFetch = async (remoteName, prune, btnEl) => {
    if (btnEl) btnEl.disabled = true;
    try {
      await api.fetchRemotes(r.id, remoteName, prune);
      showToast(prune ? 'Fetch --prune 完成' : (remoteName ? `Fetch ${remoteName} 完成` : 'Fetch 完成'));
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      if (btnEl) btnEl.disabled = false;
    }
  };
  body.querySelector('#gFetchBtn').onclick = (e) => runFetch('', false, e.currentTarget);
  body.querySelector('#gFetchPruneBtn').onclick = (e) => runFetch('', true, e.currentTarget);
  body.querySelectorAll('.r-fetch-one').forEach(btn => {
    btn.onclick = () => runFetch(btn.getAttribute('data-rm'), false, btn);
  });

  body.querySelector('#gPullBtn').onclick = async (e) => {
    const btn = e.currentTarget;
    btn.disabled = true;
    try {
      await api.pullFFOnly(r.id);
      showToast('Pull 完成');
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
  body.querySelector('#gPushBtn').onclick = () => openPushModal(r, remotes, ctx);
  body.querySelector('#gNewBranchBtn').onclick = () => openCreateBranchModal(r, ctx, '');
  body.querySelector('#gAddRemoteBtn').onclick = () => openAddRemoteModal(r, ctx);
  body.querySelector('#gStashPushBtn').onclick = () => openStashPushModal(r, ctx);
  const stHeadBtn = body.querySelector('#gStashHeadBtn');
  if (stHeadBtn) stHeadBtn.onclick = () => openStashPushModal(r, ctx);
  body.querySelector('#gNewTagBtn').onclick = () => openCreateTagModal(r, ctx, '', '', remotes);

  // Branch actions
  body.querySelectorAll('.r-co-local').forEach(btn => {
    btn.onclick = () => openCheckoutModal(r, hasDirty, { isRemote: false, name: btn.getAttribute('data-br') }, ctx);
  });
  body.querySelectorAll('.r-co-remote').forEach(btn => {
    const full = btn.getAttribute('data-full');
    for (const grp of remoteGroups) {
      for (const rb of grp.Branches) {
        if (rb.FullName === full) {
          btn.onclick = () => openCheckoutModal(r, hasDirty, { isRemote: true, rb }, ctx);
        }
      }
    }
  });
  body.querySelectorAll('.r-merge-ref').forEach(btn => {
    btn.onclick = () => openMergeModal(r, curBranch, btn.getAttribute('data-ref'), ctx);
  });
  body.querySelectorAll('.r-ren-local').forEach(btn => {
    btn.onclick = () => openRenameBranchModal(r, btn.getAttribute('data-br'), ctx);
  });
  body.querySelectorAll('.r-del-local').forEach(btn => {
    btn.onclick = () => openDeleteBranchModal(r, btn.getAttribute('data-br'), ctx);
  });

  // Remote actions
  body.querySelectorAll('.r-rm-url').forEach(btn => {
    const rm = remotes.find(x => x.name === btn.getAttribute('data-rm'));
    if (rm) btn.onclick = () => openEditRemoteUrlModal(r, rm, ctx);
  });
  body.querySelectorAll('.r-rm-ren').forEach(btn => {
    btn.onclick = () => openRenameRemoteModal(r, btn.getAttribute('data-rm'), ctx);
  });
  body.querySelectorAll('.r-rm-cfg').forEach(btn => {
    const rm = remotes.find(x => x.name === btn.getAttribute('data-rm'));
    if (rm) btn.onclick = () => openRemoteConfigModal(r, rm, ctx);
  });
  body.querySelectorAll('.r-rm-del').forEach(btn => {
    const name = btn.getAttribute('data-rm');
    btn.onclick = () => {
      openModal(`
        <div class="modal-head"><span>删除远端</span><button id="mX" class="mini-btn">✕</button></div>
        <div class="modal-body">移除远端 <strong class="mono">${escapeHtml(name)}</strong>？</div>
        <div class="modal-foot">
          <button id="mC" class="btn">取消</button>
          <button id="mO" class="btn btn-danger">删除</button>
        </div>
      `);
      document.getElementById('mX').onclick = closeModal;
      document.getElementById('mC').onclick = closeModal;
      document.getElementById('mO').onclick = async () => {
        try {
          await api.remoteRemove(r.id, name);
          closeModal();
          showToast(`已移除 ${name}`);
          await ctx.reloadRepo(true);
        } catch (err) {
          showToast(err.message);
        }
      };
    };
  });

  // Stash actions
  body.querySelectorAll('.r-st-diff').forEach(btn => {
    btn.onclick = () => openStashDiffModal(r.id, btn.getAttribute('data-ref'));
  });
  body.querySelectorAll('.r-st-apply').forEach(btn => {
    btn.onclick = async () => {
      try {
        await api.stashApply(r.id, btn.getAttribute('data-ref'), false);
        showToast(`已应用 ${btn.getAttribute('data-ref')}`);
        await ctx.reloadRepo(true);
      } catch (err) { showToast(err.message); }
    };
  });
  body.querySelectorAll('.r-st-pop').forEach(btn => {
    btn.onclick = async () => {
      try {
        await api.stashApply(r.id, btn.getAttribute('data-ref'), true);
        showToast(`已弹出 ${btn.getAttribute('data-ref')}`);
        await ctx.reloadRepo(true);
      } catch (err) { showToast(err.message); }
    };
  });
  body.querySelectorAll('.r-st-drop').forEach(btn => {
    const ref = btn.getAttribute('data-ref');
    btn.onclick = () => {
      openModal(`
        <div class="modal-head"><span>删除 Stash</span><button id="mX" class="mini-btn">✕</button></div>
        <div class="modal-body">永久丢弃 <strong class="mono">${escapeHtml(ref)}</strong>？</div>
        <div class="modal-foot">
          <button id="mC" class="btn">取消</button>
          <button id="mO" class="btn btn-danger">确认删除</button>
        </div>
      `);
      document.getElementById('mX').onclick = closeModal;
      document.getElementById('mC').onclick = closeModal;
      document.getElementById('mO').onclick = async () => {
        try {
          await api.stashDrop(r.id, ref);
          closeModal();
          showToast(`已删除 ${ref}`);
          await ctx.reloadRepo(true);
        } catch (err) { showToast(err.message); }
      };
    };
  });

  // Tag actions
  body.querySelectorAll('.r-tag-push').forEach(btn => {
    const tag = btn.getAttribute('data-tag');
    btn.onclick = async () => {
      try {
        await api.tagPush(r.id, remotes[0]?.name || '', tag);
        showToast(`已推送标签 ${tag}`);
      } catch (err) { showToast(err.message); }
    };
  });
  body.querySelectorAll('.r-tag-del').forEach(btn => {
    const tag = btn.getAttribute('data-tag');
    btn.onclick = () => {
      openModal(`
        <div class="modal-head"><span>删除本地标签</span><button id="mX" class="mini-btn">✕</button></div>
        <div class="modal-body">删除本地 Tag <strong class="mono">${escapeHtml(tag)}</strong>？</div>
        <div class="modal-foot">
          <button id="mC" class="btn">取消</button>
          <button id="mO" class="btn btn-danger">删除</button>
        </div>
      `);
      document.getElementById('mX').onclick = closeModal;
      document.getElementById('mC').onclick = closeModal;
      document.getElementById('mO').onclick = async () => {
        try {
          await api.tagDelete(r.id, tag);
          closeModal();
          showToast(`已删除标签 ${tag}`);
          await ctx.reloadRepo(true);
        } catch (err) { showToast(err.message); }
      };
    };
  });
}

export function openCreateBranchModal(r, ctx, startPoint = '') {
  openModal(`
    <div class="modal-head"><span>新建分支</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <label class="field-label">分支名称<input id="cbName" class="field-input mono" placeholder="feat/..." /></label>
      <label class="field-label">起点（留空基于当前 HEAD）<input id="cbStart" class="field-input mono" value="${escapeHtml(startPoint)}" placeholder="HEAD / 分支 / SHA" /></label>
      <label class="chk-row"><input type="checkbox" id="cbCo" checked /><span>创建后立即切换至新分支</span></label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">创建</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('cbName').focus();
  document.getElementById('mO').onclick = async () => {
    const name = document.getElementById('cbName').value.trim();
    const sp = document.getElementById('cbStart').value.trim();
    const co = document.getElementById('cbCo').checked;
    if (!name) { showToast('请输入分支名称'); return; }
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.branchCreate(r.id, { name, start_point: sp, checkout: co });
      closeModal();
      showToast(co ? `已创建并切换至 ${name}` : `已创建分支 ${name}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

function openRenameBranchModal(r, oldName, ctx) {
  openModal(`
    <div class="modal-head"><span>重命名分支</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div class="mono muted">原名: ${escapeHtml(oldName)}</div>
      <label class="field-label">新名称<input id="rbNew" class="field-input mono" value="${escapeHtml(oldName)}" /></label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">重命名</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const next = document.getElementById('rbNew').value.trim();
    if (!next || next === oldName) { closeModal(); return; }
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.branchRename(r.id, oldName, next);
      closeModal();
      showToast(`已重命名为 ${next}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

function openDeleteBranchModal(r, name, ctx) {
  openModal(`
    <div class="modal-head"><span>删除分支</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div>确认安全删除本地分支 <strong class="mono">${escapeHtml(name)}</strong>？（<span class="mono">git branch -d</span>）</div>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-danger">删除</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.branchDelete(r.id, name, false);
      closeModal();
      showToast(`已删除分支 ${name}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      // 未合并分支触发二次强删确认
      openModal(`
        <div class="modal-head"><span>分支尚未合并</span><button id="mX" class="mini-btn">✕</button></div>
        <div class="modal-body field-stack">
          <div class="warn-box">${escapeHtml(err.message)}</div>
          <div>是否强制删除 <strong class="mono">${escapeHtml(name)}</strong>（<span class="mono">git branch -D</span>）？</div>
        </div>
        <div class="modal-foot">
          <button id="mC" class="btn">取消</button>
          <button id="mForce" class="btn btn-danger">强制删除</button>
        </div>
      `);
      document.getElementById('mX').onclick = closeModal;
      document.getElementById('mC').onclick = closeModal;
      document.getElementById('mForce').onclick = async () => {
        try {
          await api.branchDelete(r.id, name, true);
          closeModal();
          showToast(`已强制删除分支 ${name}`);
          await ctx.reloadRepo(true);
        } catch (ferr) {
          showToast(ferr.message);
        }
      };
    }
  };
}

function openMergeModal(r, currentBranch, targetRef, ctx) {
  openModal(`
    <div class="modal-head"><span>合并分支</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div>将 <span class="badge mono">${escapeHtml(targetRef)}</span> 合并入当前分支 <span class="badge badge-primary mono">${escapeHtml(currentBranch || 'HEAD')}</span></div>
      <label class="field-label">合并策略
        <select id="mgMode" class="select">
          <option value="default">默认（允许 Fast-Forward）</option>
          <option value="no-ff">保留合并节点（--no-ff）</option>
          <option value="ff-only">仅快进（--ff-only）</option>
        </select>
      </label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">执行合并</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const mode = document.getElementById('mgMode').value;
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      const res = await api.mergeRef(r.id, targetRef, mode);
      closeModal();
      if (res.status === 'conflict') {
        showToast(`合并产生 ${res.conflicts?.length || 1} 个冲突，已切至改动面板`);
        await ctx.switchTab('changes');
        await ctx.reloadRepo(true);
      } else if (res.status === 'up_to_date') {
        showToast('已是最新，无需合并');
      } else {
        showToast(`已合并 ${targetRef}`);
        await ctx.reloadRepo(true);
      }
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

function openCheckoutModal(r, hasDirty, target, ctx) {
  const isRemote = target.isRemote;
  const createTrack = isRemote && !target.rb.HasLocalTracking;
  let localName = isRemote ? (target.rb.HasLocalTracking ? target.rb.LocalBranch : target.rb.ShortName) : target.name;
  if (createTrack && target.rb.LocalNameExists) {
    localName = `${target.rb.Remote}-${target.rb.ShortName.replace(/\//g, '-')}`;
  }

  openModal(`
    <div class="modal-head"><span>切换分支</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div><span class="badge mono">${escapeHtml(r.branch || 'detached')}</span> → <span class="badge badge-primary mono">${escapeHtml(localName)}</span></div>
      ${createTrack ? `
        <div class="info-box">基于 <span class="mono">${escapeHtml(target.rb.FullName)}</span> 新建本地追溯分支</div>
        <label class="field-label">本地分支名<input id="coLocalInp" class="field-input mono" value="${escapeHtml(localName)}" /></label>
      ` : ''}
      ${hasDirty ? '<div class="warn-box">工作区存在未提交改动，建议先 Stash 贮藏后再切换，避免带入改动或冲突</div>' : ''}
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      ${hasDirty ? '<button id="mStashCo" class="btn btn-primary">先 Stash 再切换</button>' : ''}
      <button id="mExec" class="btn ${hasDirty ? '' : 'btn-primary'}">${hasDirty ? '带改动切换' : '确认切换'}</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;

  const execCheckout = async (stashFirst, btn) => {
    const inp = document.getElementById('coLocalInp');
    const chosenLocal = inp ? inp.value.trim() : localName;
    if (!chosenLocal) { showToast('分支名不能为空'); return; }
    btn.disabled = true;
    try {
      await api.checkoutBranch(r.id, {
        branch: chosenLocal,
        remote_ref: createTrack ? target.rb.FullName : '',
        confirmed: true,
        confirmed_twice: true,
        stash_first: stashFirst,
      });
      closeModal();
      showToast(stashFirst ? `已 Stash 并切换至 ${chosenLocal}` : `已切换至 ${chosenLocal}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
  document.getElementById('mExec').onclick = (e) => execCheckout(false, e.currentTarget);
  const stBtn = document.getElementById('mStashCo');
  if (stBtn) stBtn.onclick = (e) => execCheckout(true, e.currentTarget);
}

function openPushModal(r, remotes, ctx) {
  if (!remotes.length) { showToast('无远端'); return; }
  openModal(`
    <div class="modal-head"><span>Push · ${escapeHtml(r.branch || '')}</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      ${remotes.map((rm, i) => `
        <label class="modal-row" style="cursor:pointer">
          <span style="display:flex;align-items:center;gap:8px;min-width:0">
            <input type="checkbox" class="push-chk" value="${escapeHtml(rm.name)}" ${i === 0 ? 'checked' : ''} />
            <span class="mono" style="font-weight:600">${escapeHtml(rm.name)}</span>
            <span class="mono muted truncate">${escapeHtml(rm.push_url || rm.fetch_url)}</span>
          </span>
          <span class="badge ${rm.token_source ? 'badge-success' : ''}">${rm.token_source ? '令牌' : '无令牌'}</span>
        </label>
      `).join('')}
      <label class="chk-row" style="margin-top:4px"><input type="checkbox" id="pushWithTags" /><span>同时推送本地标签（--tags）</span></label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">推送</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const picked = Array.from(document.querySelectorAll('.push-chk:checked')).map(x => x.value);
    const withTags = !!document.getElementById('pushWithTags')?.checked;
    if (!picked.length) { showToast('请选择远端'); return; }
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.pushRemotes(r.id, picked, withTags);
      closeModal();
      showToast(`已推送至 ${picked.join(', ')}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

function openAddRemoteModal(r, ctx) {
  openModal(`
    <div class="modal-head"><span>添加远端</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <label class="field-label">名称<input id="arName" class="field-input mono" value="origin" /></label>
      <label class="field-label">URL<input id="arUrl" class="field-input mono" placeholder="https://..." /></label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">添加</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const name = document.getElementById('arName').value.trim();
    const url = document.getElementById('arUrl').value.trim();
    if (!name || !url) { showToast('名称与 URL 必填'); return; }
    try {
      await api.remoteAdd(r.id, name, url);
      closeModal();
      showToast(`已添加 ${name}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
    }
  };
}

function openEditRemoteUrlModal(r, rm, ctx) {
  openModal(`
    <div class="modal-head"><span>修改远端 URL · ${escapeHtml(rm.name)}</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <label class="field-label">URL<input id="ruUrl" class="field-input mono" value="${escapeHtml(rm.push_url || rm.fetch_url)}" /></label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">保存</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const url = document.getElementById('ruUrl').value.trim();
    if (!url) { showToast('URL 不能为空'); return; }
    try {
      await api.remoteSetUrl(r.id, rm.name, url);
      closeModal();
      showToast(`已更新 ${rm.name} URL`);
      await ctx.reloadRepo(true);
    } catch (err) { showToast(err.message); }
  };
}

function openRenameRemoteModal(r, oldName, ctx) {
  openModal(`
    <div class="modal-head"><span>重命名远端</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div class="mono muted">原名: ${escapeHtml(oldName)}</div>
      <label class="field-label">新名称<input id="rrNew" class="field-input mono" value="${escapeHtml(oldName)}" /></label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">重命名</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const next = document.getElementById('rrNew').value.trim();
    if (!next || next === oldName) { closeModal(); return; }
    try {
      await api.remoteRename(r.id, oldName, next);
      closeModal();
      showToast(`已将 ${oldName} 重命名为 ${next}`);
      await ctx.reloadRepo(true);
    } catch (err) { showToast(err.message); }
  };
}

function openRemoteConfigModal(r, rm, ctx) {
  openModal(`
    <div class="modal-head"><span>远端凭据 · ${escapeHtml(rm.name)}</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      ${rm.is_https ? `<label class="field-label">HTTPS 用户名<input id="rcUser" class="field-input mono" value="${escapeHtml(rm.user || '')}" /></label>` : ''}
      <label class="field-label">访问令牌<input id="rcToken" type="password" class="field-input mono" placeholder="留空不修改" /></label>
      <label class="field-label">令牌作用域
        <select id="rcScope" class="select">
          <option value="repo">当前仓库 · ${escapeHtml(rm.name)}</option>
          ${rm.host ? `<option value="host">域名全局 · ${escapeHtml(rm.host)}</option>` : ''}
        </select>
      </label>
    </div>
    <div class="modal-foot">
      <button id="mClear" class="btn btn-danger" style="margin-right:auto">清除令牌</button>
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">保存</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mClear').onclick = async () => {
    try {
      await api.remoteConfig(r.id, {
        remote: rm.name,
        scope: document.getElementById('rcScope').value,
        clear_token: true,
      });
      closeModal();
      showToast('已清除令牌');
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
    }
  };
  document.getElementById('mO').onclick = async () => {
    try {
      await api.remoteConfig(r.id, {
        remote: rm.name,
        user: document.getElementById('rcUser')?.value.trim() || '',
        update_user: !!document.getElementById('rcUser'),
        token: document.getElementById('rcToken').value.trim(),
        scope: document.getElementById('rcScope').value,
      });
      closeModal();
      showToast('凭据已保存');
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
    }
  };
}

function openStashPushModal(r, ctx) {
  openModal(`
    <div class="modal-head"><span>贮藏工作区改动 (Stash)</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <label class="field-label">说明（可选）<input id="spMsg" class="field-input" placeholder="WIP: ..." /></label>
      <label class="chk-row"><input type="checkbox" id="spUntracked" checked /><span>包含未跟踪文件（-u）</span></label>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">贮藏</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mO').onclick = async () => {
    const msg = document.getElementById('spMsg').value.trim();
    const incU = document.getElementById('spUntracked').checked;
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.stashPush(r.id, msg, incU);
      closeModal();
      showToast('已贮藏工作区改动');
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

async function openStashDiffModal(repoId, ref) {
  openModal(`
    <div class="modal-head"><span class="mono">${escapeHtml(ref)}</span><button id="mX" class="mini-btn">✕</button></div>
    <div id="stDiffBody" class="modal-body" style="padding:0"><div class="code-view muted">加载中...</div></div>
    <div class="modal-foot"><button id="mC" class="btn">关闭</button></div>
  `);
  document.getElementById('modalCard').classList.add('modal-card-lg');
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  try {
    const res = await api.stashDiff(repoId, ref);
    const el = document.getElementById('stDiffBody');
    if (el) el.innerHTML = renderRichDiffHtml(res.diff, { mode: 'unified', truncated: res.truncated });
  } catch (err) {
    const el = document.getElementById('stDiffBody');
    if (el) el.innerHTML = `<div class="code-view muted">${escapeHtml(err.message)}</div>`;
  }
}

export function openCreateTagModal(r, ctx, targetRef = '', targetHint = '', remotes = []) {
  openModal(`
    <div class="modal-head"><span>打 Git Tag</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      ${targetHint ? `<div class="info-box mono truncate" title="${escapeHtml(targetHint)}">目标提交: ${escapeHtml(targetHint)}</div>` : ''}
      <label class="field-label">标签名称<input id="tgName" class="field-input mono" placeholder="v1.0.0" /></label>
      <label class="field-label">目标提交（留空指向 HEAD）<input id="tgTarget" class="field-input mono" value="${escapeHtml(targetRef)}" placeholder="HEAD" /></label>
      <label class="field-label">附注说明（留空创建轻量标签）<input id="tgMsg" class="field-input" placeholder="Release notes..." /></label>
      ${remotes.length ? `<label class="chk-row"><input type="checkbox" id="tgPushNow" /><span>创建后立即推送至 <span class="mono">${escapeHtml(remotes[0].name)}</span></span></label>` : ''}
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mO" class="btn btn-primary">创建</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('tgName').focus();
  document.getElementById('mO').onclick = async () => {
    const name = document.getElementById('tgName').value.trim();
    const target_ref = document.getElementById('tgTarget').value.trim();
    const message = document.getElementById('tgMsg').value.trim();
    const pushNow = !!document.getElementById('tgPushNow')?.checked;
    if (!name) { showToast('标签名不能为空'); return; }
    const btn = document.getElementById('mO');
    btn.disabled = true;
    try {
      await api.tagCreate(r.id, { name, target_ref, message });
      if (pushNow && remotes.length) {
        await api.tagPush(r.id, remotes[0].name, name);
        closeModal();
        showToast(`已创建并推送标签 ${name}`);
      } else {
        closeModal();
        showToast(`已创建标签 ${name}`);
      }
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}
