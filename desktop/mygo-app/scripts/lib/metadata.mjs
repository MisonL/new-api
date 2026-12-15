import { randomBytes } from 'node:crypto';
import { existsSync, renameSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';

const RELEASE_FIELD = /^[-A-Za-z0-9._:@/+~]*$/;

function validateReleaseField(name, value) {
  if (!RELEASE_FIELD.test(value)) {
    throw new Error(
      `invalid ${name}: only release-safe ASCII characters are allowed (${JSON.stringify(value)})`,
    );
  }
}

export function writeFrontendReleaseMetadata({
  frontend,
  distDir,
  version,
  buildCommit = 'unknown',
  buildDate = 'unknown',
}) {
  if (frontend !== 'default' && frontend !== 'classic') {
    throw new Error(`invalid frontend: ${frontend}`);
  }
  if (!existsSync(distDir) || !statSync(distDir).isDirectory()) {
    throw new Error(`missing dist directory for ${frontend}: ${distDir}`);
  }
  validateReleaseField('version', version);
  validateReleaseField('build commit', buildCommit);
  validateReleaseField('build date', buildDate);

  const metadataPath = join(distDir, 'new-api-release.json');
  const tmpPath = `${metadataPath}.tmp.${process.pid}.${randomBytes(4).toString('hex')}`;
  const payload = {
    schema: 1,
    app: 'new-api',
    frontend,
    version,
    build_commit: buildCommit,
    build_date: buildDate,
  };
  try {
    writeFileSync(tmpPath, `${JSON.stringify(payload, null, 2)}\n`, 'utf8');
    renameSync(tmpPath, metadataPath);
  } catch (err) {
    rmSync(tmpPath, { force: true });
    const message = err instanceof Error ? err.message : String(err);
    throw new Error(`failed to write frontend release metadata for ${frontend}: ${message}`);
  }
  return metadataPath;
}
