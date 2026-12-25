# Upstream UI Intake Phase 1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Absorb the first low-coupling upstream UI fixes without changing dashboard data semantics, pricing semantics, Header Profile behavior, or routing contracts.

**Architecture:** Keep `SectionPageLayout.Description` as a compatible composition slot but leave it hidden in the rendered shell. Replace the sidebar header presentation with a system brand component that still uses the existing workspace registry and route-based system settings switch.

**Tech Stack:** React 19, TanStack Router, Radix dropdown menu, Tailwind CSS, Node test runner for static contract tests.

---

## File Structure

- `web/default/src/components/layout/components/section-page-layout.tsx`: keep description slot compatibility and hidden rendering behavior.
- `web/default/src/components/layout/components/workspace-switcher.tsx`: refactor exported component to a system brand presentation while preserving workspace switching.
- `web/default/src/components/layout/components/app-sidebar.tsx`: update import and component usage.
- `web/tests/defaultLayoutContracts.test.mjs`: add static regression tests for hidden page description and sidebar brand naming.

## Task 1: Section Page Layout Description Contract

**Files:**
- Test: `web/tests/defaultLayoutContracts.test.mjs`
- Verify: `web/default/src/components/layout/components/section-page-layout.tsx`

- [ ] **Step 1: Write the failing test**

Create `web/tests/defaultLayoutContracts.test.mjs` with a test that reads `section-page-layout.tsx` and asserts:

```js
assert.match(source, /function SectionPageLayoutDescription\(_props: SlotProps\) \{\n  return null\n\}/)
assert.doesNotMatch(source, /let description: ReactNode = null/)
assert.doesNotMatch(source, /SectionPageLayoutDescription\)[\s\S]*description = child\.props\.children/)
```

- [ ] **Step 2: Run test to verify it fails if the contract is missing**

Run: `node --test web/tests/defaultLayoutContracts.test.mjs`

Expected before implementation in a non-compliant tree: FAIL because description is collected or rendered.

- [ ] **Step 3: Keep implementation minimal**

No production change is needed if `SectionPageLayoutDescription` already returns `null` and `SectionPageLayout` does not collect a `description` local.

- [ ] **Step 4: Run test to verify it passes**

Run: `node --test web/tests/defaultLayoutContracts.test.mjs`

Expected: PASS.

## Task 2: System Brand Sidebar Header

**Files:**
- Modify: `web/default/src/components/layout/components/workspace-switcher.tsx`
- Modify: `web/default/src/components/layout/components/app-sidebar.tsx`
- Test: `web/tests/defaultLayoutContracts.test.mjs`

- [ ] **Step 1: Extend the failing test**

Add assertions that require `workspace-switcher.tsx` to export `SystemBrand`, use `SystemBrandProps`, avoid the visible label `Workspaces`, and keep navigation to `/system-settings/general` and `/dashboard`.

```js
assert.match(source, /export function SystemBrand\(/)
assert.match(source, /type SystemBrandProps = \{/)
assert.doesNotMatch(source, /export function WorkspaceSwitcher\(/)
assert.doesNotMatch(source, /t\('Workspaces'\)/)
assert.match(source, /navigate\(\{ to: '\/system-settings\/general' \}\)/)
assert.match(source, /navigate\(\{ to: '\/dashboard' \}\)/)
```

Add an assertion that `app-sidebar.tsx` imports and renders `SystemBrand`.

- [ ] **Step 2: Run test to verify it fails**

Run: `node --test web/tests/defaultLayoutContracts.test.mjs`

Expected: FAIL because the current component is still named `WorkspaceSwitcher`.

- [ ] **Step 3: Implement minimal production change**

Rename `WorkspaceSwitcherProps` to `SystemBrandProps`, export `SystemBrand`, update comments and locals from workspace button wording to brand wording, change the dropdown label to `System`, and update `app-sidebar.tsx` import and usage.

- [ ] **Step 4: Run focused tests**

Run: `node --test web/tests/defaultLayoutContracts.test.mjs`

Expected: PASS.

## Task 3: Verification

**Files:**
- Verify changed files only.

- [ ] **Step 1: Run frontend lint**

Run: `cd web/default && bun run lint`

Expected: exit code 0.

- [ ] **Step 2: Run frontend build**

Run: `cd web/default && bun run build`

Expected: exit code 0.

- [ ] **Step 3: Inspect diff scope**

Run: `git diff --name-only`

Expected: only the spec, plan, focused layout files, and focused test file are changed.
