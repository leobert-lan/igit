import { api } from '../api.js';
import { escapeHtml, showToast, openModal, closeModal } from '../components/ui.js';
import { renderRichDiffHtml } from '../components/diff.js';
import { runWithGitAuth, isAuthRequiredError } from '../components/auth_modal.js';
import { isVaultRequiredError, openVaultUnlockModal } from '../components/vault_modal.js';

function remoteAuthBadgesHtml(rm) {
  const proto = rm.protocol || (rm.is_https ? 'https' : 'ssh');
  const effProto = rm.effective_protocol || proto;
  const badges = [];

  if (proto !== effProto) {
    badges.push(`<span class="badge badge-primary mono">${proto === 'ssh' ? 'SSH → PAT' : 'HTTPS → SSH'}</span>`);
  } else {
    badges.push(`<span class="badge mono">${effProto.toUpperCase()}</span>`);
  }

  if (effProto === 'https') {
    if (rm.token_source === 'repo') {
      badges.push('<span class="badge badge-success">仓库令牌</span>');
    } else if (rm.token_source === 'host') {
      badges.push('<span class="badge badge-success">域名令牌</span>');
    } else if (rm.token_source === 'provider') {
      const pName = rm.provider_name || '平台';
      if (rm.pat_state === 'vault_locked') {
        badges.push(`<span class="badge badge-warning">${escapeHtml(pName)} PAT · 已锁</span>`);
      } else {
        badges.push(`<span class="badge badge-success">${escapeHtml(pName)} PAT</span>`);
      }
    } else {
      badges.push('<span class="badge">未配令牌</span>');
    }
  } else {
    if (rm.ssh_state === 'session') {
      badges.push('<span class="badge badge-success">口令已缓存</span>');
    } else if (rm.ssh_state === 'vault') {
      badges.push('<span class="badge badge-success">保险库口令</span>');
    } else if (rm.ssh_state === 'vault_locked') {
      badges.push('<span class="badge badge-warning">口令 · 已锁</span>');
    }
  }
  return badges.join('');
}

/**
 * 执行指定或全部远端的 Fetch（含保险库解锁与凭据挑战自动续接）。
 */
export async function runFetchRemotes(r, remoteName, prune, ctx, btnEl = null) {
  if (btnEl) btnEl.disabled = true;
  try {
    const outcome = await runWithGitAuth(
      () => api.fetchRemotes(r.id, remoteName, prune),
      async (auth, ch) => {
        const rem = ch.remaining_remotes?.length ? ch.remaining_remotes : [ch.remote];
        const done = [...(ch.completed_remotes || [])];
        let lastRes = null;
        for (let i = 0; i < rem.length; i++) {
          try {
            lastRes = await api.fetchRemotes(r.id, rem[i], prune, i === 0 ? auth : null);
            done.push(rem[i]);
          } catch (ferr) {
            if (isAuthRequiredError(ferr)) {
              ferr.data.auth_challenge.completed_remotes = done;
              ferr.data.auth_challenge.remaining_remotes = rem.slice(i);
            }
            throw ferr;
          }
        }
        return lastRes;
      }
    );
    if (outcome.ok) {
      const baseMsg = prune ? 'Fetch --prune 完成' : (remoteName ? `Fetch ${remoteName} 完成` : 'Fetch 完成');
      showToast(outcome.switchedToPAT ? `${baseMsg}（已切换 PAT）` : baseMsg);
      await ctx.reloadRepo(true);
    } else {
      if (outcome.challenge?.completed_remotes?.length) {
        await ctx.reloadRepo(true);
      } else if (btnEl && btnEl.isConnected) {
        btnEl.disabled = false;
      }
    }
  } catch (err) {
    showToast(err.message);
    if (btnEl && btnEl.isConnected) btnEl.disabled = false;
  }
}

/**
 * 执行智能 Update（Fetch + 快进/合并/变基），并根据返回的结构化状态处理冲突、脏工作区阻塞与分叉确认。
 */
export async function runSmartUpdate(r, ctx, opts = {}) {
  const {
    remote = '',
    strategy = 'smart',
    prune = false,
    autoStash = false,
    skipFetch = false,
    btnEl = null,
  } = opts;

  const prevLabel = btnEl ? btnEl.textContent : '';
  if (btnEl) {
    btnEl.disabled = true;
    btnEl.textContent = '更新中...';
  }
  const restoreBtn = () => {
    if (btnEl && btnEl.isConnected) {
      btnEl.disabled = false;
      btnEl.textContent = prevLabel;
    }
  };

  try {
    const reqPayload = {
      remote,
      strategy,
      prune,
      auto_stash: autoStash,
      skip_fetch: skipFetch,
    };
    const outcome = await runWithGitAuth(
      () => api.updateRepo(r.id, reqPayload),
      (auth, ch) => api.updateRepo(r.id, { ...reqPayload, remote: ch.remote || remote, auth })
    );
    if (!outcome.ok) {
      restoreBtn();
      return;
    }
    const res = outcome.result || {};
    const patNote = outcome.switchedToPAT ? '（已切换 PAT）' : '';

    switch (res.status) {
      case 'up_to_date':
        showToast(res.ahead > 0 ? `已是最新 · 待推 ↑${res.ahead}${patNote}` : `已是最新${patNote}`);
        await ctx.reloadRepo(true);
        break;
      case 'fast_forward':
        showToast(`已快进更新 ↓${res.behind}${res.auto_stashed ? ' · 已恢复 Stash' : ''}${patNote}`);
        await ctx.reloadRepo(true, { forceDiff: true });
        break;
      case 'merged':
        showToast(`已合并更新 ↑${res.ahead} ↓${res.behind}${res.auto_stashed ? ' · 已恢复 Stash' : ''}${patNote}`);
        await ctx.reloadRepo(true, { forceDiff: true });
        break;
      case 'rebased':
        showToast(`已变基更新 ↑${res.ahead} ↓${res.behind}${res.auto_stashed ? ' · 已恢复 Stash' : ''}${patNote}`);
        await ctx.reloadRepo(true, { forceDiff: true });
        break;
      case 'fetched_only':
        showToast(`已 Fetch · 无对应远端分支${patNote}`);
        await ctx.reloadRepo(true);
        break;
      case 'conflict':
        showToast(`更新产生 ${res.conflicts?.length || 1} 个冲突`);
        await ctx.switchTab('changes');
        await ctx.reloadRepo(true, { forceDiff: true });
        break;
      case 'stash_pop_conflict':
        showToast('已更新，恢复 Stash 产生冲突');
        await ctx.switchTab('changes');
        await ctx.reloadRepo(true, { forceDiff: true });
        break;
      case 'dirty_blocked':
        await ctx.reloadRepo(true);
        restoreBtn();
        openUpdateDirtyModal(r, res, strategy, ctx);
        return;
      case 'diverged_blocked':
        await ctx.reloadRepo(true);
        restoreBtn();
        openUpdateDivergedModal(r, res, autoStash, ctx);
        return;
      default:
        showToast(`更新完成${patNote}`);
        await ctx.reloadRepo(true);
        break;
    }
    restoreBtn();
  } catch (err) {
    showToast(err.message);
    restoreBtn();
  }
}

function openUpdateDirtyModal(r, res, strategy, ctx) {
  openModal(`
    <div class="modal-head"><span>工作区存在未提交改动</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div>远端 <span class="badge mono">${escapeHtml(res.upstream || res.remote || '')}</span> 有 <span class="badge badge-primary mono">↓${res.behind}</span>${res.ahead > 0 ? ` · 本地 <span class="badge mono">↑${res.ahead}</span>` : ''}。</div>
      <div class="warn-box">未提交改动阻碍当前整合，可先自动 Stash 并在更新后恢复。</div>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mAutoStash" class="btn btn-primary">自动 Stash 并更新</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mAutoStash').onclick = async () => {
    closeModal({ silent: true });
    await runSmartUpdate(r, ctx, {
      remote: res.remote || '',
      strategy,
      autoStash: true,
      skipFetch: true,
    });
  };
}

function openUpdateDivergedModal(r, res, autoStash, ctx) {
  openModal(`
    <div class="modal-head"><span>本地与远端已分叉</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      <div>与 <span class="badge mono">${escapeHtml(res.upstream || res.remote || '')}</span> 分叉（<span class="mono">↑${res.ahead} ↓${res.behind}</span>），无法仅快进。</div>
    </div>
    <div class="modal-foot">
      <button id="mC" class="btn">取消</button>
      <button id="mRebase" class="btn">变基 (Rebase)</button>
      <button id="mMerge" class="btn btn-primary">合并 (Merge)</button>
    </div>
  `);
  document.getElementById('mX').onclick = closeModal;
  document.getElementById('mC').onclick = closeModal;
  document.getElementById('mRebase').onclick = async () => {
    closeModal({ silent: true });
    await runSmartUpdate(r, ctx, { remote: res.remote || '', strategy: 'rebase', autoStash, skipFetch: true });
  };
  document.getElementById('mMerge').onclick = async () => {
    closeModal({ silent: true });
    await runSmartUpdate(r, ctx, { remote: res.remote || '', strategy: 'merge', autoStash, skipFetch: true });
  };
}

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
  const remoteBranchTotal = remoteGroups.reduce((acc, g) => acc + (g.Branches?.length || 0), 0);

  const localsHtml = locals.length ? locals.map(lb => `
    <div class="ref-item ${lb.IsCurrent ? 'ref-item-current' : ''}">
      <div class="ref-item-top">
        <div class="ref-item-title">
          <span class="mono ref-name">${lb.IsCurrent ? '● ' : ''}${escapeHtml(lb.Name)}</span>
          ${lb.Upstream ? `<span class="badge mono">${escapeHtml(lb.Upstream)}${lb.Track ? ' · ' + escapeHtml(lb.Track) : ''}</span>` : '<span class="badge">无上游</span>'}
          ${lb.IsCurrent ? '<span class="badge badge-primary">当前</span>' : ''}
        </div>
        <div class="row-btn-group">
          ${lb.IsCurrent ? '' : `
            <button class="btn btn-xs r-co-local" data-br="${escapeHtml(lb.Name)}">切换</button>
            <button class="btn btn-xs r-merge-ref" data-ref="${escapeHtml(lb.Name)}">合并</button>
          `}
          <button class="btn btn-xs r-ren-local" data-br="${escapeHtml(lb.Name)}">改名</button>
          ${lb.IsCurrent ? '' : `<button class="btn btn-xs btn-danger r-del-local" data-br="${escapeHtml(lb.Name)}">删</button>`}
        </div>
      </div>
      <div class="ref-item-sub">
        <span class="mono muted">${escapeHtml(lb.Commit)}</span>
        <span class="muted truncate" title="${escapeHtml(lb.Subject)}">${escapeHtml(lb.Subject)}</span>
      </div>
    </div>
  `).join('') : '<div class="sub-row muted">无本地分支</div>';

  const stashesHtml = stashes.length ? stashes.map(st => `
    <div class="ref-item">
      <div class="ref-item-top">
        <div class="ref-item-title">
          <span class="badge mono">${escapeHtml(st.ref)}</span>
          <span class="mono muted" style="font-size:11.5px">${escapeHtml(st.age)}</span>
        </div>
        <div class="row-btn-group">
          <button class="btn btn-xs r-st-diff" data-ref="${escapeHtml(st.ref)}">Diff</button>
          <button class="btn btn-xs r-st-apply" data-ref="${escapeHtml(st.ref)}">Apply</button>
          <button class="btn btn-xs btn-primary r-st-pop" data-ref="${escapeHtml(st.ref)}">Pop</button>
          <button class="btn btn-xs btn-danger r-st-drop" data-ref="${escapeHtml(st.ref)}">删</button>
        </div>
      </div>
      <div class="ref-item-sub">
        <span class="truncate" title="${escapeHtml(st.message)}">${escapeHtml(st.message)}</span>
      </div>
    </div>
  `).join('') : '<div class="sub-row muted">暂无 Stash</div>';

  const tagsHtml = tags.length ? tags.map(t => `
    <div class="ref-item">
      <div class="ref-item-top">
        <div class="ref-item-title">
          <span class="ref-badge ref-tag mono">🏷 ${escapeHtml(t.name)}</span>
          <span class="mono muted">${escapeHtml(t.commit)}</span>
          ${t.age ? `<span class="mono muted" style="font-size:11.5px">${escapeHtml(t.age)}</span>` : ''}
        </div>
        <div class="row-btn-group">
          ${remotes.length ? `<button class="btn btn-xs r-tag-push" data-tag="${escapeHtml(t.name)}">推送</button>` : ''}
          <button class="btn btn-xs btn-danger r-tag-del" data-tag="${escapeHtml(t.name)}">删</button>
        </div>
      </div>
      ${t.subject ? `<div class="ref-item-sub"><span class="muted truncate" title="${escapeHtml(t.subject)}">${escapeHtml(t.subject)}</span></div>` : ''}
    </div>
  `).join('') : '<div class="sub-row muted">暂无标签</div>';

  const remotesHtml = remotes.length ? remotes.map(rm => `
    <div class="ref-item">
      <div class="ref-item-top">
        <div class="ref-item-title">
          <span class="mono ref-name">${escapeHtml(rm.name)}</span>
          ${rm.user ? `<span class="badge mono">${escapeHtml(rm.user)}</span>` : ''}
          ${remoteAuthBadgesHtml(rm)}
        </div>
        <div class="row-btn-group">
          <button class="btn btn-xs r-fetch-one" data-rm="${escapeHtml(rm.name)}">Fetch</button>
          <button class="btn btn-xs r-rm-url" data-rm="${escapeHtml(rm.name)}">URL</button>
          <button class="btn btn-xs r-rm-ren" data-rm="${escapeHtml(rm.name)}">改名</button>
          <button class="btn btn-xs r-rm-cfg" data-rm="${escapeHtml(rm.name)}">凭据</button>
          <button class="btn btn-xs btn-danger r-rm-del" data-rm="${escapeHtml(rm.name)}">删</button>
        </div>
      </div>
      <div class="ref-item-sub">
        <span class="mono muted truncate" title="${escapeHtml(rm.push_url || rm.fetch_url)}">${escapeHtml(rm.push_url || rm.fetch_url)}</span>
      </div>
    </div>
  `).join('') : '<div class="sub-row muted">无远端</div>';

  const remoteBrHtml = remoteGroups.length ? remoteGroups.map(grp => `
    <div class="subpanel">
      <div class="subpanel-head">
        <span>远端分支 · ${escapeHtml(grp.Remote)} <span class="mono muted">${grp.Branches.length}</span></span>
        <button class="text-btn r-fetch-one" data-rm="${escapeHtml(grp.Remote)}">Fetch</button>
      </div>
      <div class="subpanel-list" style="max-height:360px">
        ${grp.Branches.map(rb => `
          <div class="ref-item">
            <div class="ref-item-top">
              <div class="ref-item-title">
                <span class="mono ref-name">${escapeHtml(rb.FullName)}</span>
                ${rb.HasLocalTracking
                  ? `<span class="badge badge-success">${escapeHtml(rb.LocalBranch)}</span>`
                  : '<span class="badge badge-warning">无本地追溯</span>'}
              </div>
              <div class="row-btn-group">
                <button class="btn btn-xs r-co-remote" data-full="${escapeHtml(rb.FullName)}">切换</button>
                <button class="btn btn-xs r-merge-ref" data-ref="${escapeHtml(rb.FullName)}">合并</button>
              </div>
            </div>
            <div class="ref-item-sub">
              <span class="mono muted">${escapeHtml(rb.Commit)}</span>
              <span class="muted truncate" title="${escapeHtml(rb.Subject)}">${escapeHtml(rb.Subject)}</span>
            </div>
          </div>
        `).join('')}
      </div>
    </div>
  `).join('') : `
    <div class="subpanel">
      <div class="subpanel-head"><span>远端分支</span><span class="mono muted">0</span></div>
      <div class="sub-row muted">无远端分支</div>
    </div>
  `;

  const repoScroll = document.querySelector('#repoWorkbench .repo-scroll');
  const prevRepoScrollTop = repoScroll ? repoScroll.scrollTop : 0;
  const prevStashTop = body.querySelector('#rStashList')?.scrollTop || 0;
  const prevTagTop = body.querySelector('#rTagList')?.scrollTop || 0;
  body.dataset.tabView = 'branches';

  body.innerHTML = `
    <div class="branch-workbench-grid">
      <div class="domain-col">
        <div class="domain-col-head">
          <div class="domain-col-title">
            <span>本地</span>
            <span class="mono muted">${locals.length} 分支 · ${stashes.length} Stash · ${tags.length} Tag</span>
          </div>
          <div class="row-btn-group">
            <button id="gNewBranchBtn" class="btn btn-xs">+ 分支</button>
            <button id="gStashPushBtn" class="btn btn-xs" ${hasDirty ? '' : 'disabled'}>+ Stash</button>
          </div>
        </div>

        <div class="subpanel">
          <div class="subpanel-head">
            <span>本地分支 <span class="mono muted">${locals.length}</span></span>
          </div>
          <div class="subpanel-list" style="max-height:360px">${localsHtml}</div>
        </div>

        <div class="subpanel">
          <div class="subpanel-head">
            <span>Stash 贮藏 <span class="mono muted">${stashes.length}</span></span>
            ${hasDirty ? '<button id="gStashHeadBtn" class="text-btn">+ 贮藏</button>' : ''}
          </div>
          <div id="rStashList" class="subpanel-list" style="max-height:240px">${stashesHtml}</div>
        </div>

        <div class="subpanel">
          <div class="subpanel-head">
            <span>Git Tags <span class="mono muted">${tags.length}</span></span>
            <button id="gNewTagBtn" class="text-btn">+ 新建</button>
          </div>
          <div id="rTagList" class="subpanel-list" style="max-height:240px">${tagsHtml}</div>
        </div>
      </div>

      <div class="domain-col">
        <div class="domain-col-head">
          <div class="domain-col-title">
            <span>远端</span>
            <span class="mono muted">${remotes.length} 远端 · ${remoteBranchTotal} 远端分支</span>
          </div>
          <div class="row-btn-group">
            ${remotes.length ? '<button id="gFetchPruneBtn" class="btn btn-xs" title="清理远端已删分支">Fetch --prune</button>' : ''}
            <button id="gAddRemoteBtn" class="btn btn-xs">+ 远端</button>
          </div>
        </div>

        <div class="subpanel">
          <div class="subpanel-head">
            <span>远端仓库 <span class="mono muted">${remotes.length}</span></span>
          </div>
          ${remotesHtml}
        </div>

        ${remoteBrHtml}
      </div>
    </div>
  `;

  if (prevStashTop > 0) {
    const sl = body.querySelector('#rStashList');
    if (sl) sl.scrollTop = prevStashTop;
  }
  if (prevTagTop > 0) {
    const tl = body.querySelector('#rTagList');
    if (tl) tl.scrollTop = prevTagTop;
  }
  if (repoScroll && prevRepoScrollTop > 0) {
    repoScroll.scrollTop = prevRepoScrollTop;
  }

  // Remote fetch & header actions
  const fpBtn = body.querySelector('#gFetchPruneBtn');
  if (fpBtn) fpBtn.onclick = (e) => runFetchRemotes(r, '', true, ctx, e.currentTarget);
  body.querySelectorAll('.r-fetch-one').forEach(btn => {
    btn.onclick = () => runFetchRemotes(r, btn.getAttribute('data-rm'), false, ctx, btn);
  });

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
      const remoteName = remotes[0]?.name || '';
      btn.disabled = true;
      try {
        const outcome = await runWithGitAuth(
          () => api.tagPush(r.id, remoteName, tag),
          (auth, ch) => api.tagPush(r.id, ch.remote, tag, auth)
        );
        if (outcome.ok) {
          showToast(`已推送标签 ${tag}`);
          if (outcome.saved || outcome.switchedToPAT) await ctx.reloadRepo(true);
        }
      } catch (err) {
        showToast(err.message);
      } finally {
        if (btn.isConnected) btn.disabled = false;
      }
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
      <label class="field-label">起点（留空基于 HEAD）<input id="cbStart" class="field-input mono" value="${escapeHtml(startPoint)}" placeholder="HEAD / 分支 / SHA" /></label>
      <label class="chk-row"><input type="checkbox" id="cbCo" checked /><span>创建后立即切换</span></label>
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
      showToast(co ? `已切换至 ${name}` : `已创建 ${name}`);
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
      <div>确认删除本地分支 <strong class="mono">${escapeHtml(name)}</strong>？（<span class="mono">git branch -d</span>）</div>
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
      showToast(`已删除 ${name}`);
      await ctx.reloadRepo(true);
    } catch (err) {
      openModal(`
        <div class="modal-head"><span>分支尚未合并</span><button id="mX" class="mini-btn">✕</button></div>
        <div class="modal-body field-stack">
          <div class="warn-box">${escapeHtml(err.message)}</div>
          <div>强制删除 <strong class="mono">${escapeHtml(name)}</strong>（<span class="mono">git branch -D</span>）？</div>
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
          showToast(`已强制删除 ${name}`);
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
      <div>将 <span class="badge mono">${escapeHtml(targetRef)}</span> 合并入 <span class="badge badge-primary mono">${escapeHtml(currentBranch || 'HEAD')}</span></div>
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
        showToast(`合并产生 ${res.conflicts?.length || 1} 个冲突`);
        await ctx.switchTab('changes');
        await ctx.reloadRepo(true);
      } else if (res.status === 'up_to_date') {
        showToast('已是最新');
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

export function openCheckoutModal(r, hasDirty, target, ctx) {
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
      ${hasDirty ? '<div class="warn-box">工作区存在未提交改动，建议先 Stash 再切换。</div>' : ''}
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

export function openPushModal(r, remotes, ctx) {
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
          <span style="display:inline-flex;align-items:center;gap:4px;flex-shrink:0">${remoteAuthBadgesHtml(rm)}</span>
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
    btn.textContent = '推送中...';
    try {
      const outcome = await runWithGitAuth(
        () => api.pushRemotes(r.id, picked, withTags),
        (auth, ch) => {
          const rem = ch.remaining_remotes?.length ? ch.remaining_remotes : [ch.remote];
          return api.pushRemotes(r.id, rem, withTags, auth);
        }
      );
      if (outcome.ok) {
        closeModal({ silent: true });
        showToast(outcome.switchedToPAT
          ? `已推送至 ${picked.join(', ')}（已切换 PAT）`
          : `已推送至 ${picked.join(', ')}`);
        await ctx.reloadRepo(true);
      } else if (outcome.challenge?.completed_remotes?.length) {
        await ctx.reloadRepo(true);
      } else if (btn.isConnected) {
        btn.disabled = false;
        btn.textContent = '推送';
      }
    } catch (err) {
      showToast(err.message);
      if (btn.isConnected) {
        btn.disabled = false;
        btn.textContent = '推送';
      }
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
      showToast(`已更新 ${rm.name}`);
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
      showToast(`已重命名为 ${next}`);
      await ctx.reloadRepo(true);
    } catch (err) { showToast(err.message); }
  };
}

async function openRemoteConfigModal(r, rm, ctx) {
  const canSwitch = !!(rm.can_switch_to_https || rm.can_switch_to_ssh);
  const rawProto = rm.protocol || (rm.is_https ? 'https' : 'ssh');
  let selectedMode = rm.remote_auth_mode || '';
  let sshAgentAvail = false;
  if (rawProto === 'ssh' || canSwitch) {
    try {
      const snap = await api.listSSHKeys();
      sshAgentAvail = !!snap.agent_available;
    } catch {}
  }

  const resolvePreviewProto = () => {
    const mode = selectedMode || rm.provider_auth_mode || 'auto';
    if (mode === 'pat' && rawProto === 'ssh' && rm.can_switch_to_https) return 'https';
    if (mode === 'ssh' && rawProto === 'https' && rm.can_switch_to_ssh) return 'ssh';
    return rawProto;
  };

  const inheritLabel = () => {
    if (rm.provider_name) {
      if (rm.provider_auth_mode === 'pat') return `跟随 ${rm.provider_name}（优先 PAT）`;
      if (rm.provider_auth_mode === 'ssh') return `跟随 ${rm.provider_name}（优先 SSH）`;
      return `跟随 ${rm.provider_name}（按 URL）`;
    }
    return '跟随远端 URL';
  };

  const render = () => {
    const effProto = resolvePreviewProto();
    const isEffectiveHTTPS = effProto === 'https';

    const switchBtnHtml = rm.can_switch_to_https
      ? `<button id="rcSwitchProto" class="btn btn-xs" title="${escapeHtml(rm.alt_https_url || '')}">URL 切为 HTTPS</button>`
      : rm.can_switch_to_ssh
        ? `<button id="rcSwitchProto" class="btn btn-xs" title="${escapeHtml(rm.alt_ssh_url || '')}">URL 切为 SSH</button>`
        : '';

    const modeSectionHtml = canSwitch ? `
      <div class="auth-switch-bar">
        <div style="display:flex;align-items:center;gap:8px;flex:1;min-width:180px">
          <span class="muted" style="flex-shrink:0">推拉方式</span>
          <select id="rcAuthMode" class="select" style="flex:1">
            <option value="" ${selectedMode === '' ? 'selected' : ''}>${escapeHtml(inheritLabel())}</option>
            ${rm.provider_auth_mode && rm.provider_auth_mode !== 'auto' ? `<option value="auto" ${selectedMode === 'auto' ? 'selected' : ''}>按远端 URL（${rawProto.toUpperCase()}）</option>` : ''}
            <option value="pat" ${selectedMode === 'pat' ? 'selected' : ''}>优先 PAT（临时 HTTPS）</option>
            <option value="ssh" ${selectedMode === 'ssh' ? 'selected' : ''}>优先 SSH（临时 SSH）</option>
          </select>
        </div>
        ${switchBtnHtml}
      </div>
    ` : '';

    let patHintHtml = '';
    if (isEffectiveHTTPS && rm.token_source === 'provider') {
      const pName = rm.provider_name || '平台';
      patHintHtml = `<div class="muted" style="font-size:12px">当前生效：<strong style="color:var(--fg)">${escapeHtml(pName)} PAT</strong>${rm.pat_state === 'vault_locked' ? '（保险库已锁）' : ''}</div>`;
    }

    const httpsBodyHtml = `
      ${patHintHtml}
      <label class="field-label">
        <span>用户名</span>
        <input id="rcUser" class="field-input mono" value="${escapeHtml(rm.user || '')}" placeholder="留空使用默认" />
      </label>
      <label class="field-label">
        <span>${rm.token_source === 'provider' ? '覆盖令牌（可选）' : '访问令牌'}</span>
        <input id="rcToken" type="password" class="field-input mono" placeholder="留空不修改" />
      </label>
      <label class="field-label">
        <span>作用域</span>
        <select id="rcScope" class="select">
          <option value="repo">仅 ${escapeHtml(rm.name)}</option>
          ${rm.host ? `<option value="host">${escapeHtml(rm.host)}</option>` : ''}
        </select>
      </label>
    `;

    const sshStatusLabel = rm.ssh_state === 'session'
      ? '已缓存（本次会话）'
      : rm.ssh_state === 'vault'
        ? '已存保险库'
        : rm.ssh_state === 'vault_locked'
          ? '保险库已存（已锁定）'
          : '未缓存';

    const sshBodyHtml = `
      <div class="auth-switch-bar">
        <span>SSH 口令：<strong class="mono">${escapeHtml(sshStatusLabel)}</strong></span>
        ${rm.ssh_state && rm.ssh_state !== 'none' ? '<button id="rcClearSSH" class="btn btn-xs btn-danger">清除口令</button>' : ''}
      </div>
      <label class="field-label">
        <span>私钥路径（留空按域名匹配）</span>
        <input id="rcSSHKey" class="field-input mono" value="${escapeHtml(rm.ssh_key_display || '')}" placeholder="~/.ssh/id_ed25519" />
      </label>
      <label class="field-label">
        <span>预设 SSH 口令</span>
        <input id="rcSSHPass" type="password" class="field-input mono" placeholder="留空不修改" autocomplete="off" />
      </label>
      <div class="auth-save-row">
        <span class="muted" style="font-size:12px">记住方式</span>
        <select id="rcSSHPersist" class="select">
          <option value="session">本次会话</option>
          <option value="vault">存入保险库</option>
        </select>
      </div>
      ${sshAgentAvail ? `
        <label class="chk-row">
          <input type="checkbox" id="rcSSHAgent" checked />
          <span>同步加载到 ssh-agent</span>
        </label>
      ` : ''}
    `;

    const hasDirectToken = rm.token_source === 'repo' || rm.token_source === 'host';

    openModal(`
      <div class="modal-head"><span>远端凭据 · ${escapeHtml(rm.name)}</span><button id="mX" class="mini-btn">✕</button></div>
      <div class="modal-body field-stack">
        <div class="mono muted truncate" style="font-size:12px" title="${escapeHtml(rm.push_url || rm.fetch_url)}">${escapeHtml(rm.push_url || rm.fetch_url)}</div>
        ${modeSectionHtml}
        ${isEffectiveHTTPS ? httpsBodyHtml : sshBodyHtml}
      </div>
      <div class="modal-foot">
        ${isEffectiveHTTPS && hasDirectToken ? '<button id="mClear" class="btn btn-danger" style="margin-right:auto">清除令牌</button>' : ''}
        <button id="mC" class="btn">取消</button>
        <button id="mO" class="btn btn-primary">保存</button>
      </div>
    `);

    document.getElementById('mX').onclick = closeModal;
    document.getElementById('mC').onclick = closeModal;

    const modeSel = document.getElementById('rcAuthMode');
    if (modeSel) {
      modeSel.onchange = () => {
        selectedMode = modeSel.value;
        render();
      };
    }

    const swBtn = document.getElementById('rcSwitchProto');
    if (swBtn) {
      swBtn.onclick = async () => {
        const target = rm.can_switch_to_https ? 'https' : 'ssh';
        swBtn.disabled = true;
        try {
          const res = await api.remoteSwitchProtocol(r.id, rm.name, target);
          closeModal();
          showToast(`已切为 ${target.toUpperCase()}`);
          await ctx.reloadRepo(true);
        } catch (err) {
          showToast(err.message);
          if (swBtn.isConnected) swBtn.disabled = false;
        }
      };
    }

    const clearBtn = document.getElementById('mClear');
    if (clearBtn) {
      clearBtn.onclick = async () => {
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
    }

    const clearSSHBtn = document.getElementById('rcClearSSH');
    if (clearSSHBtn) {
      clearSSHBtn.onclick = async () => {
        const targetKey = rm.ssh_key_id || (rm.host ? `host:${rm.host}` : '');
        if (!targetKey) return;
        try {
          await api.deleteSSHKey(targetKey, 'all');
          closeModal();
          showToast('已清除 SSH 口令');
          await ctx.reloadRepo(true);
        } catch (err) {
          showToast(err.message);
        }
      };
    }

    document.getElementById('mO').onclick = async () => {
      const btn = document.getElementById('mO');
      btn.disabled = true;
      try {
        if (canSwitch && selectedMode !== (rm.remote_auth_mode || '')) {
          await api.remoteAuthMode(r.id, rm.name, selectedMode);
        }
        if (isEffectiveHTTPS) {
          const userVal = document.getElementById('rcUser')?.value.trim() || '';
          const tokVal = document.getElementById('rcToken')?.value.trim() || '';
          if (tokVal || userVal !== (rm.user || '')) {
            await api.remoteConfig(r.id, {
              remote: rm.name,
              user: userVal,
              update_user: userVal !== (rm.user || ''),
              token: tokVal,
              scope: document.getElementById('rcScope').value,
            });
          }
        } else {
          const sshPass = document.getElementById('rcSSHPass')?.value || '';
          if (sshPass) {
            const payload = {
              key_id: document.getElementById('rcSSHKey')?.value.trim() || '',
              host: rm.host || '',
              passphrase: sshPass,
              persist: document.getElementById('rcSSHPersist')?.value || 'session',
              add_to_agent: !!document.getElementById('rcSSHAgent')?.checked,
            };
            try {
              await api.saveSSHKey(payload);
            } catch (err) {
              if (isVaultRequiredError(err)) {
                const unlocked = await openVaultUnlockModal({ code: err.code, resume: true });
                if (!unlocked.ok) {
                  render();
                  return;
                }
                await api.saveSSHKey(payload);
              } else {
                throw err;
              }
            }
          }
        }
        closeModal();
        showToast('已保存');
        await ctx.reloadRepo(true);
      } catch (err) {
        showToast(err.message);
        if (btn.isConnected) btn.disabled = false;
      }
    };
  };

  render();
}

export function openStashPushModal(r, ctx) {
  openModal(`
    <div class="modal-head"><span>贮藏改动 (Stash)</span><button id="mX" class="mini-btn">✕</button></div>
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
      showToast('已贮藏');
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      btn.disabled = false;
    }
  };
}

export async function openStashDiffModal(repoId, ref) {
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
    <div class="modal-head"><span>新建 Tag</span><button id="mX" class="mini-btn">✕</button></div>
    <div class="modal-body field-stack">
      ${targetHint ? `<div class="info-box mono truncate" title="${escapeHtml(targetHint)}">${escapeHtml(targetHint)}</div>` : ''}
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
        const outcome = await runWithGitAuth(
          () => api.tagPush(r.id, remotes[0].name, name),
          (auth, ch) => api.tagPush(r.id, ch.remote, name, auth)
        );
        if (outcome.ok) {
          closeModal({ silent: true });
          showToast(`已创建并推送 ${name}`);
        } else if (outcome.cancelled) {
          showToast(`已创建本地标签 ${name}`);
        }
      } else {
        closeModal();
        showToast(`已创建 ${name}`);
      }
      await ctx.reloadRepo(true);
    } catch (err) {
      showToast(err.message);
      if (btn.isConnected) btn.disabled = false;
    }
  };
}
