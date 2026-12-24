import test from "node:test";
import assert from "node:assert/strict";

import {
  resolveHomeRenderMode as resolveDefaultMode,
  resolveHomePageContentCacheWrite as resolveDefaultWrite,
} from "../default/src/features/home/lib/home-page-content-cache.ts";
import {
  resolveHomeRenderMode as resolveClassicMode,
  resolveHomePageContentCacheWrite as resolveClassicWrite,
} from "../classic/src/helpers/homePageContent.js";

const frontends = [
  ["default", resolveDefaultMode, resolveDefaultWrite],
  ["classic", resolveClassicMode, resolveClassicWrite],
];

for (const [name, resolveMode, resolveWrite] of frontends) {
  // 首次访问（localStorage 无键）且接口未回：不能走自定义内容分支
  // （classic 现在会渲染一个空 div，正文纯白），也不能当作已确认的内置页。
  test(`${name} home holds the first paint instead of rendering an empty custom page`, () => {
    assert.equal(resolveMode({ loaded: false, content: "" }), "pending");
  });

  // 接口确认「站点没有自定义首页」时必须渲染内置落地页。
  test(`${name} home renders the built-in landing once content is known empty`, () => {
    assert.equal(resolveMode({ loaded: true, content: "" }), "builtin");
  });

  // 有自定义内容（Markdown 或 iframe 地址）时渲染自定义分支。
  test(`${name} home renders custom content once it is available`, () => {
    assert.equal(resolveMode({ loaded: true, content: "# hello" }), "custom");
    assert.equal(
      resolveMode({ loaded: true, content: "https://example.com/home" }),
      "custom",
    );
  });

  // 成功但内容为空必须写入空串而不是清掉缓存：否则「没有自定义首页」这种
  // 最常见的配置永远缓存不上，每次访问都要等一个往返才能看到正文。
  test(`${name} home caches an empty response as empty content`, () => {
    assert.equal(resolveWrite(true, ""), "");
  });

  // 成功且有内容时按原样写入。
  test(`${name} home caches a non-empty response`, () => {
    assert.equal(resolveWrite(true, "# hello"), "# hello");
  });

  // 非字符串响应（后端字段缺失或类型漂移）按空内容处理，不能写进缓存原文。
  test(`${name} home treats a non-string payload as empty content`, () => {
    assert.equal(resolveWrite(true, null), "");
    assert.equal(resolveWrite(true, undefined), "");
  });

  // 接口失败不能污染缓存：返回 null 表示不碰存储。
  test(`${name} home leaves the cache untouched when the request failed`, () => {
    assert.equal(resolveWrite(false, ""), null);
    assert.equal(resolveWrite(false, "stale"), null);
  });
}
