import { execFileSync } from 'node:child_process';
import { appRoot } from './sync-version.mjs';

function run(command, args) {
  execFileSync(command, args, { cwd: appRoot, env: process.env, stdio: 'inherit' });
}

function main() {
  run('node', ['scripts/sync-version.mjs']);
  run('node', ['scripts/check-version-sync.mjs']);
  run('node', ['--test', 'scripts/version-sync.test.mjs', 'scripts/target.test.mjs', 'scripts/metadata.test.mjs', 'scripts/prepare-sidecar.test.mjs']);
  run('go', ['vet', './...']);
  run('go', ['test', './...']);
  run('node', ['scripts/prepare-sidecar.mjs']);
}

main();
