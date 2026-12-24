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

import i18n from 'i18next';
import { initReactI18next } from 'react-i18next';
import LanguageDetector from 'i18next-browser-languagedetector';

import zhCNTranslation from './locales/zh-CN.json';
import { resolveLocaleBundleCode, supportedLanguages } from './language';
import { createLocaleLoader } from './locale-loaders';

// zh-CN 是 fallbackLng，随入口一起打包；其余语言改成动态 import，首屏 JS
// 不再为七种翻译买单（此前语言包占入口 gzip 体积的九成七）。
const localeLoaders = {
  'zh-TW': () => import('./locales/zh-TW.json'),
  en: () => import('./locales/en.json'),
  fr: () => import('./locales/fr.json'),
  ru: () => import('./locales/ru.json'),
  ja: () => import('./locales/ja.json'),
  vi: () => import('./locales/vi.json'),
};

const localeLoader = createLocaleLoader({
  loaders: localeLoaders,
  addResources: (code, bundle) => {
    i18n.addResourceBundle(code, 'translation', bundle, true, true);
  },
  onError: (code, error) => {
    console.error(`[i18n] 语言包 ${code} 加载失败，界面回退到 zh-CN：`, error);
  },
  // 经典前端的语言带地区后缀（zh-CN / zh-TW），复用既有归一化规则；
  // 归一化后仍没有对应语言包（如 en-US）时退回基础语言，否则切过去只有
  // 兜底词条可用。
  resolveCode: (lng) => resolveLocaleBundleCode(lng, localeLoaders),
});

/** 确保该语言的词条已进入 i18n 实例；zh-CN 随入口打包，直接返回 */
export function ensureLocale(lng) {
  return localeLoader.ensure(lng);
}

const initialization = i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    load: 'currentOnly',
    supportedLngs: supportedLanguages,
    resources: {
      'zh-CN': zhCNTranslation,
    },
    fallbackLng: 'zh-CN',
    nsSeparator: false,
    // An empty translation means "not translated yet", not "render nothing".
    // By default i18next only falls back to fallbackLng when the key is
    // absent, so a key present with value "" resolves to an empty string and
    // the UI renders a blank label, button or aria-label. i18next-cli extract
    // writes exactly such empty entries for every missing key, so without this
    // the blank values spread on each extraction.
    returnEmptyString: false,
    interpolation: {
      escapeValue: false,
    },
  });

// 语言切换统一先取回目标语言包再切换，避免切过去后短时间显示中文；
// 站点里多处 i18n.changeLanguage 调用因此无需逐个改造。
const originalChangeLanguage = i18n.changeLanguage.bind(i18n);
i18n.changeLanguage = (lng, callback) =>
  ensureLocale(lng).then(() => originalChangeLanguage(lng, callback));

/** 当前语言的词条就绪；入口在首次渲染前等待它，避免首屏闪一下中文 */
export const localeReady = Promise.resolve(initialization)
  .catch((error) => {
    console.error('[i18n] 初始化失败，仍按当前资源继续渲染：', error);
  })
  .then(() => ensureLocale(i18n.language));

window.__i18n = i18n;

export default i18n;
