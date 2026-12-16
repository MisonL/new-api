import test from "node:test";
import assert from "node:assert/strict";

import {
  clearCachedHomePageContent as clearDefault,
  HOME_PAGE_CONTENT_STORAGE_KEY as defaultKey,
  readCachedHomePageContent as readDefault,
  writeCachedHomePageContent as writeDefault,
} from "../default/src/features/home/lib/home-page-content-cache.ts";
import {
  clearCachedHomePageContent as clearClassic,
  HOME_PAGE_CONTENT_STORAGE_KEY as classicKey,
  readCachedHomePageContent as readClassic,
  writeCachedHomePageContent as writeClassic,
} from "../classic/src/helpers/homePageContent.js";

function makeStorage() {
  const values = new Map();
  return {
    getItem: (key) => (values.has(key) ? values.get(key) : null),
    setItem: (key, value) => {
      values.set(key, String(value));
    },
    removeItem: (key) => {
      values.delete(key);
    },
  };
}

const variants = [
  ["default", {
    key: defaultKey,
    read: readDefault,
    write: writeDefault,
    clear: clearDefault,
  }],
  ["classic", {
    key: classicKey,
    read: readClassic,
    write: writeClassic,
    clear: clearClassic,
  }],
];

for (const [name, helpers] of variants) {
  test(`${name} home cache distinguishes missing from empty content`, () => {
    const storage = makeStorage();
    assert.equal(helpers.key, "home_page_content");
    assert.deepEqual(helpers.read(storage), { found: false, content: "" });

    helpers.write("", storage);
    assert.deepEqual(helpers.read(storage), { found: true, content: "" });

    helpers.write("https://example.com/home", storage);
    assert.deepEqual(helpers.read(storage), {
      found: true,
      content: "https://example.com/home",
    });

    helpers.clear(storage);
    assert.deepEqual(helpers.read(storage), { found: false, content: "" });
  });

  test(`${name} home cache tolerates disabled storage`, () => {
    const broken = {
      getItem: () => {
        throw new Error("storage disabled");
      },
      setItem: () => {
        throw new Error("storage disabled");
      },
      removeItem: () => {
        throw new Error("storage disabled");
      },
    };
    assert.deepEqual(helpers.read(broken), { found: false, content: "" });
    assert.doesNotThrow(() => helpers.write("content", broken));
    assert.doesNotThrow(() => helpers.clear(broken));
    assert.deepEqual(helpers.read(null), { found: false, content: "" });
  });
}
