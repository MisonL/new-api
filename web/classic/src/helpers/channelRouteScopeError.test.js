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
import { scopeRequestErrorMessage } from './channelRouteScopeError.js';

const translate = (key) => `T:${key}`;

describe('classic route scope request errors', () => {
  test('keeps a server-provided message as-is', () => {
    const error = { response: { data: { message: '渠道不存在' } } };
    expect(scopeRequestErrorMessage(error, translate)).toBe('渠道不存在');
  });

  test('maps an axios timeout to actionable Chinese copy', () => {
    const error = {
      message: 'timeout of 30000ms exceeded',
      code: 'ECONNABORTED',
    };
    expect(scopeRequestErrorMessage(error, translate)).toBe(
      'T:路由数据加载超时，请点击重试',
    );
  });

  test('maps a network failure without a response', () => {
    const error = { message: 'Network Error' };
    expect(scopeRequestErrorMessage(error, translate)).toBe(
      'T:路由数据加载失败，请检查网络后重试',
    );
  });

  test('falls back for an unexpected HTTP status', () => {
    const error = {
      message: 'Request failed with status code 500',
      response: { status: 500 },
    };
    expect(scopeRequestErrorMessage(error, translate)).toBe(
      'T:路由 Scope 加载失败',
    );
  });

  test('ignores a blank server message', () => {
    const error = {
      message: 'timeout of 30000ms exceeded',
      code: 'ECONNABORTED',
      response: { data: { message: '  ' } },
    };
    expect(scopeRequestErrorMessage(error, translate)).toBe(
      'T:路由数据加载超时，请点击重试',
    );
  });
});
