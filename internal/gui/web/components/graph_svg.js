const LANE_COLORS = [
  '#3b82f6', // blue
  '#10b981', // emerald
  '#8b5cf6', // violet
  '#f59e0b', // amber
  '#ef4444', // red
  '#06b6d4', // cyan
  '#ec4899', // pink
  '#14b8a6', // teal
];

export const GRAPH_ROW_H = 30;
const COL_W = 14;
const PAD_X = 11;
const NODE_R = 3.8;

function colX(c) {
  return PAD_X + c * COL_W;
}

function colorAt(idx) {
  return LANE_COLORS[idx % LANE_COLORS.length];
}

/**
 * 根据 --topo-order 有序提交数组计算逐行 SVG 泳道拓扑布局。
 * 保证相邻行的底部出口坐标与下一行顶部入口坐标完全重合。
 */
export function computeGraphLayout(commits) {
  let lanes = []; // Array<{ sha: string, color: number } | null>
  let nextColor = 0;
  let maxCols = 1;
  const rows = [];

  for (let i = 0; i < commits.length; i++) {
    const c = commits[i];
    const parents = c.parents || [];

    // 1. 查找所有指向当前提交的入槽
    const matchCols = [];
    for (let k = 0; k < lanes.length; k++) {
      if (lanes[k] && lanes[k].sha === c.sha) {
        matchCols.push(k);
      }
    }

    let col = -1;
    let nodeColor = 0;
    if (matchCols.length > 0) {
      col = matchCols[0];
      nodeColor = lanes[col].color;
    } else {
      // 新分支头或孤立提交：找首个空槽，否则追加
      col = lanes.indexOf(null);
      if (col < 0) {
        col = lanes.length;
        lanes.push(null);
      }
      nodeColor = nextColor++;
    }

    const inEdges = [];
    const passEdges = [];
    const outEdges = [];

    // 入槽连线（y=0 -> midY）
    for (const k of matchCols) {
      inEdges.push({ fromCol: k, toCol: col, color: lanes[k].color });
    }

    // 构造下一状态 outLanes：保留非当前提交的穿透泳道
    const outLanes = lanes.slice();
    for (const k of matchCols) {
      outLanes[k] = null;
    }
    for (let k = 0; k < lanes.length; k++) {
      if (lanes[k] && lanes[k].sha !== c.sha) {
        passEdges.push({ col: k, color: lanes[k].color });
      }
    }

    // 处理父节点连线（midY -> y=H）
    if (parents.length > 0) {
      const p0 = parents[0];
      const existingP0 = outLanes.findIndex(l => l && l.sha === p0);
      if (existingP0 >= 0) {
        outEdges.push({ fromCol: col, toCol: existingP0, color: nodeColor });
      } else {
        outLanes[col] = { sha: p0, color: nodeColor };
        outEdges.push({ fromCol: col, toCol: col, color: nodeColor });
      }

      for (let m = 1; m < parents.length; m++) {
        const pm = parents[m];
        const existingPm = outLanes.findIndex(l => l && l.sha === pm);
        if (existingPm >= 0) {
          outEdges.push({ fromCol: col, toCol: existingPm, color: outLanes[existingPm].color });
        } else {
          let target = outLanes.indexOf(null);
          if (target < 0) {
            target = outLanes.length;
            outLanes.push(null);
          }
          const cIdx = nextColor++;
          outLanes[target] = { sha: pm, color: cIdx };
          outEdges.push({ fromCol: col, toCol: target, color: cIdx });
        }
      }
    }

    const rowCols = Math.max(lanes.length, outLanes.length, col + 1);
    if (rowCols > maxCols) maxCols = rowCols;

    // 裁剪右侧空槽
    while (outLanes.length > 0 && outLanes[outLanes.length - 1] === null) {
      outLanes.pop();
    }

    rows.push({
      col,
      color: nodeColor,
      isMerge: parents.length > 1,
      inEdges,
      passEdges,
      outEdges,
    });
    lanes = outLanes;
  }

  // 上限限制防止极端多分支把列表撑出屏幕，仍保留水平清晰度
  const clampedCols = Math.min(Math.max(maxCols, 1), 16);
  const svgWidth = PAD_X * 2 + (clampedCols - 1) * COL_W;
  return { rows, svgWidth, maxCols: clampedCols };
}

/**
 * 渲染单行提交的 inline SVG 泳道与节点。
 */
export function renderGraphRowSvg(row, svgWidth) {
  const h = GRAPH_ROW_H;
  const midY = h / 2;
  const parts = [`<svg class="graph-svg" width="${svgWidth}" height="${h}" viewBox="0 0 ${svgWidth} ${h}">`];

  // 1. 穿透直线
  for (const p of row.passEdges) {
    const x = colX(p.col);
    parts.push(`<line x1="${x}" y1="0" x2="${x}" y2="${h}" stroke="${colorAt(p.color)}" stroke-width="1.8" stroke-linecap="round" />`);
  }

  // 2. 顶部入边（从上行底部汇入当前节点）
  for (const e of row.inEdges) {
    const x1 = colX(e.fromCol);
    const x2 = colX(e.toCol);
    const stroke = colorAt(e.color);
    if (x1 === x2) {
      parts.push(`<line x1="${x1}" y1="0" x2="${x2}" y2="${midY}" stroke="${stroke}" stroke-width="1.8" />`);
    } else {
      parts.push(`<path d="M ${x1} 0 C ${x1} ${midY * 0.65}, ${x2} ${midY * 0.35}, ${x2} ${midY}" fill="none" stroke="${stroke}" stroke-width="1.8" />`);
    }
  }

  // 3. 底部出边（从当前节点分叉或连向父节点）
  for (const e of row.outEdges) {
    const x1 = colX(e.fromCol);
    const x2 = colX(e.toCol);
    const stroke = colorAt(e.color);
    if (x1 === x2) {
      parts.push(`<line x1="${x1}" y1="${midY}" x2="${x2}" y2="${h}" stroke="${stroke}" stroke-width="1.8" />`);
    } else {
      parts.push(`<path d="M ${x1} ${midY} C ${x1} ${midY + midY * 0.65}, ${x2} ${midY + midY * 0.35}, ${x2} ${h}" fill="none" stroke="${stroke}" stroke-width="1.8" />`);
    }
  }

  // 4. 当前提交节点圆点（合并节点采用双环样式突出）
  const cx = colX(row.col);
  const fill = colorAt(row.color);
  if (row.isMerge) {
    parts.push(`<circle cx="${cx}" cy="${midY}" r="${NODE_R + 0.6}" fill="var(--card)" stroke="${fill}" stroke-width="2" />`);
  } else {
    parts.push(`<circle cx="${cx}" cy="${midY}" r="${NODE_R}" fill="${fill}" stroke="var(--card)" stroke-width="1.4" />`);
  }

  parts.push('</svg>');
  return parts.join('');
}
