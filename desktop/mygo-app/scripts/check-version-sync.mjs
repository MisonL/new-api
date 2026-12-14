import { readMygoVersion, readRepoVersion } from './sync-version.mjs';

const expected = readRepoVersion();
const actual = readMygoVersion();
if (actual !== expected) {
  console.error(`mygo.json version ${JSON.stringify(actual)} does not match VERSION ${JSON.stringify(expected)}`);
  process.exit(1);
}
console.log(`mygo.json version matches VERSION (${expected})`);
