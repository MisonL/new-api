/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

// 内置搜索设置（search_setting.*）的值转换与差异计算。选项 API 返回的都是
// 字符串：布尔是 'true'/'false'，列表是 JSON 数组，数字是十进制文本。
// 设置页把它们转成表单类型编辑，保存前再序列化回选项 API 接受的格式。
// 字段清单与 setting/operation_setting/search.go 的 searchSettingFieldNames 对齐。

export const SEARCH_OPTION_PREFIX = 'search_setting.';

export const SEARCH_BOOLEAN_FIELDS = [
  'enabled',
  'enable_search_api',
  'enable_video_search',
  'allow_fetch',
  'enable_coding_endpoints',
  'enable_worker_endpoints',
  'enable_codex_standalone',
  'enable_anthropic_sidecar',
  'cache_enabled',
  'fetch_allow_private',
  'fetch_cookie_enabled',
];

export const SEARCH_NUMBER_FIELDS = [
  'max_results',
  'timeout_ms',
  'total_timeout_ms',
  'multi_max_engines',
  'cache_ttl_minutes',
  'fetch_timeout_ms',
  'max_fetch_chars',
];

export const SEARCH_LIST_FIELDS = [
  'provider_order',
  'disabled_providers',
  'explicit_engine_allowlist',
  'platforms',
  'fallback_on',
  'fetch_cookie_groups',
];

export const SEARCH_TEXT_FIELDS = [
  'provider',
  'language',
  'billing_tool_name',
  'unmatched_tool_policy',
  'fetch_user_agent',
  'fetch_referer',
  'fetch_cookie_map_env',
];

export const SEARCH_JSON_FIELDS = ['providers'];

export const SEARCH_FIELDS = [
  ...SEARCH_BOOLEAN_FIELDS,
  ...SEARCH_NUMBER_FIELDS,
  ...SEARCH_LIST_FIELDS,
  ...SEARCH_TEXT_FIELDS,
  ...SEARCH_JSON_FIELDS,
];

export function searchOptionKey(field) {
  return SEARCH_OPTION_PREFIX + field;
}

export function searchOptionField(key) {
  return String(key ?? '').startsWith(SEARCH_OPTION_PREFIX)
    ? String(key).slice(SEARCH_OPTION_PREFIX.length)
    : String(key ?? '');
}

export function splitSearchList(text) {
  return String(text ?? '')
    .split(/[\n,]/)
    .map((entry) => entry.trim())
    .filter(Boolean);
}

// 列表字段在选项 API 里是 JSON 数组。显示成逗号分隔文本；不是 JSON 数组的
// 原文（服务端校验不会产出，但管理员手工改库可能）原样显示，交给管理员修正。
export function parseSearchList(raw) {
  if (typeof raw !== 'string') return '';
  const trimmed = raw.trim();
  if (!trimmed) return '';
  let parsed;
  try {
    parsed = JSON.parse(trimmed);
  } catch {
    return trimmed;
  }
  if (!Array.isArray(parsed)) return trimmed;
  return parsed
    .map((entry) => String(entry).trim())
    .filter(Boolean)
    .join(', ');
}

export function parseSearchOptionValue(optionKey, raw) {
  const field = searchOptionField(optionKey);
  if (SEARCH_BOOLEAN_FIELDS.includes(field)) {
    return raw === true || raw === 'true';
  }
  if (SEARCH_NUMBER_FIELDS.includes(field)) {
    const parsed = Number(raw);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  if (SEARCH_LIST_FIELDS.includes(field)) {
    return parseSearchList(raw);
  }
  if (raw === undefined || raw === null) return '';
  return String(raw);
}

export function serializeSearchOptionValue(optionKey, value) {
  const field = searchOptionField(optionKey);
  if (SEARCH_BOOLEAN_FIELDS.includes(field)) {
    return value ? 'true' : 'false';
  }
  if (SEARCH_NUMBER_FIELDS.includes(field)) {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? String(parsed) : '0';
  }
  if (SEARCH_LIST_FIELDS.includes(field)) {
    return JSON.stringify(splitSearchList(value));
  }
  if (value === undefined || value === null) return '';
  return String(value);
}

export function parseSearchOptionValues(options) {
  const values = {};
  for (const field of SEARCH_FIELDS) {
    const key = searchOptionKey(field);
    values[key] = parseSearchOptionValue(key, options?.[key]);
  }
  return values;
}

// 父组件首次拉到选项前传下来的是默认 inputs（不含 search_setting.*）。首次真正
// 收到选项时必须整份覆盖：这个阶段 Semi InputNumber 已把默认 0 夹到 min 并回调
// 过 onChange，看起来像用户编辑，走合并会把服务端值挡在外面。
export function hasSearchOptionValues(options) {
  return Boolean(
    options &&
    Object.prototype.hasOwnProperty.call(options, 'search_setting.enabled'),
  );
}

export function serializeSearchOptionValues(values) {
  const serialized = {};
  for (const field of SEARCH_FIELDS) {
    const key = searchOptionKey(field);
    serialized[key] = serializeSearchOptionValue(key, values?.[key]);
  }
  return serialized;
}

// 按序列化后的线上格式比较：'bing, ddg' 与 '["bing","ddg"]' 视为同一个值。
export function diffSearchOptionValues(baselineValues, currentValues) {
  const baseline = serializeSearchOptionValues(baselineValues);
  const current = serializeSearchOptionValues(currentValues);
  const updates = [];
  for (const field of SEARCH_FIELDS) {
    const key = searchOptionKey(field);
    if (baseline[key] !== current[key]) {
      updates.push({ key, value: current[key] });
    }
  }
  return updates;
}

// 选项被服务端刷新时合并新值：相对上一份基线有未保存改动的字段保留编辑，
// 其余字段接受服务端值。直接整份覆盖会把管理员正在编辑的内容静默丢掉。
export function mergeSearchOptionValues(
  previousValues,
  previousBaseline,
  nextValues,
) {
  const merged = { ...nextValues };
  const baseline = serializeSearchOptionValues(previousBaseline);
  for (const field of SEARCH_FIELDS) {
    const key = searchOptionKey(field);
    const currentSerialized = serializeSearchOptionValue(
      key,
      previousValues?.[key],
    );
    if (currentSerialized !== baseline[key]) {
      merged[key] = previousValues[key];
    }
  }
  return merged;
}

// 探测地址逐行填写；去掉空行、去重并把尾斜杠归一（后端会剥掉尾斜杠，
// 同一条地址的两种写法会返回两行相同的 URL，撞 React 的 row key）。
export function parseProbeUrls(text) {
  const seen = new Set();
  const urls = [];
  for (const line of String(text ?? '').split('\n')) {
    const trimmed = line.trim().replace(/\/+$/, '');
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    urls.push(trimmed);
  }
  return urls;
}

// Semi 独立 Checkbox 的 onChange 回调收到的是事件对象（{ target: { checked } }），
// 不是布尔值。直接把第一个参数与 true 比较会永远是 false，勾选框永远勾不上。
// 这里统一取出 checked 标志。
export function readCheckboxChecked(eventOrValue) {
  if (typeof eventOrValue === 'boolean') return eventOrValue;
  if (!eventOrValue || typeof eventOrValue !== 'object') return false;
  const target = eventOrValue.target;
  if (!target || typeof target !== 'object') return false;
  const { checked } = target;
  if (typeof checked === 'boolean') return checked;
  return checked === 'true' || checked === 1;
}

// 把一次探测成功的 SearXNG 实例写入 providers.searxng.endpoint，其余后端配置
// 原样保留。providers 原文不是 JSON 对象时抛出，绝不静默覆盖管理员已有配置。
export function withSearxngEndpoint(providersJson, url) {
  const text = typeof providersJson === 'string' ? providersJson.trim() : '';
  let providers = {};
  if (text) {
    let parsed;
    try {
      parsed = JSON.parse(text);
    } catch {
      throw new Error('providers is not valid JSON');
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      throw new Error('providers is not a JSON object');
    }
    providers = parsed;
  }
  const existing = providers.searxng;
  const searxng =
    existing && typeof existing === 'object' && !Array.isArray(existing)
      ? { ...existing }
      : {};
  searxng.endpoint = url;
  if (!searxng.searxng_mode) {
    searxng.searxng_mode = 'local';
  }
  providers.searxng = searxng;
  return JSON.stringify(providers);
}
