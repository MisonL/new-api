#!/usr/bin/env node
// CHANGELOG 结构与发布记录工具。
//
// 遵循 Keep a Changelog 的章节结构：一个 Unreleased 章节在前，其后是按版本号
// 严格递减的已发布章节，每个已发布章节带 `YYYY-MM-DD` 日期，条目只允许出现在
// 六个标准分组下。版本号与根目录 VERSION 保持一致。
//
// 用法:
//   node scripts/changelog.mjs check [--release <version>] [--root <dir>]
//   node scripts/changelog.mjs notes <version> [--root <dir>]
//   node scripts/changelog.mjs release <version> <date> [--dry-run] [--root <dir>]

import { existsSync, readFileSync, writeFileSync } from 'node:fs';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import { parseVersion, readVersion, repoRoot } from './version.mjs';

const here = dirname(fileURLToPath(import.meta.url));
export const CHANGELOG_FILE = 'CHANGELOG.md';
export const CATEGORIES = ['Added', 'Changed', 'Deprecated', 'Removed', 'Fixed', 'Security'];

const TITLE = '# Changelog';
const SECTION_RE = /^##\s+\[([^\]]+)\](?:\s+-\s+(\S+))?\s*$/;
const CATEGORY_RE = /^###\s+(\S.*?)\s*$/;
const LINK_REF_RE = /^\[[^\]]+\]:\s+\S+/;
const FENCE_RE = /^\s*(`{3,}|~{3,})/;
const ENTRY_RE = /^- |^\s+\S/;
const UNRELEASED = 'unreleased';

export function parseChangelog(text) {
  const lines = text.split('\n');
  const sections = [];
  let current = null;
  let fence = null;

  const closeSection = (endIndex) => {
    if (!current) {
      return;
    }
    current.endIndex = endIndex;
    sections.push(current);
    current = null;
  };

  for (let index = 0; index < lines.length; index += 1) {
    const line = lines[index];
    const fenceMatch = FENCE_RE.exec(line);
    if (fenceMatch) {
      const marker = fenceMatch[1][0];
      if (fence === null) {
        fence = marker;
      } else if (marker === fence) {
        fence = null;
      }
      continue;
    }
    if (fence !== null) {
      continue;
    }

    const sectionMatch = SECTION_RE.exec(line);
    if (sectionMatch) {
      closeSection(index);
      const rawVersion = sectionMatch[1].trim();
      const isUnreleased = rawVersion.toLowerCase() === UNRELEASED;
      current = {
        heading: line.trim(),
        headingIndex: index,
        rawVersion,
        isUnreleased,
        version: isUnreleased ? null : safeSemver(rawVersion),
        date: sectionMatch[2] ?? null,
        endIndex: lines.length,
        categories: [],
        outsideCategory: [],
      };
      continue;
    }

    if (/^##\s/.test(line)) {
      closeSection(index);
      sections.push({ malformedHeading: line.trim(), headingIndex: index });
      continue;
    }

    if (!current || current.malformedHeading) {
      continue;
    }

    const categoryMatch = CATEGORY_RE.exec(line);
    if (categoryMatch) {
      current.categories.push({
        name: categoryMatch[1],
        lineIndex: index,
        entries: [],
      });
      continue;
    }

    if (line.trim() === '' || LINK_REF_RE.test(line)) {
      continue;
    }

    const category = current.categories[current.categories.length - 1];
    if (category) {
      category.entries.push({ lineIndex: index, text: line });
    } else {
      current.outsideCategory.push({ lineIndex: index, text: line });
    }
  }

  closeSection(lines.length);

  return { title: (lines[0] ?? '').trim(), lines, sections };
}

function safeSemver(raw) {
  try {
    return parseVersion(raw, CHANGELOG_FILE);
  } catch {
    return null;
  }
}

export function compareSemver(left, right) {
  const a = typeof left === 'string' ? parseVersion(left) : left;
  const b = typeof right === 'string' ? parseVersion(right) : right;
  for (const key of ['major', 'minor', 'patch']) {
    if (a[key] !== b[key]) {
      return a[key] < b[key] ? -1 : 1;
    }
  }
  if (a.pre === b.pre) {
    return 0;
  }
  if (a.pre === '') {
    return 1;
  }
  if (b.pre === '') {
    return -1;
  }
  const leftParts = a.pre.split('.');
  const rightParts = b.pre.split('.');
  const shared = Math.min(leftParts.length, rightParts.length);
  for (let index = 0; index < shared; index += 1) {
    const x = leftParts[index];
    const y = rightParts[index];
    if (x === y) {
      continue;
    }
    const xNumeric = /^\d+$/.test(x);
    const yNumeric = /^\d+$/.test(y);
    if (xNumeric && yNumeric) {
      return Number(x) < Number(y) ? -1 : 1;
    }
    if (xNumeric !== yNumeric) {
      return xNumeric ? -1 : 1;
    }
    return x < y ? -1 : 1;
  }
  if (leftParts.length === rightParts.length) {
    return 0;
  }
  return leftParts.length < rightParts.length ? -1 : 1;
}

function isValidDate(value) {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value ?? '');
  if (!match) {
    return false;
  }
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const parsed = new Date(Date.UTC(year, month - 1, day));
  return (
    parsed.getUTCFullYear() === year &&
    parsed.getUTCMonth() === month - 1 &&
    parsed.getUTCDate() === day
  );
}

function releasedSections(parsed) {
  return parsed.sections.filter((section) => !section.malformedHeading && !section.isUnreleased);
}

export function validateChangelog(text, options = {}) {
  const { root = repoRoot, releaseVersion = null } = options;
  const parsed = parseChangelog(text);
  const errors = [];

  if (parsed.title !== TITLE) {
    errors.push(`first line must be "${TITLE}", got ${JSON.stringify(parsed.title)}`);
  }

  let unreleased = null;
  const seen = new Map();
  const released = [];
  let previous = null;

  for (const section of parsed.sections) {
    if (section.malformedHeading) {
      errors.push(`line ${section.headingIndex + 1}: unrecognized section heading ${JSON.stringify(section.malformedHeading)}`);
      continue;
    }
    if (section.isUnreleased) {
      if (unreleased) {
        errors.push(`line ${section.headingIndex + 1}: duplicate Unreleased section`);
        continue;
      }
      unreleased = section;
      if (section.date) {
        errors.push(`line ${section.headingIndex + 1}: Unreleased section must not carry a date`);
      }
      continue;
    }
    if (!section.version) {
      errors.push(`line ${section.headingIndex + 1}: ${JSON.stringify(section.rawVersion)} is not a semver version`);
      continue;
    }
    const key = section.version.semver;
    if (seen.has(key)) {
      errors.push(`line ${section.headingIndex + 1}: duplicate version ${key} (first at line ${seen.get(key) + 1})`);
      continue;
    }
    seen.set(key, section.headingIndex);
    released.push(section);
    if (previous && compareSemver(previous.version, section.version) <= 0) {
      errors.push(
        `line ${section.headingIndex + 1}: released sections must be in descending order, ${previous.version.semver} is followed by ${key}`,
      );
    }
    previous = section;
  }

  if (!unreleased) {
    errors.push('missing Unreleased section');
  }
  if (unreleased && parsed.sections[0] !== unreleased) {
    errors.push('Unreleased section must be the first section');
  }

  for (const section of released) {
    const label = section.version.semver;
    if (!section.date) {
      errors.push(`line ${section.headingIndex + 1}: ${label} is missing a release date`);
    } else if (!isValidDate(section.date)) {
      errors.push(`line ${section.headingIndex + 1}: ${label} has invalid release date ${JSON.stringify(section.date)}`);
    }
    validateSectionBody(section, label, errors, { requireEntries: true });
  }
  if (unreleased) {
    validateSectionBody(unreleased, 'Unreleased', errors, { requireEntries: false });
  }

  const latest = released[0] ?? null;

  let versionFile = null;
  if (root) {
    if (!existsSync(resolve(root, 'VERSION'))) {
      errors.push('missing VERSION file, cannot cross-check release versions');
    } else {
      versionFile = readVersion(root);
      // 常规检查要求 VERSION 与最新已发布章节一致；--release 预检处于
      // "VERSION 已升、章节未切" 的正常中间态，只要求 VERSION 等于目标版本。
      if (releaseVersion === null && latest && compareSemver(latest.version, versionFile) !== 0) {
        errors.push(
          `VERSION is ${versionFile.raw} but the newest released changelog section is ${latest.version.semver}; bump VERSION or cut the matching changelog section`,
        );
      }
    }
  }

  if (releaseVersion !== null && releaseVersion !== undefined) {
    const target = parseVersion(releaseVersion, '--release');
    if (seen.has(target.semver)) {
      errors.push(`release ${target.semver} already exists in ${CHANGELOG_FILE}`);
    }
    if (!unreleased) {
      errors.push(`cannot release ${target.semver}: missing Unreleased section`);
    } else if (!hasEntries(unreleased)) {
      errors.push(`cannot release ${target.semver}: Unreleased section has no entries`);
    }
    if (latest && compareSemver(latest.version, target) >= 0) {
      errors.push(
        `release ${target.semver} must be greater than the newest released version ${latest.version.semver}`,
      );
    }
    if (versionFile && compareSemver(versionFile, target) !== 0) {
      errors.push(
        `VERSION is ${versionFile.raw} but the release version is ${target.semver}; run scripts/version.mjs set ${target.semver} first`,
      );
    }
  }

  return { parsed, errors, unreleased, latest };
}

function hasEntries(section) {
  return section.categories.some((category) =>
    category.entries.some((entry) => entry.text.trim() !== ''),
  );
}

function validateSectionBody(section, label, errors, { requireEntries }) {
  const names = new Set();
  for (const category of section.categories) {
    if (!CATEGORIES.includes(category.name)) {
      errors.push(
        `line ${category.lineIndex + 1}: unknown category "${category.name}" in ${label}; expected one of ${CATEGORIES.join(', ')}`,
      );
    }
    if (names.has(category.name)) {
      errors.push(`line ${category.lineIndex + 1}: duplicate category "${category.name}" in ${label}`);
    }
    names.add(category.name);
    for (const entry of category.entries) {
      if (entry.text.trim() !== '' && !ENTRY_RE.test(entry.text)) {
        errors.push(
          `line ${entry.lineIndex + 1}: ${label} entries must be list items starting with "- "`,
        );
      }
    }
  }
  for (const item of section.outsideCategory) {
    errors.push(`line ${item.lineIndex + 1}: ${label} content must live under a "### " category`);
  }
  if (requireEntries && !hasEntries(section)) {
    errors.push(`${label} section has no entries`);
  }
}

export function renderNotes(text, version) {
  const parsed = parseChangelog(text);
  const target = parseVersion(version, 'version');
  const section = parsed.sections.find(
    (item) => !item.malformedHeading && !item.isUnreleased && item.version?.semver === target.semver,
  );
  if (!section) {
    return { found: false, notes: '' };
  }
  const body = parsed.lines
    .slice(section.headingIndex, section.endIndex)
    .filter((line) => !LINK_REF_RE.test(line))
    .join('\n')
    .replace(/\s+$/, '');
  return { found: true, notes: body };
}

const FOOTER_UNRELEASED_RE = /^\[Unreleased\]:\s+(\S+?)\/compare\/\S+?\.\.\.HEAD\s*$/;

export function cutRelease(text, version, date) {
  const target = parseVersion(version, 'version');
  if (!isValidDate(date)) {
    throw new Error(`release date must be YYYY-MM-DD, got ${JSON.stringify(date)}`);
  }
  const parsed = parseChangelog(text);
  const unreleased = parsed.sections.find((item) => item.isUnreleased);
  if (!unreleased) {
    throw new Error('missing Unreleased section');
  }

  const lines = [...parsed.lines];
  const headingIndex = unreleased.headingIndex;
  lines.splice(headingIndex, 1, '## [Unreleased]', '', `## [${target.semver}] - ${date}`);

  const warnings = [];
  const footerStart = findFooterStart(lines);
  if (footerStart !== -1) {
    const footer = lines.slice(footerStart);
    const unreleasedRefIndex = footer.findIndex((line) => FOOTER_UNRELEASED_RE.test(line));
    if (unreleasedRefIndex === -1) {
      warnings.push('footer link definitions do not follow the "[Unreleased]: <repo>/compare/...HEAD" shape; left untouched');
    } else {
      const base = FOOTER_UNRELEASED_RE.exec(footer[unreleasedRefIndex])[1];
      footer[unreleasedRefIndex] = `[Unreleased]: ${base}/compare/v${target.semver}...HEAD`;
      footer.splice(unreleasedRefIndex + 1, 0, `[${target.semver}]: ${base}/tree/v${target.semver}`);
      lines.splice(footerStart, lines.length - footerStart, ...footer);
    }
  }

  return { text: lines.join('\n'), warnings };
}

function findFooterStart(lines) {
  let index = lines.length - 1;
  while (index >= 0 && lines[index].trim() === '') {
    index -= 1;
  }
  let end = index;
  let sawLink = false;
  while (index >= 0) {
    const line = lines[index];
    if (line.trim() === '') {
      index -= 1;
      continue;
    }
    if (LINK_REF_RE.test(line)) {
      sawLink = true;
      index -= 1;
      continue;
    }
    break;
  }
  if (!sawLink) {
    return -1;
  }
  return index + 1;
}

function readChangelog(root) {
  const path = resolve(root, CHANGELOG_FILE);
  if (!existsSync(path)) {
    throw new Error(`missing ${CHANGELOG_FILE} at ${path}`);
  }
  return { path, text: readFileSync(path, 'utf8') };
}

function printUsage() {
  console.error(`usage:
  node scripts/changelog.mjs check [--release <version>] [--root <dir>]
  node scripts/changelog.mjs notes <version> [--root <dir>]
  node scripts/changelog.mjs release <version> <date> [--dry-run] [--root <dir>]`);
}

function extractOptions(argv) {
  const rest = [];
  let root = repoRoot;
  let dryRun = false;
  for (let index = 0; index < argv.length; index += 1) {
    const token = argv[index];
    if (token === '--root') {
      const value = argv[index + 1];
      if (!value) {
        throw new Error('--root requires a directory argument');
      }
      root = resolve(value);
      index += 1;
      continue;
    }
    if (token === '--dry-run') {
      dryRun = true;
      continue;
    }
    rest.push(token);
  }
  return { root, dryRun, rest };
}

function runCheck(rest, root) {
  let releaseVersion = null;
  const positional = [];
  for (let index = 0; index < rest.length; index += 1) {
    if (rest[index] === '--release') {
      releaseVersion = rest[index + 1];
      if (!releaseVersion) {
        throw new Error('--release requires a version argument');
      }
      index += 1;
      continue;
    }
    positional.push(rest[index]);
  }
  if (positional.length > 0) {
    printUsage();
    return 2;
  }
  const { text } = readChangelog(root);
  const { errors, unreleased, latest } = validateChangelog(text, { root, releaseVersion });
  if (latest) {
    console.log(`newest released section: ${latest.version.semver} (${latest.date ?? 'no date'})`);
  }
  console.log(`Unreleased section: ${unreleased ? (hasEntries(unreleased) ? 'has entries' : 'empty') : 'missing'}`);
  if (errors.length === 0) {
    console.log(`${CHANGELOG_FILE} structure is valid${releaseVersion ? ` and ready to release ${releaseVersion}` : ''}`);
    return 0;
  }
  for (const error of errors) {
    console.error(error);
  }
  return 1;
}

function runNotes(rest, root) {
  if (rest.length !== 1) {
    printUsage();
    return 2;
  }
  const { text } = readChangelog(root);
  const { found, notes } = renderNotes(text, rest[0]);
  if (!found) {
    console.error(`${CHANGELOG_FILE}: no section for ${rest[0]}`);
    return 1;
  }
  console.log(notes);
  return 0;
}

function runRelease(rest, root, dryRun) {
  if (rest.length !== 2) {
    printUsage();
    return 2;
  }
  const [version, date] = rest;
  const { path, text } = readChangelog(root);
  const validation = validateChangelog(text, { root, releaseVersion: version });
  if (validation.errors.length > 0) {
    for (const error of validation.errors) {
      console.error(error);
    }
    return 1;
  }
  const { text: next, warnings } = cutRelease(text, version, date);
  for (const warning of warnings) {
    console.error(`warning: ${warning}`);
  }
  const recheck = validateChangelog(next, { root });
  if (recheck.errors.length > 0) {
    for (const error of recheck.errors) {
      console.error(`resulting ${CHANGELOG_FILE} would be invalid: ${error}`);
    }
    return 1;
  }
  const target = parseVersion(version, 'version');
  if (dryRun) {
    console.log(`would cut ${CHANGELOG_FILE} section ${target.semver} - ${date} (dry run, nothing written)`);
    return 0;
  }
  writeFileSync(path, next, 'utf8');
  console.log(`cut ${CHANGELOG_FILE} section ${target.semver} - ${date}`);
  return 0;
}

function main(rawArgv) {
  const { root, dryRun, rest } = extractOptions(rawArgv);
  const [command, ...args] = rest;
  switch (command) {
    case 'check':
      return runCheck(args, root);
    case 'notes':
      return runNotes(args, root);
    case 'release':
      return runRelease(args, root, dryRun);
    case undefined:
    case '-h':
    case '--help':
      printUsage();
      return command === undefined ? 2 : 0;
    default:
      printUsage();
      return 2;
  }
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try {
    process.exitCode = main(process.argv.slice(2));
  } catch (error) {
    console.error(`changelog: ${error.message}`);
    process.exitCode = 1;
  }
}