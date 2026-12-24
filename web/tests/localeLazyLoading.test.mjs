import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

const webRoot = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const read = (relPath) => readFileSync(resolve(webRoot, relPath), "utf8");

// 语言包按动态 import 加载是首屏体积的主要来源，静态把六种/七种翻译全
// 打进入口会让首屏 JS 多出一倍以上的 gzip 体积。这里钉住三件事：
// 非 fallback 语言只能动态加载、切换语言前必须先取包、入口等包就绪再渲染。

const frontends = [
  {
    label: "default",
    i18nFile: "default/src/i18n/config.ts",
    entryFile: "default/src/main.tsx",
    fallback: "en",
    locales: ["zh", "fr", "ru", "ja", "vi"],
  },
  {
    label: "classic",
    i18nFile: "classic/src/i18n/i18n.js",
    entryFile: "classic/src/index.jsx",
    fallback: "zh-CN",
    locales: ["zh-TW", "en", "fr", "ru", "ja", "vi"],
  },
];

for (const frontend of frontends) {
  test(`${frontend.label} 语言包按需加载`, () => {
    const i18nSource = read(frontend.i18nFile);
    const entrySource = read(frontend.entryFile);

    // fallback 语言随入口静态打包
    assert.match(
      i18nSource,
      new RegExp(
        `import\\s+\\w+\\s+from\\s+'\\./locales/${frontend.fallback}\\.json'`,
      ),
      `${frontend.fallback} 作为 fallback 应静态保留`,
    );

    for (const locale of frontend.locales) {
      assert.doesNotMatch(
        i18nSource,
        new RegExp(`import\\s+\\w+\\s+from\\s+'\\./locales/${locale}\\.json'`),
        `${locale} 不应再静态打进入口`,
      );
      assert.ok(
        i18nSource.includes(`import('./locales/${locale}.json')`),
        `${locale} 应通过动态 import 加载`,
      );
    }

    // 切换语言前先取回语言包，避免新语言短时间显示 fallback 文案
    assert.match(i18nSource, /i18n\.changeLanguage\s*=/);
    assert.match(
      i18nSource,
      /ensureLocale\(lng\)\.then\(\(\)\s*=>\s*originalChangeLanguage/,
    );

    // 首屏等当前语言就绪后再渲染
    assert.match(entrySource, /localeReady/);
    assert.match(entrySource, /localeReady\.then\(renderApp\)/);
  });
}
