import { escapeHtml } from './ui.js';

const DIFF_MODE_KEY = 'igit_diff_mode';

export function getDiffMode() {
  const v = localStorage.getItem(DIFF_MODE_KEY);
  return v === 'split' ? 'split' : 'unified';
}

export function setDiffMode(mode) {
  const next = mode === 'split' ? 'split' : 'unified';
  localStorage.setItem(DIFF_MODE_KEY, next);
  return next;
}

/**
 * 解析标准 Unified Diff 为结构化 Hunk 列表。
 */
export function parseUnifiedDiff(raw) {
  if (!raw) return [];
  const lines = String(raw).replace(/\r\n/g, '\n').split('\n');
  // 去掉末尾纯空尾行
  if (lines.length && lines[lines.length - 1] === '') lines.pop();

  const hunks = [];
  let curHunk = null;
  let oldNo = 0;
  let newNo = 0;

  for (const line of lines) {
    if (line.startsWith('@@')) {
      const m = line.match(/^@@\s+-(\d+)(?:,\d+)?\s+\+(\d+)(?:,\d+)?\s+@@(.*)$/);
      oldNo = m ? parseInt(m[1], 10) : 1;
      newNo = m ? parseInt(m[2], 10) : 1;
      curHunk = { header: line, rows: [] };
      hunks.push(curHunk);
      continue;
    }
    if (
      line.startsWith('diff --git ') ||
      line.startsWith('index ') ||
      line.startsWith('--- ') ||
      line.startsWith('+++ ') ||
      line.startsWith('new file mode') ||
      line.startsWith('deleted file mode') ||
      line.startsWith('old mode') ||
      line.startsWith('new mode') ||
      line.startsWith('similarity index') ||
      line.startsWith('rename from ') ||
      line.startsWith('rename to ') ||
      line.startsWith('Binary files ')
    ) {
      continue;
    }
    if (!curHunk) {
      curHunk = { header: '', rows: [] };
      hunks.push(curHunk);
    }
    if (line.startsWith('+')) {
      curHunk.rows.push({ kind: 'add', oldNo: null, newNo: newNo++, text: line.slice(1) });
    } else if (line.startsWith('-')) {
      curHunk.rows.push({ kind: 'del', oldNo: oldNo++, newNo: null, text: line.slice(1) });
    } else if (line.startsWith('\\ No newline')) {
      curHunk.rows.push({ kind: 'meta', oldNo: null, newNo: null, text: line });
    } else {
      const text = line.startsWith(' ') ? line.slice(1) : line;
      curHunk.rows.push({ kind: 'ctx', oldNo: oldNo++, newNo: newNo++, text });
    }
  }
  return hunks;
}

/**
 * 计算一对 del/add 行的公共前后缀，生成行内差异高亮 HTML。
 */
function highlightInlinePair(delText, addText) {
  const a = String(delText ?? '');
  const b = String(addText ?? '');
  if (!a || !b || a === b || a.length > 600 || b.length > 600) {
    return [escapeHtml(a || ' '), escapeHtml(b || ' ')];
  }
  let p = 0;
  const minLen = Math.min(a.length, b.length);
  while (p < minLen && a.charCodeAt(p) === b.charCodeAt(p)) p++;

  let s = 0;
  while (s < minLen - p && a.charCodeAt(a.length - 1 - s) === b.charCodeAt(b.length - 1 - s)) s++;

  // 相似度过低时不做零碎高亮，保持整行清晰
  if (p + s < 2) {
    return [escapeHtml(a), escapeHtml(b)];
  }
  const aMid = a.slice(p, a.length - s);
  const bMid = b.slice(p, b.length - s);
  const aHtml =
    escapeHtml(a.slice(0, p)) +
    (aMid ? `<span class="diff-hl-del">${escapeHtml(aMid)}</span>` : '') +
    escapeHtml(a.slice(a.length - s));
  const bHtml =
    escapeHtml(b.slice(0, p)) +
    (bMid ? `<span class="diff-hl-add">${escapeHtml(bMid)}</span>` : '') +
    escapeHtml(b.slice(b.length - s));
  return [aHtml || ' ', bHtml || ' '];
}

function conflictMarkerClass(text) {
  if (text.startsWith('<<<<<<<') || text.startsWith('=======') || text.startsWith('>>>>>>>')) {
    return ' diff-conflict-marker';
  }
  return '';
}

/**
 * 将 hunk 内的连续 del + add 块配对，供行内高亮与分栏对齐使用。
 */
function pairHunkRows(rows) {
  const out = [];
  let i = 0;
  while (i < rows.length) {
    if (rows[i].kind !== 'del') {
      out.push({ type: 'single', row: rows[i] });
      i++;
      continue;
    }
    const dels = [];
    while (i < rows.length && rows[i].kind === 'del') {
      dels.push(rows[i]);
      i++;
    }
    const adds = [];
    while (i < rows.length && rows[i].kind === 'add') {
      adds.push(rows[i]);
      i++;
    }
    out.push({ type: 'change', dels, adds });
  }
  return out;
}

function renderUnifiedTable(hunks, isConflict) {
  const parts = ['<table class="diff-table diff-unified"><colgroup><col class="diff-col-ln"><col class="diff-col-ln"><col></colgroup><tbody>'];
  for (const h of hunks) {
    if (h.header) {
      parts.push(`<tr class="diff-hunk-row"><td class="diff-ln"></td><td class="diff-ln"></td><td class="diff-code">${escapeHtml(h.header)}</td></tr>`);
    }
    const blocks = pairHunkRows(h.rows);
    for (const blk of blocks) {
      if (blk.type === 'single') {
        const r = blk.row;
        const sign = r.kind === 'add' ? '+' : r.kind === 'meta' ? '' : ' ';
        const cls = r.kind === 'add' ? 'diff-row-add' : r.kind === 'meta' ? 'diff-row-meta' : '';
        const cCls = isConflict ? conflictMarkerClass(r.text) : '';
        parts.push(`<tr class="${cls}${cCls}"><td class="diff-ln">${r.oldNo ?? ''}</td><td class="diff-ln">${r.newNo ?? ''}</td><td class="diff-code"><span class="diff-sign">${sign}</span>${escapeHtml(r.text || ' ')}</td></tr>`);
      } else {
        const pairCount = Math.min(blk.dels.length, blk.adds.length);
        const delHtmls = blk.dels.map(r => escapeHtml(r.text || ' '));
        const addHtmls = blk.adds.map(r => escapeHtml(r.text || ' '));
        for (let k = 0; k < pairCount; k++) {
          const [dh, ah] = highlightInlinePair(blk.dels[k].text, blk.adds[k].text);
          delHtmls[k] = dh;
          addHtmls[k] = ah;
        }
        blk.dels.forEach((r, idx) => {
          const cCls = isConflict ? conflictMarkerClass(r.text) : '';
          parts.push(`<tr class="diff-row-del${cCls}"><td class="diff-ln">${r.oldNo ?? ''}</td><td class="diff-ln"></td><td class="diff-code"><span class="diff-sign">-</span>${delHtmls[idx]}</td></tr>`);
        });
        blk.adds.forEach((r, idx) => {
          const cCls = isConflict ? conflictMarkerClass(r.text) : '';
          parts.push(`<tr class="diff-row-add${cCls}"><td class="diff-ln"></td><td class="diff-ln">${r.newNo ?? ''}</td><td class="diff-code"><span class="diff-sign">+</span>${addHtmls[idx]}</td></tr>`);
        });
      }
    }
  }
  parts.push('</tbody></table>');
  return parts.join('');
}

function renderSplitTable(hunks, isConflict) {
  const parts = ['<table class="diff-table diff-split"><colgroup><col class="diff-col-ln"><col class="diff-col-code"><col class="diff-col-ln"><col class="diff-col-code"></colgroup><tbody>'];
  for (const h of hunks) {
    if (h.header) {
      parts.push(`<tr class="diff-hunk-row"><td class="diff-ln"></td><td class="diff-code" colspan="3">${escapeHtml(h.header)}</td></tr>`);
    }
    const blocks = pairHunkRows(h.rows);
    for (const blk of blocks) {
      if (blk.type === 'single') {
        const r = blk.row;
        const cCls = isConflict ? conflictMarkerClass(r.text) : '';
        if (r.kind === 'add') {
          parts.push(`<tr class="${cCls}"><td class="diff-ln diff-empty"></td><td class="diff-code diff-empty"></td><td class="diff-ln diff-row-add">${r.newNo ?? ''}</td><td class="diff-code diff-row-add">${escapeHtml(r.text || ' ')}</td></tr>`);
        } else if (r.kind === 'meta') {
          parts.push(`<tr class="diff-row-meta"><td class="diff-ln"></td><td class="diff-code" colspan="3">${escapeHtml(r.text)}</td></tr>`);
        } else {
          const html = escapeHtml(r.text || ' ');
          parts.push(`<tr class="${cCls}"><td class="diff-ln">${r.oldNo ?? ''}</td><td class="diff-code">${html}</td><td class="diff-ln">${r.newNo ?? ''}</td><td class="diff-code">${html}</td></tr>`);
        }
      } else {
        const maxLen = Math.max(blk.dels.length, blk.adds.length);
        for (let k = 0; k < maxLen; k++) {
          const d = blk.dels[k];
          const a = blk.adds[k];
          let dHtml = d ? escapeHtml(d.text || ' ') : '';
          let aHtml = a ? escapeHtml(a.text || ' ') : '';
          if (d && a) {
            [dHtml, aHtml] = highlightInlinePair(d.text, a.text);
          }
          parts.push(`<tr>` +
            `<td class="diff-ln ${d ? 'diff-row-del' : 'diff-empty'}">${d ? (d.oldNo ?? '') : ''}</td>` +
            `<td class="diff-code ${d ? 'diff-row-del' : 'diff-empty'}">${dHtml}</td>` +
            `<td class="diff-ln ${a ? 'diff-row-add' : 'diff-empty'}">${a ? (a.newNo ?? '') : ''}</td>` +
            `<td class="diff-code ${a ? 'diff-row-add' : 'diff-empty'}">${aHtml}</td>` +
            `</tr>`);
        }
      }
    }
  }
  parts.push('</tbody></table>');
  return parts.join('');
}

/**
 * 渲染完整 Diff 内容区（支持单栏 / 分栏、行号、行内高亮、二进制与截断提示）。
 */
export function renderRichDiffHtml(raw, opts = {}) {
  const { mode = getDiffMode(), isBinary = false, truncated = false, isConflict = false } = opts;
  if (isBinary) {
    return '<div class="code-view muted">二进制文件，不展示文本差异</div>';
  }
  if (!raw || !String(raw).trim()) {
    return '<div class="code-view muted">无文本差异内容</div>';
  }
  const hunks = parseUnifiedDiff(raw);
  if (!hunks.length) {
    return `<pre class="code-view">${escapeHtml(raw)}</pre>`;
  }
  const tableHtml = mode === 'split' ? renderSplitTable(hunks, isConflict) : renderUnifiedTable(hunks, isConflict);
  return `
    <div class="diff-scroll">
      ${tableHtml}
      ${truncated ? '<div class="diff-trunc-note muted">差异内容超过 512KB，已截断显示</div>' : ''}
    </div>
  `;
}

/**
 * 渲染单栏/分栏模式切换控件 HTML，并由调用方绑定 [data-diff-mode]。
 */
export function renderDiffModeToggleHtml(mode = getDiffMode()) {
  return `
    <div class="view-switch diff-mode-switch">
      <button class="vs-btn ${mode === 'unified' ? 'active' : ''}" data-diff-mode="unified" title="单栏 Diff">单栏</button>
      <button class="vs-btn ${mode === 'split' ? 'active' : ''}" data-diff-mode="split" title="左右对照 Diff">分栏</button>
    </div>
  `;
}
