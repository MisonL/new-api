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
    disabledMemberCount: 1,
  });
  expect(summarizeRouteScopes(null)).toEqual({
    scopeCount: 0,
    memberCount: 0,
    zeroTrafficCount: 0,
    disabledMemberCount: 0,
  });
});
