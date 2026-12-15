import { chmodSync, existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { execFileSync } from 'node:child_process';
import { join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { appRoot, readRawRepoVersion, repoRoot } from './sync-version.mjs';
import { parseTarget } from './lib/target.mjs';
import { writeFrontendReleaseMetadata } from './lib/metadata.mjs';

const embeddedWebDirs = [
  { name: 'default', dir: join(repoRoot, 'web', 'default') },
  { name: 'classic', dir: join(repoRoot, 'web', 'classic') },
];

export function targetFromArgs(argv) {
  let raw = process.env.MYGO_TARGET;
  for (let i = 0; i < argv.length; i += 1) {
    const arg = argv[i];
    if (arg === '--target') {
      const value = argv[i + 1];
      if (!value || value.startsWith('-')) {
        throw new Error('--target requires a value');
      }
      raw = value;
      i += 1;
      continue;
    }
    if (arg.startsWith('--target=')) {
      const value = arg.slice('--target='.length);
      if (!value) {
        throw new Error('--target requires a value');
      }
      raw = value;
      continue;
    }
    throw new Error(`unknown argument: ${arg}`);
  }
  if (!raw) {
    const goos = execFileSync('go', ['env', 'GOOS'], { cwd: repoRoot, encoding: 'utf8' }).trim();
    const goarch = execFileSync('go', ['env', 'GOARCH'], { cwd: repoRoot, encoding: 'utf8' }).trim();
    raw = `${goos}/${goarch}`;
  }
  return parseTarget(raw);
}

function buildSidecar() {
  const target = targetFromArgs(process.argv.slice(2));
  const version = readRawRepoVersion();
  const commit = execFileSync('git', ['rev-parse', 'HEAD'], { cwd: repoRoot, encoding: 'utf8' }).trim();
  const buildDate = new Date().toISOString().replace(/\.\d{3}Z$/, 'Z');
  const sourceUrl = process.env.BUILD_SOURCE || 'https://github.com/MisonL/new-api';
  const outputPath = join(
    appRoot,
    'resources',
    `${target.goos}-${target.goarch}`,
    target.executable ? 'new-api.exe' : 'new-api',
  );

  mkdirSync(join(appRoot, 'resources', `${target.goos}-${target.goarch}`), { recursive: true });
  ensureEmbeddedWebDist(version, commit, buildDate);

  execFileSync(
    'go',
    [
      'build',
      '-ldflags',
      [
        '-s -w',
        `-X github.com/QuantumNous/new-api/common.Version=${version}`,
        `-X github.com/QuantumNous/new-api/common.BuildCommit=${commit}`,
        `-X github.com/QuantumNous/new-api/common.BuildDate=${buildDate}`,
        `-X github.com/QuantumNous/new-api/common.BuildSource=${sourceUrl}`,
      ].join(' '),
      '-o',
      outputPath,
      '.',
    ],
    {
      cwd: repoRoot,
      env: {
        ...process.env,
        CGO_ENABLED: '0',
        GOOS: target.goos,
        GOARCH: target.goarch,
      },
      stdio: 'inherit',
    },
  );
  if (!target.executable) {
    chmodSync(outputPath, 0o755);
  }
  console.log(`prepared sidecar for ${target.target}: ${outputPath}`);
}

function ensureEmbeddedWebDist(version, commit, buildDate) {
  for (const { name, dir } of embeddedWebDirs) {
    const distDir = join(dir, 'dist');
    const dirty = frontendHasUncommittedChanges(dir);
    if (
      !shouldBuildEmbeddedWebDist(
        name,
        distDir,
        version,
        commit,
        dirty || frontendWasBuiltDirty(name),
      )
    ) {
      continue;
    }
    execFileSync('bun', ['install', '--backend=copyfile', '--frozen-lockfile'], {
      cwd: dir,
      stdio: 'inherit',
    });
    execFileSync('bun', ['run', 'build'], {
      cwd: dir,
      env: {
        ...process.env,
        DISABLE_ESLINT_PLUGIN: 'true',
        VITE_REACT_APP_VERSION: version,
      },
      stdio: 'inherit',
    });
    // Same product-version gate as the web image and desktop prepare:web:
    // the embedded frontend dist is compiled into the sidecar binary.
    execFileSync('bun', ['scripts/frontend-bundle-versions.mjs', '--only', `web/${name}`], {
      cwd: repoRoot,
      stdio: 'inherit',
    });
    writeFrontendReleaseMetadata({
      frontend: name,
      distDir,
      version,
      buildCommit: commit,
      buildDate,
    });
    markFrontendDirtyState(name, dirty);
  }
}

export function frontendDirtyMarkerPath(name, root = appRoot) {
  return join(root, '.mygo', `frontend-dirty-${name}`);
}

export function frontendWasBuiltDirty(name, root = appRoot) {
  return existsSync(frontendDirtyMarkerPath(name, root));
}

export function markFrontendDirtyState(name, dirty, root = appRoot) {
  const path = frontendDirtyMarkerPath(name, root);
  if (dirty) {
    mkdirSync(join(root, '.mygo'), { recursive: true });
    writeFileSync(path, 'dirty\n');
    return;
  }
  rmSync(path, { force: true });
}

export function frontendHasUncommittedChanges(dir, cwd = repoRoot) {
  const relativeDir = relative(cwd, dir);
  try {
    const status = execFileSync('git', ['status', '--porcelain', '--', relativeDir], {
      cwd,
      encoding: 'utf8',
    }).trim();
    return status !== '';
  } catch {
    return true;
  }
}

export function shouldBuildEmbeddedWebDist(frontend, distDir, version, commit, dirty = false) {
  if (dirty) {
    return true;
  }
  if (!existsSync(join(distDir, 'index.html'))) {
    return true;
  }
  const metadataPath = join(distDir, 'new-api-release.json');
  if (!existsSync(metadataPath)) {
    return true;
  }
  let metadata;
  try {
    metadata = JSON.parse(readFileSync(metadataPath, 'utf8'));
  } catch (err) {
    const message = err instanceof Error ? err.message : String(err);
    console.error(`Rebuilding ${frontend}: failed to parse ${metadataPath}: ${message}`);
    return true;
  }
  return (
    metadata?.app !== 'new-api' ||
    metadata?.frontend !== frontend ||
    metadata?.version !== version ||
    metadata?.build_commit !== commit
  );
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  buildSidecar();
}
