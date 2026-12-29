import { escapeHtml } from './ui.js';

const MAX_HIGHLIGHT_CHARS = 150000;
const MAX_HIGHLIGHT_LINES = 4000;

const LANG_ALIASES = {
  golang: 'go',
  js: 'javascript',
  mjs: 'javascript',
  cjs: 'javascript',
  jsx: 'javascript',
  ts: 'typescript',
  tsx: 'typescript',
  mts: 'typescript',
  py: 'python',
  rs: 'rust',
  'c++': 'cpp',
  cc: 'cpp',
  cxx: 'cpp',
  hpp: 'cpp',
  h: 'c',
  cs: 'csharp',
  'c#': 'csharp',
  kt: 'kotlin',
  rb: 'ruby',
  sh: 'shell',
  bash: 'shell',
  zsh: 'shell',
  fish: 'shell',
  ps: 'powershell',
  ps1: 'powershell',
  bat: 'batch',
  cmd: 'batch',
  htm: 'html',
  xhtml: 'html',
  vue: 'html',
  svelte: 'html',
  svg: 'xml',
  qml: 'xml',
  scss: 'css',
  sass: 'css',
  less: 'css',
  yml: 'yaml',
  conf: 'ini',
  cfg: 'ini',
  properties: 'ini',
  jsonc: 'json',
  patch: 'diff',
  md: 'markdown',
  txt: 'text',
  plaintext: 'text',
};

const KEYWORDS = {
  go: 'break case chan const continue default defer else fallthrough for func go goto if import interface map package range return select struct switch type var',
  javascript: 'async await break case catch class const continue debugger default delete do else export extends finally for from function if import in instanceof let new of return static super switch this throw try typeof var void while with yield',
  typescript: 'abstract as async await break case catch class const continue debugger declare default delete do else enum export extends finally for from function if implements import in infer instanceof interface is keyof let namespace new of override private protected public readonly return satisfies static super switch this throw try type typeof var void while with yield',
  python: 'and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield',
  rust: 'as async await break const continue crate dyn else enum extern fn for if impl in let loop match mod move mut pub ref return self Self static struct super trait type unsafe use where while',
  c: 'auto break case const continue default do else enum extern for goto if inline register restrict return sizeof static struct switch typedef union volatile while',
  cpp: 'alignas alignof auto break case catch class concept const consteval constexpr constinit continue co_await co_return co_yield decltype default delete do dynamic_cast else enum explicit export extern for friend goto if inline mutable namespace new noexcept operator private protected public register reinterpret_cast requires return sizeof static static_assert static_cast struct switch template this throw try typedef typeid typename union using virtual volatile while',
  java: 'abstract assert break case catch class const continue default do else enum extends final finally for if implements import instanceof interface native new package private protected public record return sealed static strictfp super switch synchronized this throw throws transient try var volatile while yields',
  kotlin: 'abstract actual annotation as break by catch class companion const constructor continue crossinline data do else enum expect external final finally for fun get if import in infix init inline inner interface internal is lateinit noinline object open operator out override package private protected public reified return sealed set super suspend tailrec this throw try typealias val var vararg when where while',
  csharp: 'abstract as base break case catch checked class const continue default delegate do else enum event explicit extern finally fixed for foreach goto if implicit in interface internal is lock namespace new operator out override params private protected public readonly record ref return sealed sizeof stackalloc static struct switch this throw try typeof unchecked unsafe using var virtual volatile while async await',
  ruby: 'alias and begin break case class def defined? do else elsif end ensure for if in module next not or redo rescue retry return self super then undef unless until when while yield',
  php: 'abstract and array as break callable case catch class clone const continue declare default do echo else elseif empty enddeclare endfor endforeach endif endswitch endwhile enum eval exit extends final finally fn for foreach function global goto if implements include include_once instanceof interface isset list match namespace new or print private protected public readonly require require_once return static switch throw trait try unset use var while xor yield',
  swift: 'actor associatedtype async await break case catch class continue default defer do else enum extension fallthrough fileprivate final for func guard if import in init inout internal is let open operator private protocol public repeat rethrows return self Self static struct subscript super switch throw throws try typealias var where while',
  shell: 'case do done elif else esac fi for function if in select then time until while local export readonly declare unset return exit shift trap source',
  powershell: 'begin break catch class continue data do dynamicparam else elseif end enum exit filter finally for foreach from function if in param process return switch throw trap try until using while',
  batch: 'call cd cls copy del dir echo else endlocal equ exist for geq goto gtr if in leq lss md mkdir move neq not pause popd pushd rd rem ren rmdir set setlocal shift start title type',
  sql: 'add all alter and as asc between by case cast check column constraint create cross database default delete desc distinct drop else end exists explain foreign from full group having if ilike in index inner insert into is join key left like limit not null offset on or order outer primary references right rollback select set table then to trigger truncate union unique update values view when where with',
  dockerfile: 'add arg cmd copy entrypoint env expose from healthcheck label maintainer onbuild run shell stopsignal user volume workdir as',
  makefile: 'define endef export ifdef ifeq ifndef ifneq include override private undefine unexport vpath',
  proto: 'edition enum extend extensions import map message oneof option optional package public repeated reserved returns rpc service syntax to',
  lua: 'and break do else elseif end for function goto if in local not or repeat return then until while',
  dart: 'abstract as assert async await base break case catch class const continue covariant default deferred do dynamic else enum export extends extension external factory final finally for get hide if implements import in interface is late library mixin new on operator part required rethrow return sealed set show static super switch sync this throw try typedef var void when while with yield',
  groovy: 'as assert break case catch class const continue def default do else enum extends final finally for goto if implements import in instanceof interface new package private protected public return static super switch this throw throws trait try var while',
  cmake: 'add_custom_command add_custom_target add_definitions add_executable add_library add_subdirectory cmake_minimum_required else elseif endforeach endif endfunction endmacro endwhile find_package foreach function if include list macro message option project set target_include_directories target_link_libraries while',
};

const CONSTANTS_AND_TYPES = {
  common: new Set([
    'true', 'false', 'null', 'nil', 'none', 'True', 'False', 'None', 'undefined', 'NaN', 'Infinity',
    'bool', 'byte', 'char', 'double', 'float', 'int', 'int8', 'int16', 'int32', 'int64',
    'uint', 'uint8', 'uint16', 'uint32', 'uint64', 'uintptr', 'float32', 'float64',
    'i8', 'i16', 'i32', 'i64', 'i128', 'isize', 'u8', 'u16', 'u32', 'u64', 'u128', 'usize', 'f32', 'f64',
    'string', 'str', 'rune', 'error', 'any', 'void', 'number', 'boolean', 'object', 'symbol', 'bigint', 'never', 'unknown',
    'size_t', 'ssize_t', 'String', 'Vec', 'Option', 'Result', 'Map', 'Set', 'Promise', 'Array', 'Error',
  ]),
};

const kwCache = new Map();

function getKeywordSet(lang) {
  if (kwCache.has(lang)) return kwCache.get(lang);
  const raw = KEYWORDS[lang] || '';
  const set = new Set(raw ? raw.split(' ') : []);
  kwCache.set(lang, set);
  return set;
}

export function normalizeLang(lang) {
  const key = String(lang || '').trim().toLowerCase();
  return LANG_ALIASES[key] || key || 'text';
}

function wrapTok(cls, text) {
  return `<span class="tok-${cls}">${escapeHtml(text)}</span>`;
}

function highlightMarkup(code) {
  const re = /<!--[\s\S]*?-->|<!DOCTYPE[^>]*>|<\/?[A-Za-z][\w:.-]*|\/?>|\b[A-Za-z_:][\w:.-]*(?=\s*=)|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|&[a-zA-Z#0-9]+;/g;
  let out = '';
  let last = 0;
  let inTag = false;
  let m;
  while ((m = re.exec(code)) !== null) {
    if (m.index > last) out += escapeHtml(code.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith('<!--')) {
      out += wrapTok('com', tok);
    } else if (tok.startsWith('<!')) {
      out += wrapTok('kw', tok);
    } else if (tok.startsWith('<')) {
      inTag = true;
      const prefix = tok.startsWith('</') ? '</' : '<';
      out += escapeHtml(prefix) + wrapTok('tag', tok.slice(prefix.length));
    } else if (tok === '>' || tok === '/>') {
      inTag = false;
      out += escapeHtml(tok);
    } else if (inTag && (tok.startsWith('"') || tok.startsWith("'"))) {
      out += wrapTok('str', tok);
    } else if (inTag && !tok.startsWith('&')) {
      out += wrapTok('attr', tok);
    } else if (tok.startsWith('&')) {
      out += wrapTok('num', tok);
    } else {
      out += escapeHtml(tok);
    }
    last = re.lastIndex;
  }
  if (last < code.length) out += escapeHtml(code.slice(last));
  return out;
}

function highlightJson(code) {
  const re = /"(?:\\.|[^"\\])*"(?=\s*:)|"(?:\\.|[^"\\])*"|\b(?:true|false|null)\b|-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/g;
  let out = '';
  let last = 0;
  let m;
  while ((m = re.exec(code)) !== null) {
    if (m.index > last) out += escapeHtml(code.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith('"')) {
      // 正向预查已把冒号留在匹配外，靠后续字符是否为 ':' 区分 key 与值
      const rest = code.slice(re.lastIndex);
      const isKey = /^\s*:/.test(rest);
      out += wrapTok(isKey ? 'prop' : 'str', tok);
    } else if (tok === 'true' || tok === 'false' || tok === 'null') {
      out += wrapTok('type', tok);
    } else {
      out += wrapTok('num', tok);
    }
    last = re.lastIndex;
  }
  if (last < code.length) out += escapeHtml(code.slice(last));
  return out;
}

function highlightCss(code) {
  const re = /\/\*[\s\S]*?\*\/|@[a-zA-Z-]+|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|#[0-9a-fA-F]{3,8}\b|[a-zA-Z-]+(?=\s*:)|-?\d+(?:\.\d+)?(?:px|rem|em|vh|vw|%|s|ms|deg|fr)?\b/g;
  let out = '';
  let last = 0;
  let m;
  while ((m = re.exec(code)) !== null) {
    if (m.index > last) out += escapeHtml(code.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith('/*')) out += wrapTok('com', tok);
    else if (tok.startsWith('@')) out += wrapTok('kw', tok);
    else if (tok.startsWith('"') || tok.startsWith("'")) out += wrapTok('str', tok);
    else if (tok.startsWith('#') || /^-?\d/.test(tok)) out += wrapTok('num', tok);
    else out += wrapTok('prop', tok);
    last = re.lastIndex;
  }
  if (last < code.length) out += escapeHtml(code.slice(last));
  return out;
}

function highlightConfigLines(code, lang) {
  return code.split('\n').map((line) => {
    const trimmed = line.trimStart();
    if (trimmed.startsWith('#') || (lang === 'ini' && trimmed.startsWith(';'))) {
      return wrapTok('com', line);
    }
    if ((lang === 'toml' || lang === 'ini') && /^\[.*\]\s*$/.test(trimmed)) {
      return wrapTok('tag', line);
    }
    const kv = lang === 'yaml'
      ? line.match(/^(\s*(?:-\s+)?)([A-Za-z0-9_.-]+)(\s*:\s*)(.*)$/)
      : line.match(/^(\s*)([A-Za-z0-9_.-]+)(\s*=\s*)(.*)$/);
    if (kv) {
      const [, lead, key, sep, val] = kv;
      return `${escapeHtml(lead)}${wrapTok('prop', key)}${escapeHtml(sep)}${highlightConfigValue(val)}`;
    }
    return highlightConfigValue(line);
  }).join('\n');
}

function highlightConfigValue(val) {
  const re = /#.*$|"(?:\\.|[^"\\])*"|'(?:\\.|[^'\\])*'|\b(?:true|false|yes|no|null|~)\b|-?\d+(?:\.\d+)?\b/g;
  let out = '';
  let last = 0;
  let m;
  while ((m = re.exec(val)) !== null) {
    if (m.index > last) out += escapeHtml(val.slice(last, m.index));
    const tok = m[0];
    if (tok.startsWith('#')) out += wrapTok('com', tok);
    else if (tok.startsWith('"') || tok.startsWith("'")) out += wrapTok('str', tok);
    else if (/^-?\d/.test(tok)) out += wrapTok('num', tok);
    else out += wrapTok('type', tok);
    last = re.lastIndex;
  }
  if (last < val.length) out += escapeHtml(val.slice(last));
  return out;
}

function highlightDiff(code) {
  return code.split('\n').map((line) => {
    if (line.startsWith('@@')) return wrapTok('kw', line);
    if (line.startsWith('+') && !line.startsWith('+++')) return wrapTok('str', line);
    if (line.startsWith('-') && !line.startsWith('---')) return wrapTok('tag', line);
    if (line.startsWith('diff ') || line.startsWith('index ') || line.startsWith('---') || line.startsWith('+++')) {
      return wrapTok('com', line);
    }
    return escapeHtml(line);
  }).join('\n');
}

function highlightGenericCode(code, lang) {
  const kws = getKeywordSet(lang);
  const caseInsensitive = lang === 'sql' || lang === 'batch' || lang === 'powershell' || lang === 'dockerfile' || lang === 'cmake';
  const hashComment = new Set(['python', 'shell', 'ruby', 'powershell', 'dockerfile', 'makefile', 'cmake']).has(lang);
  const slashComment = !new Set(['python', 'shell', 'ruby', 'sql', 'batch', 'powershell', 'dockerfile', 'makefile', 'cmake']).has(lang);
  const sqlComment = lang === 'sql' || lang === 'lua';

  const parts = [];
  if (lang === 'python') parts.push('"""[\\s\\S]*?"""|\'\'\'[\\s\\S]*?\'\'\'');
  if (slashComment) parts.push('\\/\\*[\\s\\S]*?\\*\\/|\\/\\/[^\\n]*');
  if (hashComment) parts.push('#[^\\n]*');
  if (sqlComment) parts.push('--[^\\n]*');
  if (lang === 'batch') parts.push('^[ \\t]*(?:REM|::)[^\\n]*');
  parts.push('`(?:\\\\.|[^`\\\\])*`|"(?:\\\\.|[^"\\\\])*"|\'(?:\\\\.|[^\'\\\\])*\'');
  if (lang === 'c' || lang === 'cpp') parts.push('^[ \\t]*#[a-zA-Z_]+');
  parts.push('@[A-Za-z_][\\w.]*');
  parts.push('\\b0[xXbBoO][0-9a-fA-F_]+\\b|\\b\\d+(?:_\\d+)*(?:\\.\\d+(?:_\\d+)*)?(?:[eE][+-]?\\d+)?\\b');
  parts.push('\\b[A-Za-z_][\\w$]*\\b');

  const re = new RegExp(parts.join('|'), 'gm');
  let out = '';
  let last = 0;
  let m;
  while ((m = re.exec(code)) !== null) {
    if (m.index > last) out += escapeHtml(code.slice(last, m.index));
    const tok = m[0];
    if (
      (slashComment && (tok.startsWith('//') || tok.startsWith('/*'))) ||
      (hashComment && tok.startsWith('#')) ||
      (sqlComment && tok.startsWith('--')) ||
      (lang === 'batch' && /^[ \t]*(?:REM|::)/i.test(tok))
    ) {
      out += wrapTok('com', tok);
    } else if (tok.startsWith('"') || tok.startsWith("'") || tok.startsWith('`')) {
      out += wrapTok('str', tok);
    } else if (tok.startsWith('@') || ((lang === 'c' || lang === 'cpp') && /^[ \t]*#/.test(tok))) {
      out += wrapTok('attr', tok);
    } else if (/^\d/.test(tok)) {
      out += wrapTok('num', tok);
    } else {
      const lookup = caseInsensitive ? tok.toLowerCase() : tok;
      if (kws.has(lookup)) {
        out += wrapTok('kw', tok);
      } else if (CONSTANTS_AND_TYPES.common.has(tok) || CONSTANTS_AND_TYPES.common.has(lookup)) {
        out += wrapTok('type', tok);
      } else if (code[re.lastIndex] === '(') {
        out += wrapTok('fn', tok);
      } else {
        out += escapeHtml(tok);
      }
    }
    last = re.lastIndex;
  }
  if (last < code.length) out += escapeHtml(code.slice(last));
  return out;
}

/**
 * 将代码文本高亮为安全的 HTML 字符串（所有原文均经过 HTML 转义，无脚本注入风险）。
 */
export function highlightCode(code, lang = 'text') {
  const src = String(code ?? '').replace(/\r\n/g, '\n');
  const norm = normalizeLang(lang);
  if (!src || norm === 'text' || src.length > MAX_HIGHLIGHT_CHARS) {
    return escapeHtml(src);
  }
  if (norm === 'html' || norm === 'xml') return highlightMarkup(src);
  if (norm === 'json') return highlightJson(src);
  if (norm === 'css') return highlightCss(src);
  if (norm === 'yaml' || norm === 'toml' || norm === 'ini') return highlightConfigLines(src, norm);
  if (norm === 'diff') return highlightDiff(src);
  if (KEYWORDS[norm]) return highlightGenericCode(src, norm);
  return escapeHtml(src);
}

/**
 * 将单份已高亮 HTML 按行拆分并自动补齐跨行 <span> 标签（如多行注释/多行字符串），
 * 确保每一行放入独立 <td> 单元格后 DOM 结构依然完整。
 */
function splitHighlightedHtmlLines(html) {
  const rawLines = html.split('\n');
  const out = [];
  const openStack = [];
  const tagRe = /<\/?span(?:\s+class="[^"]*")?>/g;

  for (const line of rawLines) {
    const prefix = openStack.join('');
    let m;
    tagRe.lastIndex = 0;
    while ((m = tagRe.exec(line)) !== null) {
      if (m[0].startsWith('</')) {
        openStack.pop();
      } else {
        openStack.push(m[0]);
      }
    }
    const suffix = '</span>'.repeat(openStack.length);
    out.push(prefix + line + suffix);
  }
  return out;
}

/**
 * 渲染带行号的代码预览面板；超大文件自动降级为纯文本 <pre> 保证滚动流畅。
 */
export function renderCodeViewHtml(code, lang = 'text', opts = {}) {
  const src = String(code ?? '').replace(/\r\n/g, '\n');
  const wrapCls = opts.wrap ? ' code-wrap' : '';
  if (!src) {
    return '<div class="code-view muted">空文件</div>';
  }
  const lineCount = src.split('\n').length;
  if (src.length > MAX_HIGHLIGHT_CHARS || lineCount > MAX_HIGHLIGHT_LINES) {
    return `<pre class="code-view${wrapCls}">${escapeHtml(src)}</pre>`;
  }
  const highlighted = highlightCode(src, lang);
  const lines = splitHighlightedHtmlLines(highlighted);
  // 去掉文件末尾纯换行导致的尾部空编号行
  if (lines.length > 1 && lines[lines.length - 1] === '') {
    lines.pop();
  }
  const rows = lines.map((lineHtml, idx) =>
    `<tr><td class="code-ln">${idx + 1}</td><td class="code-cell">${lineHtml || ' '}</td></tr>`
  ).join('');
  return `<div class="code-scroll${wrapCls}"><table class="code-table"><tbody>${rows}</tbody></table></div>`;
}
