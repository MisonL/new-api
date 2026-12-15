export const supportedTargets = ['darwin/amd64', 'darwin/arm64', 'linux/amd64', 'linux/arm64', 'windows/amd64', 'windows/arm64'];

export function parseTarget(raw) {
  const value = String(raw ?? '').trim();
  if (!supportedTargets.includes(value)) {
    throw new Error(`unsupported target ${JSON.stringify(raw)}; expected one of ${supportedTargets.join(', ')}`);
  }
  const [goos, goarch] = value.split('/');
  return { target: value, goos, goarch, executable: goos === 'windows' };
}
