import { api } from '../api.js';
import { escapeHtml, showToast, openModal, closeModal } from './ui.js';
import { isVaultRequiredError, openVaultUnlockModal } from './vault_modal.js';

export function isAuthRequiredError(err) {
  return !!(err && err.code === 'auth_required' && err.data && err.data.auth_challenge);
}

function opSubmitLabel(op) {
  switch (op) {
    case 'push':
    case 'commit_push':
      return '推送';
    case 'fetch':
      return 'Fetch';
    case 'pull':
      return 'Pull';
    case 'update':
      return '更新';
    case 'tag_push':
      return '推送标签';
    default:
      return '继续';
  }
}

/**
 * 弹出远端凭据输入框并在用户输入后执行重试；
 * 支持 SSH 口令会话/保险库缓存、ssh-agent 同步，以及 SSH 与 PAT 双凭据一键切换。
 */
export function openAuthChallengeModal(initialChallenge, executeWithAuth) {
  return new Promise((resolve) => {
    let challenge = initialChallenge;
    let userDraft = challenge.user || '';
    let saveChecked = true;
    let saveScope = 'repo';
    let sshPersist = 'session'; // 'session' | 'vault' | 'once'
    let addToAgent = !!challenge.ssh_agent_available;
    let inlineError = '';
    let busy = false;
    let settled = false;

    const finish = (outcome) => {
      if (settled) return;
      settled = true;
      resolve(outcome);
    };

    const cancel = () => {
      if (busy) return;
      closeModal({ silent: true });
      finish({ ok: false, cancelled: true, challenge });
    };

    const runAction = async (authOverride, opts = {}) => {
      if (busy) return;
      busy = true;
      inlineError = '';
      render();

      try {
        const result = await executeWithAuth(authOverride, challenge);
        busy = false;
        closeModal({ silent: true });
        finish({
          ok: true,
          result,
          challenge,
          saved: !!opts.saved,
          switchedToPAT: !!opts.switchedToPAT,
        });
      } catch (err) {
        busy = false;
        if (isVaultRequiredError(err)) {
          const unlocked = await openVaultUnlockModal({ code: err.code, message: err.message, resume: true });
          if (unlocked.ok) {
            challenge = {
              ...challenge,
              vault_initialized: true,
              vault_unlocked: true,
            };
            await runAction(authOverride, opts);
          } else {
            render();
          }
          return;
        }
        if (isAuthRequiredError(err)) {
          const nextCh = err.data.auth_challenge;
          const sameRemote = nextCh.remote === challenge.remote && nextCh.kind === challenge.kind;
          challenge = nextCh;
          if (!sameRemote) {
            userDraft = nextCh.user || '';
            addToAgent = !!nextCh.ssh_agent_available;
            inlineError = '';
          } else {
            if (!userDraft && nextCh.user) userDraft = nextCh.user;
            inlineError = nextCh.kind === 'ssh_passphrase'
              ? '口令验证未通过'
              : '凭据验证未通过';
          }
          render();
          return;
        }
        closeModal({ silent: true });
        finish({ ok: false, error: err, challenge });
        showToast(err.message);
      }
    };

    const render = () => {
      const isSSHPass = challenge.kind === 'ssh_passphrase';
      const title = isSSHPass
        ? `SSH 口令 · ${challenge.remote}`
        : `远端凭据 · ${challenge.remote}`;

      const subLine = isSSHPass
        ? (challenge.ssh_key_display || challenge.url || '')
        : (challenge.effective_url || challenge.url || '');
      const subTitle = isSSHPass
        ? (challenge.ssh_key_path || challenge.url || '')
        : (challenge.effective_url || challenge.url || '');

      let noticeHtml = '';
      if (inlineError) {
        noticeHtml = `<div class="warn-box">${escapeHtml(inlineError)}</div>`;
      } else if (challenge.has_saved_token) {
        noticeHtml = `<div class="warn-box">${isSSHPass ? '已保存的 SSH 口令未通过' : '已保存的凭据认证失败'}</div>`;
      }

      const committedHtml = challenge.committed
        ? `<div class="muted" style="font-size:12px">本地已提交，推送至 <span class="mono">${escapeHtml(challenge.remote)}</span> 需要验证</div>`
        : '';

      const completedHtml = challenge.completed_remotes?.length
        ? `<div class="muted" style="font-size:12px">已完成：<span class="mono">${escapeHtml(challenge.completed_remotes.join(', '))}</span></div>`
        : '';

      const detailText = (challenge.detail || '').trim();
      const detailHtml = detailText
        ? `<details class="auth-details"><summary>错误详情</summary><div class="auth-detail-box mono muted">${escapeHtml(detailText)}</div></details>`
        : '';

      const httpsFieldsHtml = `
        <label class="field-label">
          <span>用户名</span>
          <input id="amUser" class="field-input mono" value="${escapeHtml(userDraft)}" placeholder="账号或邮箱（可选）" autocomplete="username" />
        </label>
        <label class="field-label">
          <span>密码 / Token</span>
          <input id="amSecret" type="password" class="field-input mono" placeholder="输入密码或 PAT" autocomplete="current-password" />
        </label>
        <div class="auth-save-row">
          <label class="chk-row">
            <input type="checkbox" id="amSaveChk" ${saveChecked ? 'checked' : ''} ${busy ? 'disabled' : ''} />
            <span>记住凭据</span>
          </label>
          <select id="amScopeSel" class="select" ${saveChecked && !busy ? '' : 'disabled'}>
            <option value="repo" ${saveScope === 'repo' ? 'selected' : ''}>仅 ${escapeHtml(challenge.remote)}</option>
            ${challenge.host ? `<option value="host" ${saveScope === 'host' ? 'selected' : ''}>${escapeHtml(challenge.host)}</option>` : ''}
          </select>
        </div>
        ${!challenge.is_https && challenge.effective_is_https ? `
          <div class="auth-switch-bar">
            <span class="muted">当前正按 PAT (HTTPS) 推拉</span>
            <button id="amBackSSH" class="btn btn-xs" ${busy ? 'disabled' : ''}>改回 SSH</button>
          </div>
        ` : ''}
      `;

      const altPATBarHtml = isSSHPass && challenge.alt_pat_available ? `
        <div class="auth-switch-bar">
          <span class="muted">检测到 <strong style="color:var(--fg)">${escapeHtml(challenge.alt_pat_provider_name || challenge.host || 'PAT')}</strong> 可用</span>
          <div class="row-btn-group">
            <button id="amUsePAT" class="btn btn-xs" title="不修改 .git/config，仅 igit 走 HTTPS + PAT" ${busy ? 'disabled' : ''}>改用 PAT</button>
            ${challenge.alt_https_url ? `<button id="amSwitchHTTPS" class="btn btn-xs" title="将此远端 URL 改为 ${escapeHtml(challenge.alt_https_url)}" ${busy ? 'disabled' : ''}>切为 HTTPS</button>` : ''}
          </div>
        </div>
      ` : '';

      const sshFieldsHtml = `
        <label class="field-label">
          <span>私钥口令</span>
          <input id="amSecret" type="password" class="field-input mono" placeholder="输入 SSH 口令" autocomplete="off" />
        </label>
        <div class="auth-save-row">
          <span class="muted" style="font-size:12px">记住方式</span>
          <select id="amSSHPersist" class="select" ${busy ? 'disabled' : ''}>
            <option value="session" ${sshPersist === 'session' ? 'selected' : ''}>本次会话</option>
            <option value="vault" ${sshPersist === 'vault' ? 'selected' : ''}>存入保险库</option>
            <option value="once" ${sshPersist === 'once' ? 'selected' : ''}>仅本次</option>
          </select>
        </div>
        ${challenge.ssh_agent_available && challenge.ssh_key_path ? `
          <label class="chk-row">
            <input type="checkbox" id="amAgentChk" ${addToAgent ? 'checked' : ''} ${busy ? 'disabled' : ''} />
            <span>同步加载到 ssh-agent</span>
          </label>
        ` : ''}
        ${altPATBarHtml}
      `;

      openModal(`
        <div class="modal-head">
          <span>${escapeHtml(title)}</span>
          <button id="amClose" class="mini-btn" ${busy ? 'disabled' : ''}>✕</button>
        </div>
        <div class="modal-body field-stack">
          ${subLine ? `<div class="mono muted truncate" style="font-size:12px" title="${escapeHtml(subTitle)}">${escapeHtml(subLine)}</div>` : ''}
          ${committedHtml}
          ${completedHtml}
          ${noticeHtml}
          ${isSSHPass ? sshFieldsHtml : httpsFieldsHtml}
          ${detailHtml}
        </div>
        <div class="modal-foot">
          <button id="amCancel" class="btn" ${busy ? 'disabled' : ''}>取消</button>
          <button id="amSubmit" class="btn btn-primary" ${busy ? 'disabled' : ''}>${busy ? '验证中...' : escapeHtml(opSubmitLabel(challenge.operation))}</button>
        </div>
      `, {
        onClose: () => finish({ ok: false, cancelled: true, challenge }),
      });

      document.getElementById('amClose').onclick = cancel;
      document.getElementById('amCancel').onclick = cancel;

      const userInp = document.getElementById('amUser');
      const secretInp = document.getElementById('amSecret');
      const saveChk = document.getElementById('amSaveChk');
      const scopeSel = document.getElementById('amScopeSel');
      const persistSel = document.getElementById('amSSHPersist');
      const agentChk = document.getElementById('amAgentChk');
      const submitBtn = document.getElementById('amSubmit');

      if (userInp) {
        userInp.oninput = () => { userDraft = userInp.value; };
      }
      if (saveChk && scopeSel) {
        saveChk.onchange = () => {
          saveChecked = saveChk.checked;
          scopeSel.disabled = !saveChecked;
        };
        scopeSel.onchange = () => { saveScope = scopeSel.value; };
      }
      if (persistSel) {
        persistSel.onchange = () => { sshPersist = persistSel.value; };
      }
      if (agentChk) {
        agentChk.onchange = () => { addToAgent = agentChk.checked; };
      }

      // 方式A：不改仓库 URL，本次及后续在 igit 中对该远端改用 PAT
      const usePatBtn = document.getElementById('amUsePAT');
      if (usePatBtn) {
        usePatBtn.onclick = () => runAction({
          remote: challenge.remote,
          auth_mode: 'pat',
          save_auth_mode: 'remote',
        }, { switchedToPAT: true });
      }

      // 方式B：直接将远端 URL 切为 HTTPS 后继续操作
      const swHttpsBtn = document.getElementById('amSwitchHTTPS');
      if (swHttpsBtn) {
        swHttpsBtn.onclick = async () => {
          if (busy) return;
          busy = true;
          render();
          try {
            await api.remoteSwitchProtocol(challenge.repo_id, challenge.remote, 'https');
            busy = false;
            await runAction({ remote: challenge.remote }, { switchedToPAT: true });
          } catch (err) {
            busy = false;
            inlineError = err.message || '切换协议失败';
            render();
          }
        };
      }

      const backSshBtn = document.getElementById('amBackSSH');
      if (backSshBtn) {
        backSshBtn.onclick = () => runAction({
          remote: challenge.remote,
          auth_mode: 'auto',
          save_auth_mode: 'remote',
        });
      }

      const submit = async () => {
        if (busy) return;
        const secret = secretInp.value;
        const user = userInp ? userInp.value.trim() : '';
        if (!secret) {
          showToast(isSSHPass ? '请输入 SSH 口令' : '请输入密码或 Token');
          secretInp.focus();
          return;
        }

        // 选择存入保险库且保险库未解锁时，先完成解锁，保证验证通过后能直接落盘
        if (isSSHPass && sshPersist === 'vault' && !challenge.vault_unlocked) {
          const code = challenge.vault_initialized ? 'vault_locked' : 'vault_uninitialized';
          const unlocked = await openVaultUnlockModal({ code, resume: true });
          if (!unlocked.ok) {
            render();
            return;
          }
          challenge = { ...challenge, vault_initialized: true, vault_unlocked: true };
        }

        const authOverride = isSSHPass
          ? {
              remote: challenge.remote,
              ssh_passphrase: secret,
              ssh_key_path: challenge.ssh_key_path || '',
              ssh_persist: sshPersist,
              add_to_ssh_agent: !!(challenge.ssh_agent_available && challenge.ssh_key_path && addToAgent),
            }
          : {
              remote: challenge.remote,
              user,
              token: secret,
              save_scope: saveChecked ? saveScope : '',
              save_user: saveChecked && !!user,
            };

        const saved = isSSHPass ? sshPersist !== 'once' : saveChecked;
        await runAction(authOverride, { saved });
      };

      submitBtn.onclick = submit;
      if (userInp) {
        userInp.onkeydown = (e) => {
          if (e.key === 'Enter') {
            e.preventDefault();
            if (!secretInp.value) secretInp.focus();
            else submit();
          }
        };
      }
      secretInp.onkeydown = (e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          submit();
        }
      };

      if (!busy) {
        if (!isSSHPass && userInp && !userInp.value.trim()) {
          userInp.focus();
        } else {
          secretInp.focus();
        }
      }
    };

    render();
  });
}

/**
 * 执行一次远端 Git 操作；若保险库锁定则先解锁重试，若后端返回 auth_required 则弹出凭据输入框并执行重试。
 */
export async function runWithGitAuth(initialFn, retryFn) {
  try {
    const result = await initialFn();
    return { ok: true, result };
  } catch (err) {
    if (isVaultRequiredError(err)) {
      const unlocked = await openVaultUnlockModal({ code: err.code, message: err.message, resume: true });
      if (!unlocked.ok) return { ok: false, cancelled: true };
      return await runWithGitAuth(initialFn, retryFn);
    }
    if (!isAuthRequiredError(err)) {
      throw err;
    }
    return await openAuthChallengeModal(err.data.auth_challenge, retryFn);
  }
}
