import { api } from '../api.js';
import { store } from '../store.js';
import { escapeHtml, showToast, openModal, closeModal } from './ui.js';
import { isAuthRequiredError, openAuthChallengeModal, runWithGitAuth } from './auth_modal.js';
import { isVaultRequiredError, openVaultUnlockModal } from './vault_modal.js';

function getDraft(repoId) {
  if (!store.commitDraftByRepo.has(repoId)) {
    store.commitDraftByRepo.set(repoId, { message: '', amend: false });
  }
  return store.commitDraftByRepo.get(repoId);
}

/**
 * 打开独立 Commit 弹窗：支持查看待提交文件、切换仅提交暂存/全量提交、多行说明、Amend 以及提交并推送。
 */
export function openCommitModal(detail, ctx) {
  const r = detail.repo;
  const ch = detail.changes || { conflicts: [], staged: [], unstaged: [], untracked: [] };
  const conflicts = ch.conflicts || [];
  const staged = ch.staged || [];
  const unstaged = ch.unstaged || [];
  const untracked = ch.untracked || [];
  const remotes = detail.remotes || [];
  const hasConflicts = conflicts.length > 0;
  const totalChanges = staged.length + unstaged.length + untracked.length;
  const draft = getDraft(r.id);

  // 工作区完全干净时自动切到 Amend 模式（支持直接修订上次提交说明）
  if (totalChanges === 0 && !hasConflicts) {
    draft.amend = true;
  }

  // mode: 'staged' | 'all'
  let commitMode = staged.length > 0 ? 'staged' : 'all';
  let pushSelected = remotes.length ? [remotes[0].name] : [];

  const render = () => {
    const activeFiles = draft.amend
      ? (commitMode === 'all' && totalChanges > 0 ? [...staged, ...unstaged, ...untracked] : staged)
      : (commitMode === 'staged' ? staged : [...staged, ...unstaged, ...untracked]);

    const modeHint = (() => {
      if (hasConflicts) return `<div class="warn-box">当前存在 ${conflicts.length} 个未解决冲突，请先在「改动」中解决冲突后再提交。</div>`;
      if (totalChanges === 0) return '<div class="info-box">工作区干净，当前为修订上次提交（Amend）模式。</div>';
      return '';
    })();

    const filesPreviewHtml = activeFiles.length
      ? activeFiles.map(f => `<div class="cm-file-row mono"><span class="badge">${escapeHtml(f.code || '?')}</span><span class="truncate" title="${escapeHtml(f.path)}">${escapeHtml(f.path)}</span></div>`).join('')
      : `<div class="muted" style="padding:8px 10px;font-size:12px">${draft.amend ? '仅修改上次提交说明，不附带新文件变动' : '暂无待提交文件'}</div>`;

    const primaryLabel = draft.amend
      ? (activeFiles.length ? `修订提交 (+${activeFiles.length})` : '修订上次提交')
      : (commitMode === 'staged' ? `提交暂存 (${staged.length})` : `全部暂存并提交 (${totalChanges})`);

    const canSubmit = !hasConflicts && (draft.amend || activeFiles.length > 0);

    openModal(`
      <div class="modal-head">
        <span>提交改动 · <span class="mono">${escapeHtml(r.branch || 'detached')}</span></span>
        <button id="mX" class="mini-btn">✕</button>
      </div>
      <div class="modal-body field-stack">
        ${modeHint}

        ${!hasConflicts && totalChanges > 0 ? `
          <div class="cm-mode-row">
            <div class="view-switch">
              <button type="button" class="vs-btn ${commitMode === 'staged' ? 'active' : ''}" data-cmode="staged" ${staged.length === 0 ? 'disabled' : ''}>仅暂存 (${staged.length})</button>
              <button type="button" class="vs-btn ${commitMode === 'all' ? 'active' : ''}" data-cmode="all">全部改动 (${totalChanges})</button>
            </div>
            <span class="mono muted" style="font-size:11.5px">+${staged.length} ~${unstaged.length} ?${untracked.length}</span>
          </div>
        ` : ''}

        <div class="cm-files-box">
          <div class="cm-files-head">
            <span>本次提交包含的文件</span>
            <span class="mono muted">${activeFiles.length}</span>
          </div>
          <div class="cm-files-list">${filesPreviewHtml}</div>
        </div>

        <label class="field-label">
          <span>提交说明（Ctrl/Cmd+Enter 快速提交）</span>
          <textarea id="cmMsgInp" class="commit-textarea" rows="4" placeholder="首行摘要&#10;&#10;可选详细正文...">${escapeHtml(draft.message)}</textarea>
        </label>

        <div class="cm-opts-row">
          <label class="chk-row">
            <input type="checkbox" id="cmAmendChk" ${draft.amend ? 'checked' : ''} ${hasConflicts || totalChanges === 0 ? 'disabled' : ''} />
            <span>Amend（修订上次提交）</span>
          </label>
          ${draft.amend && r.has_upstream && !r.ahead ? '<span class="badge badge-warning">上次提交已推送，修订将改写哈希</span>' : ''}
        </div>

        ${remotes.length > 1 ? `
          <div class="cm-remotes-box">
            <span class="muted" style="font-size:12px">「提交并推送」目标远端：</span>
            <div class="cm-remotes-row">
              ${remotes.map(rm => `
                <label class="chk-row mono" style="font-size:12px">
                  <input type="checkbox" class="cm-rm-chk" value="${escapeHtml(rm.name)}" ${pushSelected.includes(rm.name) ? 'checked' : ''} />
                  <span>${escapeHtml(rm.name)}</span>
                </label>
              `).join('')}
            </div>
          </div>
        ` : ''}
      </div>
      <div class="modal-foot">
        <button id="mC" class="btn">取消</button>
        ${remotes.length ? `<button id="cmPushBtn" class="btn" ${canSubmit ? '' : 'disabled'}>提交并推送</button>` : ''}
        <button id="cmOkBtn" class="btn btn-primary" ${canSubmit ? '' : 'disabled'}>${escapeHtml(primaryLabel)}</button>
      </div>
    `);
    document.getElementById('modalCard').classList.add('modal-card-lg');

    document.getElementById('mX').onclick = closeModal;
    document.getElementById('mC').onclick = closeModal;

    const msgInp = document.getElementById('cmMsgInp');
    msgInp.oninput = () => { draft.message = msgInp.value; };
    msgInp.focus();
    msgInp.setSelectionRange(msgInp.value.length, msgInp.value.length);

    document.querySelectorAll('[data-cmode]').forEach(btn => {
      btn.onclick = () => {
        if (btn.disabled) return;
        commitMode = btn.getAttribute('data-cmode');
        render();
      };
    });

    document.querySelectorAll('.cm-rm-chk').forEach(chk => {
      chk.onchange = () => {
        pushSelected = Array.from(document.querySelectorAll('.cm-rm-chk:checked')).map(x => x.value);
      };
    });

    const amendChk = document.getElementById('cmAmendChk');
    if (amendChk) {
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
        render();
      };
    }

    const doSubmit = async (withPush) => {
      const msg = draft.message.trim();
      if (!msg) { showToast('请输入提交说明'); msgInp.focus(); return; }
      const pushTargets = withPush
        ? (remotes.length === 1 ? [remotes[0].name] : pushSelected)
        : [];
      if (withPush && !pushTargets.length) {
        showToast('请至少选择一个推送远端');
        return;
      }

      const okBtn = document.getElementById('cmOkBtn');
      const pushBtn = document.getElementById('cmPushBtn');
      okBtn.disabled = true;
      if (pushBtn) pushBtn.disabled = true;

      try {
        const useStageAll = commitMode === 'all' && totalChanges > 0;
        await api.commitFlexible(r.id, {
          message: msg,
          amend: !!draft.amend,
          staged_only: !useStageAll,
          stage_all: useStageAll,
          push_remotes: pushTargets,
        });
        draft.message = '';
        draft.amend = false;
        closeModal();
        showToast(withPush ? `已提交并推送至 ${pushTargets.join(', ')}` : '提交完成');
        await ctx.reloadRepo(true);
      } catch (err) {
        if (isVaultRequiredError(err)) {
          const alreadyCommitted = err.data?.committed !== false;
          if (alreadyCommitted) {
            draft.message = '';
            draft.amend = false;
          }
          const unlocked = await openVaultUnlockModal({ code: err.code, message: err.message, resume: true });
          if (unlocked.ok && pushTargets.length) {
            try {
              const outcome = await runWithGitAuth(
                () => api.pushRemotes(r.id, pushTargets, false),
                (auth, curCh) => {
                  const rem = curCh.remaining_remotes?.length ? curCh.remaining_remotes : [curCh.remote];
                  return api.pushRemotes(r.id, rem, false, auth);
                }
              );
              if (outcome.ok) {
                showToast(`已提交并推送至 ${pushTargets.join(', ')}`);
              } else if (outcome.cancelled) {
                showToast('已提交，已取消推送');
              }
            } catch (perr) {
              showToast(`已提交，推送失败: ${perr.message}`);
            }
          } else if (pushTargets.length) {
            showToast('已提交，已取消推送');
          }
          await ctx.reloadRepo(true);
          return;
        }
        if (isAuthRequiredError(err)) {
          const ch = err.data.auth_challenge;
          if (ch.committed) {
            draft.message = '';
            draft.amend = false;
          }
          const outcome = await openAuthChallengeModal(ch, (auth, curCh) => {
            const rem = curCh.remaining_remotes?.length ? curCh.remaining_remotes : [curCh.remote];
            return api.pushRemotes(r.id, rem, false, auth);
          });
          if (outcome.ok) {
            showToast(`已提交并推送至 ${pushTargets.join(', ')}`);
          } else if (outcome.cancelled && ch.committed) {
            showToast('提交已成功，已取消后续推送');
          }
          await ctx.reloadRepo(true);
          return;
        }
        showToast(err.message);
        okBtn.disabled = false;
        if (pushBtn) pushBtn.disabled = false;
      }
    };

    document.getElementById('cmOkBtn').onclick = () => doSubmit(false);
    const pushBtn = document.getElementById('cmPushBtn');
    if (pushBtn) pushBtn.onclick = () => doSubmit(true);
    msgInp.onkeydown = (e) => {
      if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && canSubmit) {
        doSubmit(false);
      }
    };
  };

  // 工作区干净进入 Amend 时先自动预填上次提交说明
  if (totalChanges === 0 && !hasConflicts && !draft.message.trim()) {
    api.repoHeadMessage(r.id)
      .then(res => { if (res.message) draft.message = res.message; render(); })
      .catch(() => render());
  } else {
    render();
  }
}
