import assert from "node:assert/strict";
import test from "node:test";

import {
  collectUsages,
  hasLocalTShadow,
  isCommentLine,
} from "../scripts/i18nDynamicKeys.mjs";

// 夹具直接喂文本给扫描函数，聚焦"哪类形态算引用、哪类不算"的识别规则。
// 真实仓库上的断言聚合由 i18n:coverage（i18nDefaultCoverageGate.mjs）覆盖。

function usageKeys(files) {
  const { literalT, labelKeys, messageValues } = collectUsages(files);
  return [
    ...new Set([
      ...literalT.keys(),
      ...labelKeys.keys(),
      ...messageValues.keys(),
    ]),
  ].sort();
}

test("t() 字面量、labelKey 与 *MESSAGES 表值进入扫描面（含跨行值）", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const greeting = t('Hello there')",
        "const PERIODS = [{ labelKey: 'Year' }, { labelKey: \"All-time\" }]",
        "export const ERROR_MESSAGES = {",
        "  UNEXPECTED: 'An unexpected error occurred',",
        "  MULTILINE:",
        "    'Value continued on next line',",
        "} as const",
        "const ACTION_MESSAGES: Record<string, string> = {",
        "  enable: 'User enabled successfully',",
        "}",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), [
    "All-time",
    "An unexpected error occurred",
    "Hello there",
    "User enabled successfully",
    "Value continued on next line",
    "Year",
  ]);
});

test("注释行里的 t() 与 labelKey 不计引用", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "// t('Commented key')",
        " * t('JSDoc continuation')",
        "/* labelKey: 'Commented label' */",
        "const real = t('Real key')",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), ["Real key"]);
});

test("本地箭头函数实现的 t 遮蔽裸 t()，i18next.t() 仍计", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const t = (value) => translations[value] || value",
        "const a = t('Shadowed key')",
        "const b = i18next.t('Explicit key')",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), ["Explicit key"]);
});

test("function t 声明同样构成遮蔽", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: ["function t(key) { return key }", "const a = t('Shadowed key')"].join(
        "\n",
      ),
    },
  ];
  assert.deepEqual(usageKeys(files), []);
});

test("翻译源别名不构成遮蔽，裸 t() 照常扫描", () => {
  const fromProps = [
    {
      rel: "props-alias.tsx",
      text: ["const t = props.t", "const a = t('Alias key')"].join("\n"),
    },
  ];
  const fromHook = [
    {
      rel: "hook-alias.tsx",
      text: ["const { t } = useTranslation()", "const a = t('Hook key')"].join(
        "\n",
      ),
    },
  ];
  const fromMember = [
    {
      rel: "member-alias.tsx",
      text: [
        "const t = i18n.t.bind(i18n)",
        "const a = t('Member key')",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(fromProps), ["Alias key"]);
  assert.deepEqual(usageKeys(fromHook), ["Hook key"]);
  assert.deepEqual(usageKeys(fromMember), ["Member key"]);
});

test("无插值反引号模板计入，含插值模板不计入", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const a = t(`Static key`)",
        "const b = t(`Interpolated ${value}`)",
        "const c = [{ labelKey: `Also static` }]",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), ["Also static", "Static key"]);
});

test("引号串里的 ${} 是 i18next 占位符字面量，计入", () => {
  // t('Remove ${{amount}}') —— 单引号串里的 ${...} 不是 JS 插值。
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const a = t('Remove ${{amount}}')",
        "const b = t(\"Add ${cents}\")",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), ["Add ${cents}", "Remove ${{amount}}"]);
});

test("非 MESSAGES 命名的大写常量表不进入扫描面", () => {
  const files = [
    {
      rel: "fixture.ts",
      text: [
        "export const DEFAULT_FORM_VALUES = {",
        "  NAME: 'not an i18n key',",
        "}",
        "export const API_KEY_FORM_DEFAULT_VALUES = {",
        "  STATUS: 'enabled',",
        "}",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), []);
});

test("识破工具函数本身", () => {
  assert.equal(isCommentLine("// x"), true);
  assert.equal(isCommentLine("  * x"), true);
  assert.equal(isCommentLine("/* x"), true);
  assert.equal(isCommentLine("const a = t('x')"), false);
  assert.equal(hasLocalTShadow("const t = (v) => v"), true);
  assert.equal(hasLocalTShadow("function t(v) { return v }"), true);
  assert.equal(hasLocalTShadow("const t = props.t"), false);
  assert.equal(hasLocalTShadow("const { t } = useTranslation()"), false);
  assert.equal(hasLocalTShadow("const t = tiers[0]"), false);
});

test("跨行书写的 t()、labelKey 也被收集", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const a = t(",
        "  'Multiline key',",
        ")",
        "const columns = [",
        "  {",
        "    labelKey:",
        "      'Multiline label',",
        "  },",
        "]",
        "const b = i18next.t(",
        "  'Multiline explicit key',",
        ")",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), [
    "Multiline explicit key",
    "Multiline key",
    "Multiline label",
  ]);
});

test("跨行块注释里的调用与表值不计引用", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "/*",
        "t('Commented call')",
        "const COLUMN_MESSAGES = {",
        "  HIDDEN: 'Commented table value',",
        "}",
        "*/",
        "const real = t('Real key after block comment')",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), ["Real key after block comment"]);
});

test("字符串字面量里的 /* 不开启块注释，其后调用照常收集", () => {
  // 字符串里的 /* 之后没有 */（真实场景：accept.includes('image/*')），
  // 若把字符串当注释开头会一路吞到文件尾。
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const accept = 'image/*'",
        "const a = t('Key after string')",
        "const b = { labelKey: 'Label after string' }",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), [
    "Key after string",
    "Label after string",
  ]);
});

test("JSX 文本的撇号不把后续字符串的 /* 误判为块注释", () => {
  // 英文撇号（Don't）若被当成单引号串开头，会与后面真实字符串的引号
  // 错位配对，使字符串里的 /* 被当成注释开头吞到文件尾，丢掉真实调用。
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const tip = <p>Don't use {'a/*b'} here</p>",
        "const k = t('Key after jsx apostrophe')",
        "const c = { labelKey: 'Label after jsx apostrophe' }",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), [
    "Key after jsx apostrophe",
    "Label after jsx apostrophe",
  ]);
});

test("引号串里的转义与撇号不会越过本行吞掉后续代码", () => {
  const files = [
    {
      rel: "fixture.tsx",
      text: [
        "const path = 'it\\'s /* fine'",
        "const label = t('Apostrophe case')",
        "// Don't panic, this comment has an apostrophe",
        "/* t('Commented after apostrophe') */",
        "const b = t('After apostrophe comment')",
      ].join("\n"),
    },
  ];
  assert.deepEqual(usageKeys(files), [
    "After apostrophe comment",
    "Apostrophe case",
  ]);
});
