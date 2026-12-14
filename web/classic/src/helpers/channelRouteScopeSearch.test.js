/*
Copyright (C) 2025 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/

import { expect, test } from 'bun:test';
import {
  formatScopeWeightPercent,
  scopeWeightState,
  searchRouteScopes,
  summarizeRouteScopes,
} from './channelRouteScopeSearch.js';

function scope(overrides = {}) {
  return {
    id: 'scope-1',
    group: 'default',
    effective_route_model: 'gpt-6.2-sol',
    route_priority: 12,
    total_weight_bps: 10000,
    items: [
      { channel_id: 204, channel_name: 'straitapi-136-gpt', channel_status: 1 },
      { channel_id: 189, channel_name: 'straitapi-847-gpt', channel_status: 1 },
    ],
    ...overrides,
  };
}

test('empty query keeps every scope in server order and reports no truncation', () => {
  const scopes = [scope({ id: 'a' }), scope({ id: 'b' })];
  const result = searchRouteScopes(scopes, '   ');
  expect(result.matches.map((item) => item.id)).toEqual(['a', 'b']);
  expect(result).toMatchObject({ total: 2, truncated: false });
});

test('query matches group, effective model, priority, channel name and channel id', () => {
  const scopes = [
    scope({
      id: 'vip',
      group: 'vip',
      effective_route_model: 'claude-fable-5-1',
      route_priority: 20,
    }),
    scope({
      id: 'default',
      effective_route_model: 'gpt-6.2-sol',
      route_priority: 12,
    }),
    scope({
      id: 'other',
      effective_route_model: 'deepseek-v4',
      route_priority: 3,
      items: [
        { channel_id: 777, channel_name: 'NodeProxy-Azure', channel_status: 1 },
      ],
    }),
  ];
  expect(
    searchRouteScopes(scopes, 'vip').matches.map((item) => item.id),
  ).toEqual(['vip']);
  expect(
    searchRouteScopes(scopes, 'fable').matches.map((item) => item.id),
  ).toEqual(['vip']);
  expect(
    searchRouteScopes(scopes, 'P12').matches.map((item) => item.id),
  ).toEqual(['default']);
  expect(
    searchRouteScopes(scopes, 'nodeproxy').matches.map((item) => item.id),
  ).toEqual(['other']);
  expect(
    searchRouteScopes(scopes, '777').matches.map((item) => item.id),
  ).toEqual(['other']);
});

test('state filter keeps only abnormal or zero-traffic scopes', () => {
  const scopes = [
    scope({ id: 'ok', total_weight_bps: 10000 }),
    scope({ id: 'abnormal', total_weight_bps: 20000 }),
    scope({ id: 'zero', total_weight_bps: 0 }),
    scope({ id: 'missing', total_weight_bps: null }),
  ];
  expect(
    searchRouteScopes(scopes, '', 200, 'abnormal').matches.map((s) => s.id),
  ).toEqual(['abnormal', 'missing']);
  expect(searchRouteScopes(scopes, '', 200, 'abnormal').total).toBe(2);
  expect(
    searchRouteScopes(scopes, '', 200, 'zero').matches.map((s) => s.id),
  ).toEqual(['zero']);
  expect(searchRouteScopes(scopes, '', 200, 'zero').total).toBe(1);
});

test('state filter composes with the text query', () => {
  const scopes = [
    scope({
      id: 'a',
      effective_route_model: 'gpt-6.2-sol',
      total_weight_bps: 20000,
    }),
    scope({
      id: 'b',
      effective_route_model: 'claude-fable-5-1',
      total_weight_bps: 20000,
      items: [
        { channel_id: 301, channel_name: 'NodeProxy-Fable', channel_status: 1 },
      ],
    }),
    scope({
      id: 'c',
      effective_route_model: 'gpt-4o',
      total_weight_bps: 10000,
    }),
  ];
  const result = searchRouteScopes(scopes, 'gpt', 200, 'abnormal');
  expect(result.matches.map((s) => s.id)).toEqual(['a']);
  expect(result.total).toBe(1);
});

test('unknown or empty state filter does not restrict', () => {
  const scopes = [
    scope({ id: 'ok' }),
    scope({ id: 'zero', total_weight_bps: 0 }),
  ];
  expect(searchRouteScopes(scopes, '', 200, '').total).toBe(2);
  expect(searchRouteScopes(scopes, '', 200, 'bogus').total).toBe(2);
});

test('query is case-insensitive on both sides and ignores surrounding spaces', () => {
  const scopes = [
    scope({ group: 'Default', effective_route_model: 'GPT-6.2-Sol' }),
  ];
  expect(searchRouteScopes(scopes, '  gpt-6.2-sol ').matches).toHaveLength(1);
  expect(searchRouteScopes(scopes, 'DEFAULT').matches).toHaveLength(1);
});

test('limit truncates the visible matches while total keeps the full hit count', () => {
  const scopes = Array.from({ length: 5 }, (_value, index) =>
    scope({ id: `s${index}` }),
  );
  const result = searchRouteScopes(scopes, 'gpt', 2);
  expect(result.matches.map((item) => item.id)).toEqual(['s0', 's1']);
  expect(result).toMatchObject({ total: 5, truncated: true });
});

test('missing or malformed scope collections degrade to empty results', () => {
  expect(searchRouteScopes(undefined, 'gpt')).toMatchObject({
    matches: [],
    total: 0,
    truncated: false,
  });
  expect(searchRouteScopes([{ id: 'broken' }], 'gpt').total).toBe(0);
  expect(
    searchRouteScopes([{ ...scope(), items: null }], 'straitapi').matches,
  ).toHaveLength(0);
  expect(
    searchRouteScopes([{ ...scope(), items: null }], 'gpt-6.2-sol').matches,
  ).toHaveLength(1);
});

test('summary counts pools, members, zero-traffic pools and disabled members', () => {
  const scopes = [
    scope({ id: 'live' }),
    scope({
      id: 'dark',
      total_weight_bps: 0,
      items: [{ channel_id: 9, channel_name: 'off', channel_status: 2 }],
    }),
    scope({ id: 'noitems', items: [] }),
  ];
  expect(summarizeRouteScopes(scopes)).toEqual({
    scopeCount: 3,
    memberCount: 3,
    zeroTrafficCount: 1,
    abnormalWeightCount: 0,
    disabledMemberCount: 1,
  });
  expect(summarizeRouteScopes(null)).toEqual({
    scopeCount: 0,
    memberCount: 0,
    zeroTrafficCount: 0,
    abnormalWeightCount: 0,
    disabledMemberCount: 0,
  });
});

test('summary separates non-normal weight totals from zero-traffic pools', () => {
  const scopes = [
    scope({ id: 'ok' }),
    scope({ id: 'zero', total_weight_bps: 0 }),
    scope({ id: 'over', total_weight_bps: 20000 }),
    scope({ id: 'odd', total_weight_bps: 9999 }),
  ];
  expect(summarizeRouteScopes(scopes)).toMatchObject({
    zeroTrafficCount: 1,
    abnormalWeightCount: 2,
  });
});

test('members whose model ability is disabled count as disabled', () => {
  const scopes = [
    scope({
      items: [
        {
          channel_id: 1,
          channel_name: 'status-off',
          channel_status: 2,
          ability_enabled: true,
        },
        {
          channel_id: 2,
          channel_name: 'ability-off',
          channel_status: 1,
          ability_enabled: false,
        },
        {
          channel_id: 3,
          channel_name: 'healthy',
          channel_status: 1,
          ability_enabled: true,
        },
      ],
    }),
  ];
  expect(summarizeRouteScopes(scopes).disabledMemberCount).toBe(2);
});

test('weight state flags zero, non-normalized and healthy totals', () => {
  expect(scopeWeightState(0)).toBe('zero');
  expect(scopeWeightState(10000)).toBe('ok');
  expect(scopeWeightState(9999)).toBe('abnormal');
  expect(scopeWeightState(20000)).toBe('abnormal');
  expect(scopeWeightState(undefined)).toBe('abnormal');
  expect(scopeWeightState('10000')).toBe('ok');
});

test('total weight formatting keeps abnormal totals visible and trims zeros', () => {
  expect(formatScopeWeightPercent(10000)).toBe('100%');
  expect(formatScopeWeightPercent(0)).toBe('0%');
  expect(formatScopeWeightPercent(20000)).toBe('200%');
  expect(formatScopeWeightPercent(1234)).toBe('12.34%');
  expect(formatScopeWeightPercent(1230)).toBe('12.3%');
  expect(formatScopeWeightPercent(undefined)).toBe('-');
});
