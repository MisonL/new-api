/**
 * 语言包按需加载的通用工厂。
 *
 * 入口只静态保留 fallback 语言，其余语言在首次使用时用动态 import 取回，
 * 避免六种语言的翻译全部打进首屏 JS。这里不直接依赖 i18next，方便在
 * node/bun 环境下单测。
 */

export type TranslationBundle = Record<string, unknown>

export type LocaleLoaderOptions = {
  /** 语言代码 -> 动态 import 函数；解析不出的语言视为无需加载 */
  loaders: Record<string, () => Promise<unknown>>
  /** 取回后把资源写进 i18next */
  addResources: (code: string, bundle: TranslationBundle) => void
  /** 加载失败时的上报；失败不会记为已加载，下次切换仍会重试 */
  onError?: (code: string, error: unknown) => void
  /** 自定义语言代码解析；默认取 '-' 前的基础段 */
  resolveCode?: (lng: string) => string | undefined
}

/**
 * JSON 模块在不同打包器下可能是 { default: {...} } 或命名空间本身；
 * 语言文件内部再套一层 { translation: {...} }，这里统一取出词条对象。
 */
export function extractTranslationBundle(mod: unknown): TranslationBundle {
  const unwrapped =
    mod && typeof mod === 'object' && 'default' in mod
      ? (mod as { default: unknown }).default
      : mod
  const source = unwrapped && typeof unwrapped === 'object' ? unwrapped : mod
  if (!source || typeof source !== 'object') return {}
  const translation = (source as { translation?: unknown }).translation
  if (translation && typeof translation === 'object') {
    return translation as TranslationBundle
  }
  return source as TranslationBundle
}

export function createLocaleLoader(options: LocaleLoaderOptions) {
  const loaded = new Set<string>()
  const inflight = new Map<string, Promise<void>>()

  const resolveCode = (lng?: string | null): string | undefined => {
    if (!lng) return undefined
    const code = options.resolveCode
      ? options.resolveCode(String(lng))
      : String(lng).toLowerCase().split('-')[0]
    return code && options.loaders[code] ? code : undefined
  }

  const ensure = (lng?: string | null): Promise<void> => {
    const code = resolveCode(lng)
    if (!code || loaded.has(code)) return Promise.resolve()
    const pending = inflight.get(code)
    if (pending) return pending

    const task = options.loaders[code]()
      .then((mod) => {
        options.addResources(code, extractTranslationBundle(mod))
        loaded.add(code)
      })
      .catch((error) => {
        // 不吞掉失败：语言包拿不到时界面会退回 fallback 语言，必须留下日志。
        if (options.onError) options.onError(code, error)
      })
      .finally(() => {
        inflight.delete(code)
      })

    inflight.set(code, task)
    return task
  }

  return { ensure, resolveCode, isLoaded: (code: string) => loaded.has(code) }
}
