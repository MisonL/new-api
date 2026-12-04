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

// A deployment can expose close to a thousand route pools because a scope is
// one (group, effective route model, priority) combination. Rendering that list
// flat is unusable, so filtering and aggregation stay here as pure functions
// the overview bar and the workbench share.

function scopeHaystack(scope) {
  const parts = [
    scope.group,
    scope.effective_route_model,
    `p${scope.route_priority}`,
    scope.route_priority,
  ];
  for (const item of scope.items || []) {
    parts.push(item.channel_name, `#${item.channel_id}`, item.channel_id);
  }
  return parts
    .filter((part) => part !== undefined && part !== null)
    .join(' ')
    .toLowerCase();
}

export function searchRouteScopes(scopes, query, limit = 200) {
  const list = Array.isArray(scopes) ? scopes : [];
  const needle = String(query ?? '')
    .trim()
    .toLowerCase();
  if (!needle) {
    return {
      matches: list.slice(0, limit),
      total: list.length,
      truncated: list.length > limit,
    };
  }
  const matched = list.filter((scope) => scopeHaystack(scope).includes(needle));
  return {
    matches: matched.slice(0, limit),
    total: matched.length,
    truncated: matched.length > limit,
  };
}

export function summarizeRouteScopes(scopes) {
  const list = Array.isArray(scopes) ? scopes : [];
  let memberCount = 0;
  let disabledMemberCount = 0;
  let zeroTrafficCount = 0;
  for (const scope of list) {
    if (Number(scope.total_weight_bps) === 0) zeroTrafficCount += 1;
    for (const item of scope.items || []) {
      memberCount += 1;
      if (item.channel_status !== 1) disabledMemberCount += 1;
    }
  }
  return {
    scopeCount: list.length,
    memberCount,
    zeroTrafficCount,
    disabledMemberCount,
  };
}
