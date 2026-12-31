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

// 渠道 settings.claude_usage_cache_scope 的取值表，必须与
// dto/channel_settings.go 的 ClaudeUsageCacheScope* 常量逐字一致：后端按这份
// 字符串决定是否从上游 input_tokens 里扣缓存，前端写错值会在保存渠道时报错。
export const CLAUDE_USAGE_CACHE_SCOPE_NONE = '';
export const CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ = 'cache_read';
export const CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ_AND_CREATION =
  'cache_read_and_creation';

export const CLAUDE_USAGE_CACHE_SCOPE_DEFAULT = CLAUDE_USAGE_CACHE_SCOPE_NONE;

// Semi 的 Select 把空串当「未选择」渲染成占位符，表单里用一个显式哨兵表示
// 「不判重」，落库前再映射回空值（后端只接受空值 / cache_read /
// cache_read_and_creation）。
export const CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT = 'default';

export const CLAUDE_USAGE_CACHE_SCOPE_OPTIONS = [
  {
    label: '不判重（守规范上游）',
    value: CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT,
  },
  {
    label: 'input 已含缓存命中',
    value: CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ,
  },
  {
    label: 'input 已含缓存命中与写入',
    value: CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ_AND_CREATION,
  },
];

// normalizeClaudeUsageCacheScope 把任意输入收敛到三个合法值之一，未知值退回
// 默认（不判重）。后端保存期会拒绝非法值，这里避免把非法值提交上去整单失败。
export const normalizeClaudeUsageCacheScope = (raw) => {
  const normalized = String(raw ?? '')
    .trim()
    .toLowerCase()
    .replace(/-/g, '_');
  if (normalized === CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ) {
    return CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ;
  }
  if (normalized === CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ_AND_CREATION) {
    return CLAUDE_USAGE_CACHE_SCOPE_CACHE_READ_AND_CREATION;
  }
  return CLAUDE_USAGE_CACHE_SCOPE_DEFAULT;
};

// claudeUsageCacheScopeToUiValue 把已存的 settings 值转成下拉可显示的哨兵值。
export const claudeUsageCacheScopeToUiValue = (raw) => {
  const normalized = normalizeClaudeUsageCacheScope(raw);
  return normalized === CLAUDE_USAGE_CACHE_SCOPE_NONE
    ? CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT
    : normalized;
};

// claudeUsageCacheScopeToSettingsValue 把下拉选择（含哨兵）转成要落库的值，
// 未知输入按「不判重」处理，不会把非法值提交给后端。
export const claudeUsageCacheScopeToSettingsValue = (raw) => {
  const value = String(raw ?? '')
    .trim()
    .toLowerCase();
  if (value === CLAUDE_USAGE_CACHE_SCOPE_UI_DEFAULT) {
    return CLAUDE_USAGE_CACHE_SCOPE_NONE;
  }
  return normalizeClaudeUsageCacheScope(value);
};
