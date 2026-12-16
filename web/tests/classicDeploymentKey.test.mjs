import assert from "node:assert/strict";
import test from "node:test";

import { generateDeploymentKey } from "../classic/src/helpers/deploymentKey.js";

// 创建 Ollama 部署时会自动生成 OLLAMA_API_KEY 并写进部署的环境变量，
// 也就是一个真正对外的凭据。它必须来自密码学安全随机源：原先的
// Math.random() 降级路径可预测（CodeQL js/insecure-randomness），
// 拿到安全随机源失败时宁可报错，也不能静默发一把弱密钥。

test("generates a prefixed hex key from the secure random source", () => {
  const key = generateDeploymentKey();
  assert.match(key, /^ionet-[0-9a-f]{48}$/);
});

test("accepts a custom prefix", () => {
  const key = generateDeploymentKey("custom-");
  assert.match(key, /^custom-[0-9a-f]{48}$/);
});

test("produces distinct keys across calls", () => {
  const first = generateDeploymentKey();
  const second = generateDeploymentKey();
  assert.notEqual(first, second);
});

test("never falls back to Math.random", () => {
  const originalRandom = Math.random;
  Math.random = () => {
    throw new Error("Math.random must not be used to build a deployment key");
  };
  try {
    const key = generateDeploymentKey();
    assert.match(key, /^ionet-[0-9a-f]{48}$/);
  } finally {
    Math.random = originalRandom;
  }
});

test("fails loudly when no secure random source is available", () => {
  // Node 把 globalThis.crypto 定义成只读 getter，必须用属性描述符替换再还原。
  const originalDescriptor = Object.getOwnPropertyDescriptor(globalThis, "crypto");
  try {
    Object.defineProperty(globalThis, "crypto", {
      value: undefined,
      configurable: true,
      writable: true,
    });
    assert.throws(() => generateDeploymentKey(), /secure random source/i);
  } finally {
    if (originalDescriptor) {
      Object.defineProperty(globalThis, "crypto", originalDescriptor);
    }
  }
});
