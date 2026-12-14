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

import { describe, expect, test } from 'bun:test';
import { clearPlaygroundStorage } from './playgroundStorage.js';

// 键名字面量有意不从 constants 引入：本用例钉的是真实落盘的键名。
function createStorage(entries) {
  const store = new Map(Object.entries(entries));
  return {
    getItem: (key) => (store.has(key) ? store.get(key) : null),
    setItem: (key, value) => store.set(key, String(value)),
    removeItem: (key) => store.delete(key),
  };
}

describe('classic playground storage cleanup', () => {
  test('removes playground config and messages on logout', () => {
    const storage = createStorage({
      playground_config: '{"model":"prev"}',
      playground_messages: '[{"id":"prev"}]',
      user: '{"id":1}',
    });

    clearPlaygroundStorage(storage);

    expect(storage.getItem('playground_config')).toBeNull();
    expect(storage.getItem('playground_messages')).toBeNull();
    expect(storage.getItem('user')).toBe('{"id":1}');
  });

  // default 前端在同一 origin 下写入参数开关；classic 登出也必须清掉，
  // 否则下一个登录的账号会继承上一个账号的参数设置。
  test('removes the parameter switch written by the default frontend', () => {
    const storage = createStorage({
      playground_parameter_enabled: '{"temperature":false}',
    });

    clearPlaygroundStorage(storage);

    expect(storage.getItem('playground_parameter_enabled')).toBeNull();
  });

  test('is a no-op when storage is unavailable', () => {
    expect(() => clearPlaygroundStorage(null)).not.toThrow();
  });
});
