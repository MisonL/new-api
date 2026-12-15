import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { appRoot, readMygoVersion, readRepoVersion } from './sync-version.mjs';

const expected = readRepoVersion();

const mismatches = [];
const mygoVersion = readMygoVersion();
if (mygoVersion !== expected) {
  mismatches.push(`mygo.json version ${JSON.stringify(mygoVersion)} does not match VERSION ${JSON.stringify(expected)}`);
}
const packageVersion = JSON.parse(readFileSync(join(appRoot, 'package.json'), 'utf8')).version;
if (packageVersion !== expected) {
  mismatches.push(`package.json version ${JSON.stringify(packageVersion)} does not match VERSION ${JSON.stringify(expected)}`);
}
if (mismatches.length > 0) {
  for (const mismatch of mismatches) {
    console.error(mismatch);
  }
  process.exit(1);
}
console.log(`mygo.json and package.json versions match VERSION (${expected})`);
