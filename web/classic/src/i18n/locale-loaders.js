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

// 语言包按需加载的通用工厂。入口只静态保留 fallback 语言，其余语言在首次
// 使用时通过动态 import 取回，避免七种翻译全部打进首屏 JS。这里不直接依赖
// i18next，方便在 node/bun 环境下单独跑单元测试。

// JSON 模块在不同打包器下可能是 { default: {...} } 或命名空间本身；语言文件
// 内部再套一层 { translation: {...} }，这里统一取出词条对象。
export function extractTranslationBundle(mod) {
  const unwrapped =
    mod && typeof mod === 'object' && 'default' in mod ? mod.default : mod;
  const source = unwrapped && typeof unwrapped === 'object' ? unwrapped : mod;
  if (!source || typeof source !== 'object') return {};
  const translation = source.translation;
  if (translation && typeof translation === 'object') return translation;
  return source;
}

export function createLocaleLoader(options) {
  const loaded = new Set();
  const inflight = new Map();

  const resolveCode = (lng) => {
    if (!lng) return undefined;
    const code = options.resolveCode
      ? options.resolveCode(String(lng))
      : String(lng).toLowerCase().split('-')[0];
    return code && options.loaders[code] ? code : undefined;
  };

  const ensure = (lng) => {
    const code = resolveCode(lng);
    if (!code || loaded.has(code)) return Promise.resolve();
    const pending = inflight.get(code);
    if (pending) return pending;

    const task = options.loaders[code]()
      .then((mod) => {
        options.addResources(code, extractTranslationBundle(mod));
        loaded.add(code);
      })
      .catch((error) => {
        // 不吞掉失败：语言包拿不到时界面退回 fallback 语言，必须留下日志。
        if (options.onError) options.onError(code, error);
      })
      .finally(() => {
        inflight.delete(code);
      });

    inflight.set(code, task);
    return task;
  };

  return {
    ensure,
    resolveCode,
    isLoaded: (code) => loaded.has(code),
  };
}
