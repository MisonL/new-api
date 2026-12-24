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
import {
  createLocaleLoader,
  extractTranslationBundle,
} from './locale-loaders.js';

test('extractTranslationBundle 取出嵌套 translation、default 包装与扁平结构', () => {
  const nested = { translation: { 首頁: 'Home' } };
  expect(extractTranslationBundle(nested)).toEqual({ 首頁: 'Home' });
  expect(extractTranslationBundle({ default: nested })).toEqual({
    首頁: 'Home',
  });
  expect(extractTranslationBundle({ 首頁: 'Home' })).toEqual({
    首頁: 'Home',
  });
  expect(extractTranslationBundle(null)).toEqual({});
});

test('ensure 按解析出的语言代码加载语言包并只加载一次', async () => {
  const calls = [];
  const added = [];
  const loader = createLocaleLoader({
    loaders: {
      'zh-TW': () => {
        calls.push('zh-TW');
        return Promise.resolve({ translation: { 首頁: 'Home' } });
      },
      en: () => {
        calls.push('en');
        return Promise.resolve({ translation: { 首页: 'Home' } });
      },
    },
    addResources: (code, bundle) => {
      added.push([code, bundle]);
    },
    // 经典前端带地区后缀，解析交给调用方
    resolveCode: (lng) => (lng === 'zh-TW' || lng === 'en' ? lng : undefined),
  });

  await loader.ensure('zh-CN');
  expect(calls).toEqual([]);

  await loader.ensure('zh-TW');
  expect(calls).toEqual(['zh-TW']);
  expect(added).toEqual([['zh-TW', { 首頁: 'Home' }]]);

  await loader.ensure('zh-TW');
  expect(calls).toEqual(['zh-TW']);
  expect(loader.isLoaded('zh-TW')).toBe(true);

  await Promise.all([loader.ensure('en'), loader.ensure('en-US')]);
  expect(calls).toEqual(['zh-TW', 'en']);
});

test('ensure 加载失败时上报且不记为已加载，下次可重试', async () => {
  let attempts = 0;
  const errors = [];
  const loader = createLocaleLoader({
    loaders: {
      fr: () => {
        attempts += 1;
        if (attempts === 1) return Promise.reject(new Error('404'));
        return Promise.resolve({ translation: { Home: 'Accueil' } });
      },
    },
    addResources: () => {},
    onError: (code, error) => {
      errors.push([code, String(error)]);
    },
  });

  await loader.ensure('fr');
  expect(errors.length).toBe(1);
  expect(loader.isLoaded('fr')).toBe(false);

  await loader.ensure('fr');
  expect(attempts).toBe(2);
  expect(loader.isLoaded('fr')).toBe(true);
});
