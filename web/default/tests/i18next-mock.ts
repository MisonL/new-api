// bun 的 mock.module 对整个测试进程生效，不只对本文件生效。react-i18next 的
// dist/es/useTranslation.js 里有一句 `import { keyFromSelector } from 'i18next'`，
// 所以只要本 mock 之后还有测试文件第一次解析 react-i18next，只暴露 default 的部分
// mock 就会让它在链接期失败：
//   SyntaxError: Export named 'keyFromSelector' not found in module
//     node_modules/i18next/dist/esm/i18next.js
// 报错会落在“后加载的那个文件”名下，而 bun 分配文件顺序在 CI 与本地不同，
// 于是同一份代码本地全绿、CI 随机红。保留真实命名导出、只替换 default 的 t，
// 结果就与加载顺序无关。
import * as i18nextActual from 'i18next'

export function i18nextMock(t: (key: string, options?: unknown) => string) {
  return () => ({ ...i18nextActual, default: { t } })
}
