// CHANGELOG 结构工具的回归测试。
// 夹具同时铺设 CHANGELOG.md 与 VERSION：版本交叉校验只有两者同时在才算测到；
// cutRelease 的每条断言都以"结果还能通过 check"收口，避免只比对字符串。

import test from "node:test";
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

import {
  compareSemver,
  cutRelease,
  parseChangelog,
  renderNotes,
  validateChangelog,
} from "./changelog.mjs";

const script = resolve(dirname(fileURLToPath(import.meta.url)), "changelog.mjs");

const FOOTER = `[Unreleased]: https://github.com/MisonL/new-api/compare/v1.2.0...HEAD
[1.2.0]: https://github.com/MisonL/new-api/tree/v1.2.0
[1.1.0]: https://github.com/MisonL/new-api/tree/v1.1.0`;

const UNRELEASED_BLOCK = `## [Unreleased]

### Added

- 待发布条目`;
const RELEASED_BLOCK = `## [1.2.0] - 2026-12-01

### Added

- 新功能

### Fixed

- 修复问题`;

function validText(overrides = {}) {
  const sections = {
    unreleased: UNRELEASED_BLOCK,
    released: RELEASED_BLOCK,
    older: `## [1.1.0] - 2026-11-01

### Changed

- 调整行为`,
    ...overrides,
  };
  return `# Changelog

本项目的变更记录维护在本文件中。

${sections.unreleased}

${sections.released}

${sections.older}

${FOOTER}
`;
}

function makeFixture(text, { version = "v1.2.0" } = {}) {
  const root = mkdtempSync(join(tmpdir(), "new-api-changelog-"));
  writeFileSync(join(root, "VERSION"), `${version}\n`);
  writeFileSync(join(root, "CHANGELOG.md"), text);
  return root;
}

function runCli(root, ...args) {
  return spawnSync(process.execPath, [script, ...args, "--root", root], {
    encoding: "utf8",
  });
}

test("parseChangelog reads sections, dates, categories and ignores fenced headings", () => {
  const text = validText({
    older: `## [1.1.0] - 2026-11-01

### Changed

- 调整行为

\`\`\`md
## [9.9.9] - 2026-01-01
### Added
- 文档里的示例，不是真章节
\`\`\``,
  });
  const parsed = parseChangelog(text);
  assert.equal(parsed.title, "# Changelog");
  assert.deepEqual(
    parsed.sections.map((section) => (section.isUnreleased ? "Unreleased" : section.version.semver)),
    ["Unreleased", "1.2.0", "1.1.0"],
  );
  assert.equal(parsed.sections[1].date, "2026-12-01");
  assert.deepEqual(
    parsed.sections[1].categories.map((category) => category.name),
    ["Added", "Fixed"],
  );
});

test("compareSemver orders releases above prereleases and prereleases lexically", () => {
  assert.equal(compareSemver("1.2.0", "1.1.9"), 1);
  assert.equal(compareSemver("2.0.0-beta.1", "2.0.0"), -1);
  assert.equal(compareSemver("1.0.0-beta.2", "1.0.0-beta.10"), -1);
  assert.equal(compareSemver("1.0.0-beta", "1.0.0-beta.1"), -1);
  assert.equal(compareSemver("1.0.0-rc.1", "1.0.0-beta.10"), 1);
  assert.equal(compareSemver("v1.2.3", "1.2.3"), 0);
});

test("validateChangelog accepts a well-formed changelog consistent with VERSION", () => {
  const root = makeFixture(validText());
  try {
    const { errors, latest, unreleased } = validateChangelog(readFileSync(join(root, "CHANGELOG.md"), "utf8"), {
      root,
    });
    assert.deepEqual(errors, []);
    assert.equal(latest.version.semver, "1.2.0");
    assert.equal(unreleased.isUnreleased, true);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("validateChangelog reports each structural violation with its line", () => {
  const cases = [
    {
      // 原来的用例把 released 段替换成它自己，扰动是空操作，实际测的是
      // “缺少 Unreleased 段”。这里真的把已发布段排到 Unreleased 之前。
      name: "Unreleased not first",
      text: validText({ unreleased: RELEASED_BLOCK, released: UNRELEASED_BLOCK }),
      pattern: /Unreleased section must be the first section/,
    },
    {
      name: "title only",
      text: "# Changelog\n",
      pattern: /missing Unreleased section/,
    },
    {
      name: "duplicate version",
      text: validText().replace(
        "## [1.1.0] - 2026-11-01",
        "## [1.2.0] - 2026-11-01",
      ),
      pattern: /duplicate version 1\.2\.0/,
    },
    {
      name: "ascending order",
      text: validText().replace("## [1.1.0] - 2026-11-01", "## [1.3.0] - 2026-11-01"),
      pattern: /descending order/,
    },
    {
      name: "missing date",
      text: validText().replace("## [1.2.0] - 2026-12-01", "## [1.2.0]"),
      pattern: /missing a release date/,
    },
    {
      name: "impossible date",
      text: validText().replace("2026-12-01", "2026-02-30"),
      pattern: /invalid release date/,
    },
    {
      name: "unknown category",
      text: validText().replace("### Fixed", "### Misc"),
      pattern: /unknown category "Misc"/,
    },
    {
      name: "content outside category",
      text: validText().replace("### Added\n\n- 新功能", "- 没有分组的条目"),
      pattern: /content must live under a "### " category/,
    },
    {
      name: "non-list entry",
      text: validText().replace("- 新功能", "新增了一个功能"),
      pattern: /must be list items/,
    },
    {
      name: "empty released section",
      text: validText({
        older: `## [1.1.0] - 2026-11-01

### Changed`,
      }),
      pattern: /1\.1\.0 section has no entries/,
    },
    {
      name: "Unreleased with a date",
      text: validText().replace("## [Unreleased]", "## [Unreleased] - 2026-12-01"),
      pattern: /Unreleased section must not carry a date/,
    },
    {
      name: "VERSION drift",
      text: validText(),
      version: "v1.3.0",
      pattern: /VERSION is v1\.3\.0/,
    },
  ];
  for (const item of cases) {
    const root = makeFixture(item.text, { version: item.version ?? "v1.2.0" });
    try {
      const { errors } = validateChangelog(readFileSync(join(root, "CHANGELOG.md"), "utf8"), { root });
      assert.ok(
        errors.some((error) => item.pattern.test(error)),
        `${item.name}: expected ${item.pattern}, got ${JSON.stringify(errors)}`,
      );
    } finally {
      rmSync(root, { recursive: true, force: true });
    }
  }
});

test("validateChangelog requires Unreleased to precede every release", () => {
  const reordered = validText().replace(
    /## \[Unreleased\][\s\S]*?\n\n(## \[1\.2\.0\][\s\S]*?)\n\n(## \[1\.1\.0\][\s\S]*?)\n\n(\[Unreleased\]:[^\n]*\n\[1\.2\.0\]:[^\n]*\n)/,
    (match, released, older, footer) =>
      `${released}\n\n${older}\n\n## [Unreleased]\n\n### Added\n\n- 待发布条目\n\n${footer}`,
  );
  const root = makeFixture(reordered);
  try {
    const { errors } = validateChangelog(readFileSync(join(root, "CHANGELOG.md"), "utf8"), { root });
    assert.ok(errors.some((error) => /Unreleased section must be the first section/.test(error)));
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("renderNotes returns one section without footer link definitions", () => {
  const { found, notes } = renderNotes(validText(), "1.2.0");
  assert.equal(found, true);
  assert.match(notes, /^## \[1\.2\.0\] - 2026-12-01/);
  assert.match(notes, /- 新功能/);
  assert.doesNotMatch(notes, /1\.1\.0/);
  assert.doesNotMatch(notes, /\[Unreleased\]:/);
  assert.equal(renderNotes(validText(), "9.9.9").found, false);
});

test("cutRelease archives Unreleased, keeps it first and updates footer links", () => {
  const { text, warnings } = cutRelease(validText(), "1.3.0", "2026-12-14");
  assert.deepEqual(warnings, []);
  const parsed = parseChangelog(text);
  assert.deepEqual(
    parsed.sections.map((section) => (section.isUnreleased ? "Unreleased" : section.version.semver)),
    ["Unreleased", "1.3.0", "1.2.0", "1.1.0"],
  );
  assert.equal(parsed.sections[1].date, "2026-12-14");
  assert.match(text, /- 待发布条目/);
  assert.match(text, /\[Unreleased\]: https:\/\/github\.com\/MisonL\/new-api\/compare\/v1\.3\.0\.\.\.HEAD/);
  assert.match(text, /\[1\.3\.0\]: https:\/\/github\.com\/MisonL\/new-api\/tree\/v1\.3\.0/);

  const root = makeFixture(text, { version: "v1.3.0" });
  try {
    const { errors } = validateChangelog(text, { root });
    assert.deepEqual(errors, []);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("cutRelease leaves an unrecognized footer alone and says so", () => {
  const text = validText().replace(
    /\[Unreleased\]: [^\n]+/,
    "[Unreleased]: https://example.com/diff",
  );
  const { text: next, warnings } = cutRelease(text, "1.3.0", "2026-12-14");
  assert.equal(warnings.length, 1);
  assert.match(next, /\[Unreleased\]: https:\/\/example\.com\/diff/);
  assert.doesNotMatch(next, /\[1\.3\.0\]:/);
});

test("cutRelease rejects bad dates and a missing Unreleased section", () => {
  assert.throws(() => cutRelease(validText(), "1.3.0", "2026-2-1"), /YYYY-MM-DD/);
  assert.throws(() => cutRelease(validText(), "1.3.0", "2026-02-30"), /YYYY-MM-DD/);
  const withoutUnreleased = validText({ unreleased: "" }).replace(/\n{3,}/g, "\n\n");
  assert.throws(() => cutRelease(withoutUnreleased, "1.3.0", "2026-12-14"), /missing Unreleased/);
});

test("CLI check exits 1 on violations and 0 on a clean changelog", () => {
  const broken = makeFixture(validText().replace("### Fixed", "### Misc"));
  try {
    const failed = runCli(broken, "check");
    assert.equal(failed.status, 1);
    assert.match(failed.stderr, /unknown category "Misc"/);
  } finally {
    rmSync(broken, { recursive: true, force: true });
  }

  const clean = makeFixture(validText());
  try {
    const passed = runCli(clean, "check");
    assert.equal(passed.status, 0);
    assert.match(passed.stdout, /newest released section: 1\.2\.0 \(2026-12-01\)/);
  } finally {
    rmSync(clean, { recursive: true, force: true });
  }
});

test("CLI check --release enforces the preconditions for cutting a release", () => {
  const ready = makeFixture(validText(), { version: "v1.3.0" });
  try {
    const ok = runCli(ready, "check", "--release", "1.3.0");
    assert.equal(ok.status, 0);
    assert.match(ok.stdout, /ready to release 1\.3\.0/);

    const stale = runCli(ready, "check", "--release", "1.2.0");
    assert.equal(stale.status, 1);
    assert.match(stale.stderr, /release 1\.2\.0 already exists/);
  } finally {
    rmSync(ready, { recursive: true, force: true });
  }

  const emptyUnreleased = makeFixture(
    validText({ unreleased: "## [Unreleased]" }),
    { version: "v1.3.0" },
  );
  try {
    const result = runCli(emptyUnreleased, "check", "--release", "1.3.0");
    assert.equal(result.status, 1);
    assert.match(result.stderr, /Unreleased section has no entries/);
  } finally {
    rmSync(emptyUnreleased, { recursive: true, force: true });
  }

  const versionDrift = makeFixture(validText(), { version: "v1.2.0" });
  try {
    const result = runCli(versionDrift, "check", "--release", "1.3.0");
    assert.equal(result.status, 1);
    assert.match(result.stderr, /VERSION is v1\.2\.0 but the release version is 1\.3\.0/);
  } finally {
    rmSync(versionDrift, { recursive: true, force: true });
  }
});

test("CLI notes prints the release body and fails for unknown versions", () => {
  const root = makeFixture(validText());
  try {
    const found = runCli(root, "notes", "1.2.0");
    assert.equal(found.status, 0);
    assert.match(found.stdout, /^## \[1\.2\.0\] - 2026-12-01/);
    assert.match(found.stdout, /- 新功能/);

    const missing = runCli(root, "notes", "9.9.9");
    assert.equal(missing.status, 1);
    assert.match(missing.stderr, /no section for 9\.9\.9/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI release --dry-run validates without writing", () => {
  const root = makeFixture(validText(), { version: "v1.3.0" });
  try {
    const before = readFileSync(join(root, "CHANGELOG.md"), "utf8");
    const result = runCli(root, "release", "1.3.0", "2026-12-14", "--dry-run");
    assert.equal(result.status, 0);
    assert.match(result.stdout, /dry run, nothing written/);
    assert.equal(readFileSync(join(root, "CHANGELOG.md"), "utf8"), before);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI release writes the section and the result passes check", () => {
  const root = makeFixture(validText(), { version: "v1.3.0" });
  try {
    const result = runCli(root, "release", "1.3.0", "2026-12-14");
    assert.equal(result.status, 0);
    assert.match(result.stdout, /cut CHANGELOG\.md section 1\.3\.0 - 2026-12-14/);

    const check = runCli(root, "check");
    assert.equal(check.status, 0);
    const notes = runCli(root, "notes", "1.3.0");
    assert.equal(notes.status, 0);
    assert.match(notes.stdout, /- 待发布条目/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});

test("CLI release refuses when VERSION was not bumped first", () => {
  const root = makeFixture(validText(), { version: "v1.2.0" });
  try {
    const result = runCli(root, "release", "1.3.0", "2026-12-14");
    assert.equal(result.status, 1);
    assert.match(result.stderr, /run scripts\/version\.mjs set 1\.3\.0 first/);
    assert.doesNotMatch(readFileSync(join(root, "CHANGELOG.md"), "utf8"), /## \[1\.3\.0\]/);
  } finally {
    rmSync(root, { recursive: true, force: true });
  }
});