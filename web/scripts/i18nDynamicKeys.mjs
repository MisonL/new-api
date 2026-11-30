// web/default i18n 使用点扫描（纯函数，无 IO）。
//
// 门禁主体在 i18nDefaultCoverageGate.mjs：t() 字面量要求存在于全部语言文件
// （既有口径，不变）。本模块补两类绕过 t( 正则的间接键——
//常量表 labelKey 与 *MESSAGES 表值。2026-11-27 实测：9 个 labelKey 值在
// 全部 6 个语言文件缺失而门禁全绿，就是这类形态。
//
// 间接键只断言 en.json（沿用 static-keys.ts 的先例口径）：en 是 fallbackLng，
// 缺 en 才会在界面上露出键原文；非 en 语言的缺键属"未翻译"，归完成度门禁，
// 两个门禁不互相抢地盘。t() 字面量仍要求全部语言（既有行为）。
//
// 断言方向只有"静态可解析的键在目标语言文件里存在"；未用键检测不在本模块。
// 模板串含 ${} 插值的键无法静态判定，不收集，也豁免不了任何既有断言。

// t() 字符串参数：单/双引号允许转义（与既有 KEY_CALL_PATTERN 同源），
// 另支持无插值反引号模板（`a.b` 静态可判定）。
const QUOTED = String.raw`(?:'((?:[^'\\\n]|\\.)*)'|"((?:[^"\\\n]|\\.)*)")`;
const BACKTICK = '`([^`\\n]*)`';
const STRING = `(?:${QUOTED}|${BACKTICK})`;
// i18next.t 的限定形式在任何文件都按翻译调用处理（遮蔽判定见 hasLocalTShadow）。
const I18NEXT_T = new RegExp(String.raw`i18next\.t\(\s*${STRING}`, 'g');
// 裸 t 与成员形式 foo.t(（与既有 \bt 口径一致：前方排标识符字符，允许点号）。
const BARE_T = new RegExp(String.raw`(?:^|[^A-Za-z0-9_$])t\(\s*${STRING}`, 'g');
// 仓库约定字段名（AGENTS.md 3.1：状态/选项 label 统一 labelKey）。
const LABEL_KEY = new RegExp(String.raw`['"]?labelKey['"]?\s*:\s*${STRING}`, 'g');
// MESSAGES 表：名字含 MESSAGES 的大写常量对象（ERROR/SUCCESS/ACTION_...）。
// 刻意不含 *_VALUES / *_DEFAULT_VALUES 等非翻译数据表。
const MESSAGES_TABLE =
  /(?:export\s+)?(?:const|let|var)\s+([A-Z][A-Z0-9_]*MESSAGES[A-Z0-9_]*)\s*(?::[^=\n]+)?=\s*\{/g;
const TABLE_ENTRY = /^\s*['"]?([A-Za-z0-9_$-]+)['"]?\s*:\s*(.*)$/;
const TABLE_VALUE = /^(['"])((?:[^'\\\n]|\\.)*?)\1/;
// 键长上限与既有门禁一致，防误配。
const MAX_KEY_LENGTH = 300;

export function isCommentLine(line) {
  const trimmed = line.trimStart();
  return (
    trimmed.startsWith('//') ||
    trimmed.startsWith('*') ||
    trimmed.startsWith('/*')
  );
}

// 只有"本地函数实现"才算遮蔽：function t 声明、箭头函数、function 表达式。
// 翻译源别名（props.t、useTranslation 解构、i18n.t.bind、tiers[0]）不是遮蔽
// —— server-log-management.tsx:36 的 `const t = props.t` 是生产实例，若按
// "文件内出现 t 定义就整文件豁免"会把真实键静默移出覆盖面。
export function hasLocalTShadow(text) {
  if (/(?:^|\n)(?:export\s+)?function\s+t\s*\(/.test(text)) return true;
  return (
    /(?:const|let|var)\s+t\s*=\s*(?:async\s+)?(?:\([^)]*\)|[A-Za-z_$][\w$]*)\s*=>/.test(
      text,
    ) || /(?:const|let|var)\s+t\s*=\s*(?:async\s+)?function\b/.test(text)
  );
}

// STRING 的三个捕获组：1=单引号内容，2=双引号内容，3=反引号内容。
// 返回 [raw, fromTemplate]。
function stringMatch(match) {
  if (match[1] !== undefined) return [match[1], false];
  if (match[2] !== undefined) return [match[2], false];
  if (match[3] !== undefined) return [match[3], true];
  return [undefined, false];
}

function addKey(map, raw, rel, fromTemplate = false) {
  if (raw === undefined || raw === null) return;
  // 只有反引号模板里的 ${ 是 JS 插值，静态不可判定；单/双引号串里的
  // ${...} 是 i18next 占位符字面量（如 'Remove ${{amount}}'），必须保留。
  if (fromTemplate && raw.includes('${')) return;
  const key = raw.replace(/\\(['"`\\])/g, '$1');
  if (key.length === 0 || key.length > MAX_KEY_LENGTH) return;
  if (!map.has(key)) map.set(key, new Set());
  map.get(key).add(rel);
}

// 行式收集 MESSAGES 表体内 `NAME: 'value'`（含值另起一行的形态）。
// 表名已限定 *MESSAGES，表体按扁平对象处理；嵌套对象/表达式值跳过。
function collectMessageTableValues(text, fileRel, out) {
  const lines = text.split('\n');
  for (let i = 0; i < lines.length; i += 1) {
    if (isCommentLine(lines[i])) continue;
    MESSAGES_TABLE.lastIndex = 0;
    if (!MESSAGES_TABLE.test(lines[i])) continue;
    let depth = 1;
    let pendingValue = false;
    for (let j = i + 1; j < lines.length && depth > 0; j += 1) {
      const entry = lines[j];
      if (isCommentLine(entry)) continue;
      for (const ch of entry) {
        if (ch === '{') depth += 1;
        else if (ch === '}') depth -= 1;
      }
      const kv = TABLE_ENTRY.exec(entry.trimStart());
      if (kv) {
        const rest = kv[2];
        const value = TABLE_VALUE.exec(rest);
        if (value) {
          addKey(out, value[2], fileRel);
          pendingValue = false;
        } else {
          const trimmedRest = rest.trim();
          // NAME: 行尾为空或仅有冒号时，值可能另起一行。
          pendingValue = trimmedRest === '' || trimmedRest === ':';
        }
      } else if (pendingValue) {
        const bare = TABLE_VALUE.exec(entry.trimStart());
        if (bare) addKey(out, bare[2], fileRel);
        pendingValue = false;
      }
    }
  }
}

// 块注释可能跨行；逐行匹配既会漏掉其后的真实调用，也会误收注释内容。
// 先把块注释替换成空白（保留换行），再清理整行注释，最后对整段文本匹配，
// 让 t( 与键字面量之间允许换行。行尾 // 注释沿用旧口径，不做处理。
// 剥离必须字符串感知：字符串里的 "/*"（如 accept.includes('image/*')）
// 不是注释开头，否则会一路吞到下一个 "*/" 甚至文件尾。
// 单双引号串不能跨行，遇换行即退出引号态，避免 JSX 文本里的撇号扩散。
// 英文撇号（JSX 文本 Don't、it's）不是引号开头。仅凭 `'` 进入单引号态会与
// 后续真实字符串的引号错位配对，让字符串里的 "/*" 变成注释开头吞到文件尾。
// 判定：撇号前一个字符是标识符字符（字母/数字/下划线/$）时按撇号处理。
const IDENT_CHAR = /[\p{L}\p{N}_$]/u;

function stripBlockComments(text) {
  let out = "";
  let index = 0;
  let quote = null;
  while (index < text.length) {
    const ch = text[index];
    if (quote) {
      if (ch === "\\") {
        out += text.slice(index, index + 2);
        index += 2;
        continue;
      }
      if (ch === quote || (ch === "\n" && quote !== "`")) {
        quote = null;
      }
      out += ch;
      index += 1;
      continue;
    }
    if (ch === "'" && out.length > 0 && IDENT_CHAR.test(out[out.length - 1])) {
      out += ch;
      index += 1;
      continue;
    }
    if (ch === "'" || ch === '"' || ch === "`") {
      quote = ch;
      out += ch;
      index += 1;
      continue;
    }
    if (ch === "/" && text[index + 1] === "*") {
      const end = text.indexOf("*/", index + 2);
      const stop = end === -1 ? text.length : end + 2;
      out += text.slice(index, stop).replace(/[^\n]/g, " ");
      index = stop;
      continue;
    }
    out += ch;
    index += 1;
  }
  return out;
}

function commentStrippedText(text) {
  return stripBlockComments(text)
    .split('\n')
    .map((line) => (isCommentLine(line) ? '' : line))
    .join('\n');
}

// files: [{ rel, text }]。返回三类使用点（Map: key -> Set<file>）。
export function collectUsages(files) {
  const literalT = new Map();
  const labelKeys = new Map();
  const messageValues = new Map();

  for (const { rel, text } of files) {
    const shadowed = hasLocalTShadow(text);
    const scanText = commentStrippedText(text);
    for (const m of scanText.matchAll(I18NEXT_T)) {
      const [raw, fromTemplate] = stringMatch(m);
      addKey(literalT, raw, rel, fromTemplate);
    }
    if (!shadowed) {
      for (const m of scanText.matchAll(BARE_T)) {
        const [raw, fromTemplate] = stringMatch(m);
        addKey(literalT, raw, rel, fromTemplate);
      }
    }
    for (const m of scanText.matchAll(LABEL_KEY)) {
      const [raw, fromTemplate] = stringMatch(m);
      addKey(labelKeys, raw, rel, fromTemplate);
    }
    collectMessageTableValues(scanText, rel, messageValues);
  }

  return { literalT, labelKeys, messageValues };
}
