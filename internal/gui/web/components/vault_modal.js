import { api } from '../api.js';
import { escapeHtml, openModal, closeModal, showToast } from './ui.js';

export function isVaultRequiredError(err) {
  return !!(err && (err.code === 'vault_locked' || err.code === 'vault_uninitialized'));
}

export function formatVaultStatusText(st) {
  if (!st || !st.initialized) return '未初始化';
  if (!st.protected) return '免密模式';
  if (st.unlocked) {
    if (st.auto_lock_minutes > 0 && st.remaining_seconds > 0) {
      const m = Math.floor(st.remaining_seconds / 60);
      const s = st.remaining_seconds % 60;
      return `已解锁 · ${m > 0 ? `${m}分${s}秒` : `${s}秒`}后锁定`;
    }
    return '已解锁';
  }
  return `已锁定 · 超时 ${st.auto_lock_minutes} 分钟`;
}

/**
 * 弹出保险库初始化或解锁弹窗；成功 resolve({ ok: true, status })，取消 resolve({ ok: false, cancelled: true })。
 */
export function openVaultUnlockModal(opts = {}) {
  const mode = opts.code === 'vault_uninitialized' ? 'init' : 'unlock';
  const resume = !!opts.resume;

  return new Promise((resolve) => {
    let settled = false;
    let initProtected = true;
    let inlineErr = '';
    let busy = false;

    const finish = (outcome) => {
      if (settled) return;
      settled = true;
      resolve(outcome);
    };

    const cancel = () => {
      if (busy) return;
      closeModal({ silent: true });
      finish({ ok: false, cancelled: true });
    };

    const render = () => {
      if (mode === 'init') {
        openModal(`
          <div class="modal-head">
            <span>初始化密钥保险库</span>
            <button id="vmClose" class="mini-btn" ${busy ? 'disabled' : ''}>✕</button>
          </div>
          <div class="modal-body field-stack">
            ${inlineErr ? `<div class="warn-box">${escapeHtml(inlineErr)}</div>` : ''}
            <label class="chk-row">
              <input type="checkbox" id="vmProtectChk" ${initProtected ? 'checked' : ''} ${busy ? 'disabled' : ''} />
              <span>启用主密码保护</span>
            </label>
            ${initProtected ? `
              <label class="field-label">
                <span>主密码</span>
                <input id="vmPw1" type="password" class="field-input mono" placeholder="至少 4 位" autocomplete="new-password" />
              </label>
              <label class="field-label">
                <span>确认主密码</span>
                <input id="vmPw2" type="password" class="field-input mono" autocomplete="new-password" />
              </label>
              <label class="field-label">
                <span>自动锁定（分钟，0 为不超时）</span>
                <input id="vmTTL" type="number" min="0" max="1440" class="field-input mono" value="15" />
              </label>
            ` : `
              <div class="muted" style="font-size:12px">关闭主密码后将使用本机密钥自动解锁。</div>
            `}
          </div>
          <div class="modal-foot">
            <button id="vmCancel" class="btn" ${busy ? 'disabled' : ''}>取消</button>
            <button id="vmSubmit" class="btn btn-primary" ${busy ? 'disabled' : ''}>${busy ? '初始化中...' : '确定'}</button>
          </div>
        `, { onClose: () => finish({ ok: false, cancelled: true }) });

        document.getElementById('vmClose').onclick = cancel;
        document.getElementById('vmCancel').onclick = cancel;
        document.getElementById('vmProtectChk').onchange = (e) => {
          initProtected = e.target.checked;
          inlineErr = '';
          render();
        };

        const submit = async () => {
          if (busy) return;
          let pw = '';
          let ttl = 15;
          if (initProtected) {
            const pw1 = document.getElementById('vmPw1').value;
            const pw2 = document.getElementById('vmPw2').value;
            ttl = parseInt(document.getElementById('vmTTL').value, 10);
            if (Number.isNaN(ttl) || ttl < 0) ttl = 15;
            if (pw1.length < 4) {
              inlineErr = '主密码至少 4 位';
              render();
              return;
            }
            if (pw1 !== pw2) {
              inlineErr = '两次输入的密码不一致';
              render();
              return;
            }
            pw = pw1;
          }
          busy = true;
          inlineErr = '';
          render();
          try {
            const st = await api.vaultInit({ protected: initProtected, password: pw, auto_lock_minutes: ttl });
            busy = false;
            // 必须静默关闭再 resolve，否则 closeModal 触发 onClose 会先以 cancelled 结束 Promise
            closeModal({ silent: true });
            showToast(initProtected ? '已解锁' : '已初始化');
            finish({ ok: true, status: st });
          } catch (err) {
            busy = false;
            inlineErr = err.message || '初始化失败';
            render();
          }
        };

        document.getElementById('vmSubmit').onclick = submit;
        const pw1El = document.getElementById('vmPw1');
        const pw2El = document.getElementById('vmPw2');
        if (pw1El) {
          pw1El.focus();
          pw1El.onkeydown = (e) => { if (e.key === 'Enter' && pw2El) pw2El.focus(); };
        }
        if (pw2El) {
          pw2El.onkeydown = (e) => { if (e.key === 'Enter') submit(); };
        }
        return;
      }

      // unlock mode
      openModal(`
        <div class="modal-head">
          <span>解锁密钥保险库</span>
          <button id="vmClose" class="mini-btn" ${busy ? 'disabled' : ''}>✕</button>
        </div>
        <div class="modal-body field-stack">
          ${inlineErr ? `<div class="warn-box">${escapeHtml(inlineErr)}</div>` : ''}
          <label class="field-label">
            <span>主密码</span>
            <input id="vmPw" type="password" class="field-input mono" placeholder="输入主密码" autocomplete="current-password" />
          </label>
        </div>
        <div class="modal-foot">
          <button id="vmCancel" class="btn" ${busy ? 'disabled' : ''}>取消</button>
          <button id="vmSubmit" class="btn btn-primary" ${busy ? 'disabled' : ''}>${busy ? '验证中...' : (resume ? '解锁并继续' : '解锁')}</button>
        </div>
      `, { onClose: () => finish({ ok: false, cancelled: true }) });

      document.getElementById('vmClose').onclick = cancel;
      document.getElementById('vmCancel').onclick = cancel;
      const pwEl = document.getElementById('vmPw');
      const submit = async () => {
        if (busy) return;
        const pw = pwEl.value;
        if (!pw) {
          inlineErr = '请输入主密码';
          render();
          return;
        }
        busy = true;
        inlineErr = '';
        render();
        try {
          const st = await api.vaultUnlock(pw);
          busy = false;
          // 必须静默关闭再 resolve，否则 closeModal 触发 onClose 会先以 cancelled 结束 Promise，导致原操作无法继续
          closeModal({ silent: true });
          showToast('已解锁');
          finish({ ok: true, status: st });
        } catch (err) {
          busy = false;
          inlineErr = err.message || '主密码不正确';
          render();
        }
      };
      document.getElementById('vmSubmit').onclick = submit;
      pwEl.focus();
      pwEl.onkeydown = (e) => { if (e.key === 'Enter') submit(); };
    };

    render();
  });
}

/**
 * 执行依赖受保护密钥的操作；若保险库未初始化或已锁定，原位弹出解锁弹窗并在解锁后自动重试。
 */
export async function runWithVault(fn) {
  try {
    return { ok: true, result: await fn() };
  } catch (err) {
    if (!isVaultRequiredError(err)) throw err;
    const outcome = await openVaultUnlockModal({ code: err.code, message: err.message, resume: true });
    if (!outcome.ok) return { ok: false, cancelled: true };
    return { ok: true, result: await fn() };
  }
}
