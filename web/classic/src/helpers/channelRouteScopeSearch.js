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

export function searchRouteScopes(
  scopes,
  query,
  limit = 200,
  stateFilter = '',
) {
  const list = Array.isArray(scopes) ? scopes : [];
  const needle = String(query ?? '')
    .trim()
    .toLowerCase();
  // The summary bar advertises how many pools are abnormal or starved of
  // traffic; the filter turns that count into a reachable list. An unknown
  // state must not silently restrict the view.
  const stateScoped =
    stateFilter === 'abnormal' || stateFilter === 'zero'
      ? list.filter(
          (scope) => scopeWeightState(scope.total_weight_bps) === stateFilter,
        )
      : list;
  if (!needle) {
    return {
      matches: stateScoped.slice(0, limit),
      total: stateScoped.length,
      truncated: stateScoped.length > limit,
    };
  }
  const matched = stateScoped.filter((scope) =>
    scopeHaystack(scope).includes(needle),
  );
  return {
    matches: matched.slice(0, limit),
    total: matched.length,
    truncated: matched.length > limit,
  };
}

export const ROUTE_SCOPE_NORMAL_WEIGHT_BPS = 10000;

// Totals shown in the scope lists are not capped at 100%: abnormal pools such
// as 200% must stay readable so the warning tag next to them makes sense.
export function formatScopeWeightPercent(totalWeightBps) {
  const total = Number(totalWeightBps);
  if (!Number.isFinite(total)) return '-';
  return `${(total / 100).toFixed(2).replace(/\.?0+$/, '')}%`;
}

// A scope whose total is not exactly 100% silently changes which channels can
// receive traffic, so both the list rows and the aggregate tags grade it the
// same way the workbench does.
export function scopeWeightState(totalWeightBps) {
  if (totalWeightBps === undefined || totalWeightBps === null) {
    return 'abnormal';
  }
  const total = Number(totalWeightBps);
  if (!Number.isFinite(total)) return 'abnormal';
  if (total === 0) return 'zero';
  if (total === ROUTE_SCOPE_NORMAL_WEIGHT_BPS) return 'ok';
  return 'abnormal';
}

export function summarizeRouteScopes(scopes) {
  const list = Array.isArray(scopes) ? scopes : [];
  let memberCount = 0;
  let disabledMemberCount = 0;
  let zeroTrafficCount = 0;
  let abnormalWeightCount = 0;
  for (const scope of list) {
    const state = scopeWeightState(scope.total_weight_bps);
    if (state === 'zero') zeroTrafficCount += 1;
    if (state === 'abnormal') abnormalWeightCount += 1;
    for (const item of scope.items || []) {
      memberCount += 1;
      if (item.channel_status !== 1 || item.ability_enabled === false) {
        disabledMemberCount += 1;
      }
    }
  }
  return {
    scopeCount: list.length,
    memberCount,
    zeroTrafficCount,
    abnormalWeightCount,
    disabledMemberCount,
  };
}
