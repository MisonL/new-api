/**
 * An uninitialized instance (status.setup === false) must be sent to /setup.
 * The setup wizard itself is exempt so the redirect cannot loop.
 */
export function shouldRedirectToSetup(
  status: { setup?: boolean } | null | undefined,
  pathname: string
): boolean {
  return status?.setup === false && !pathname.startsWith('/setup')
}
