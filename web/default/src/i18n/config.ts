import i18n from 'i18next'
import LanguageDetector from 'i18next-browser-languagedetector'
import { initReactI18next } from 'react-i18next'
import { createLocaleLoader } from './locale-loaders'
import en from './locales/en.json'

// en 是 fallbackLng，随入口一起打包；其余语言改成动态 import，
// 首屏 JS 不再为六种翻译买单（此前语言包占入口 gzip 体积的八成）。
const localeLoaders: Record<string, () => Promise<unknown>> = {
  zh: () => import('./locales/zh.json'),
  fr: () => import('./locales/fr.json'),
  ru: () => import('./locales/ru.json'),
  ja: () => import('./locales/ja.json'),
  vi: () => import('./locales/vi.json'),
}

const localeLoader = createLocaleLoader({
  loaders: localeLoaders,
  addResources: (code, bundle) => {
    i18n.addResourceBundle(code, 'translation', bundle, true, true)
  },
  onError: (code, error) => {
    // eslint-disable-next-line no-console
    console.error(`[i18n] 语言包 ${code} 加载失败，界面回退到 en：`, error)
  },
})

/** 确保该语言的词条已进入 i18n 实例；en 随入口打包，直接返回 */
export function ensureLocale(lng?: string | null): Promise<void> {
  return localeLoader.ensure(lng)
}

const initialization = i18n
  .use(LanguageDetector)
  .use(initReactI18next)
  .init({
    resources: { en },
    fallbackLng: 'en',
    supportedLngs: ['en', 'zh', 'fr', 'ru', 'ja', 'vi'],
    load: 'languageOnly', // Convert zh-CN -> zh
    nsSeparator: false, // Allow literal colons in keys (e.g., URLs, labels)
    debug: import.meta.env.DEV,
    interpolation: {
      escapeValue: false, // not needed for react as it escapes by default
    },
    detection: {
      order: ['localStorage', 'navigator'],
      caches: ['localStorage'],
    },
  })

// 语言切换统一先取回目标语言包再切换，避免切过去后短时间显示英文；
// 站点里十余处 i18n.changeLanguage 调用因此无需逐个改造。
const originalChangeLanguage = i18n.changeLanguage.bind(i18n)
i18n.changeLanguage = ((
  lng?: string,
  callback?: Parameters<typeof originalChangeLanguage>[1]
) =>
  ensureLocale(lng).then(() =>
    originalChangeLanguage(lng, callback)
  )) as typeof i18n.changeLanguage

/** 当前语言的词条就绪；入口在首次渲染前等待它，避免首屏闪一下英文 */
export const localeReady: Promise<void> = Promise.resolve(initialization)
  .catch((error: unknown) => {
    // eslint-disable-next-line no-console
    console.error('[i18n] 初始化失败，仍按当前资源继续渲染：', error)
  })
  .then(() => ensureLocale(i18n.language))

export default i18n
