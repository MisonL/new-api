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

import { expect, test } from 'bun:test';
import { resolveLocaleBundleCode } from './language.js';

const loaders = {
  'zh-TW': () => Promise.resolve({}),
  en: () => Promise.resolve({}),
  fr: () => Promise.resolve({}),
};

test('resolveLocaleBundleCode 命中带地区后缀的语言包', () => {
  expect(resolveLocaleBundleCode('zh-TW', loaders)).toBe('zh-TW');
  expect(resolveLocaleBundleCode('zh-hant', loaders)).toBe('zh-TW');
});

test('resolveLocaleBundleCode 把没有独立语言包的后缀退回基础语言', () => {
  expect(resolveLocaleBundleCode('en-US', loaders)).toBe('en');
  expect(resolveLocaleBundleCode('fr_FR', loaders)).toBe('fr');
});

test('resolveLocaleBundleCode 对兜底语言与未知语言不要求加载', () => {
  expect(resolveLocaleBundleCode('zh-CN', loaders)).toBeUndefined();
  expect(resolveLocaleBundleCode('de-DE', loaders)).toBeUndefined();
  expect(resolveLocaleBundleCode(undefined, loaders)).toBeUndefined();
  expect(resolveLocaleBundleCode('', loaders)).toBeUndefined();
});
