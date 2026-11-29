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

// playground 的会话数据存在与账号无关的全局键下。登出、会话失效和换号
// 登录都必须清掉，否则下一个登录这个浏览器的账号会看到上一个账号的对话。
//
// 放在 helpers 层而不是复用 components/playground/configStorage：这些调用
// 点在 hooks 和 helpers 里，从那里反向 import 组件模块会形成依赖倒置。
// 键名一律取自 constants，避免第二份清单漂移。

import { STORAGE_KEYS } from '../constants/playground.constants.js';

export function clearPlaygroundStorage(storage = globalThis.localStorage) {
  if (!storage) {
    return;
  }
  try {
    storage.removeItem(STORAGE_KEYS.CONFIG);
    storage.removeItem(STORAGE_KEYS.MESSAGES);
    storage.removeItem(STORAGE_KEYS.PARAMETER_ENABLED);
  } catch {
    // 受限浏览器里 removeItem 可能抛错；清不掉也不能阻断登出跳转。
  }
}
