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

import { describe, expect, test } from 'bun:test';
import {
  adjustRouteWeights,
  adjustRouteWeightsWithReason,
  equalizeRouteWeights,
  formatRouteWeightPercent,
  parseRouteWeightPercent,
  ROUTE_WEIGHT_TOTAL_BPS,
  routeDraftMatchesServer,
} from './channelRouteWeight.js';

describe('classic channel route weights', () => {
  test('parses and formats percentage values without floating point drift', () => {
    expect(parseRouteWeightPercent('12.34')).toBe(1234);
    expect(parseRouteWeightPercent('100.01')).toBeNull();
    expect(formatRouteWeightPercent(1234)).toBe('12.34');
  });

  test('redistributes unlocked weights while preserving the total', () => {
    const result = adjustRouteWeights(
      [5000, 3000, 2000],
      0,
      7000,
      'equal_adjust',
      [false, true, false],
    );
    expect(result).toEqual([7000, 3000, 0]);
    expect(result.reduce((sum, value) => sum + value, 0)).toBe(
      ROUTE_WEIGHT_TOTAL_BPS,
    );
  });

  test('rejects edits that would require changing locked rows', () => {
    expect(
      adjustRouteWeights([5000, 5000], 0, 6000, 'equal_adjust', [false, true]),
    ).toBeNull();
  });
});

describe('classic channel route weight adjustment reasons', () => {
  test('reports success with the redistributed values', () => {
    const result = adjustRouteWeightsWithReason(
      [5000, 3000, 2000],
      0,
      7000,
      'equal_adjust',
      [false, true, false],
    );
    expect(result.ok).toBe(true);
    expect(result.result).toEqual([7000, 3000, 0]);
  });

  test('names the single-channel case instead of blaming locks', () => {
    const result = adjustRouteWeightsWithReason([10000], 0, 6000);
    expect(result.ok).toBe(false);
    expect(result.reason).toBe('single_channel');
  });

  test('names locked siblings when every other row is locked', () => {
    const result = adjustRouteWeightsWithReason(
      [5000, 5000],
      0,
      6000,
      'equal_adjust',
      [false, true],
    );
    expect(result.ok).toBe(false);
    expect(result.reason).toBe('locked_others');
  });

  test('names insufficient capacity separately from locks', () => {
    const result = adjustRouteWeightsWithReason(
      [5000, 3000, 2000],
      0,
      9000,
      'equal_adjust',
      [false, true, false],
    );
    expect(result.ok).toBe(false);
    expect(result.reason).toBe('insufficient_capacity');
  });

  test('names invalid input and keeps the wrapper null-compatible', () => {
    expect(adjustRouteWeightsWithReason([10000, 10000], 0, 6000).reason).toBe(
      'invalid',
    );
    expect(adjustRouteWeightsWithReason([5000, 5000], 0, 10001).reason).toBe(
      'invalid',
    );
    expect(
      adjustRouteWeights([5000, 3000, 2000], 0, 7000, 'equal_adjust', [
        false,
        true,
        false,
      ]),
    ).toEqual([7000, 3000, 0]);
    expect(adjustRouteWeights([10000], 0, 6000)).toBeNull();
  });
});

describe('classic channel route equalize', () => {
  test('equalizes a scope whose weights do not sum to 100% yet', () => {
    const result = equalizeRouteWeights([10000, 10000]);
    expect(result).toEqual([5000, 5000]);
    expect(result.reduce((sum, value) => sum + value, 0)).toBe(
      ROUTE_WEIGHT_TOTAL_BPS,
    );
  });

  test('distributes the rounding remainder deterministically', () => {
    expect(equalizeRouteWeights([0, 0, 0])).toEqual([3334, 3333, 3333]);
  });

  test('keeps locked rows untouched and splits the rest', () => {
    expect(
      equalizeRouteWeights([4000, 3000, 3000], [true, false, false]),
    ).toEqual([4000, 3000, 3000]);
    expect(
      equalizeRouteWeights([6000, 10000, 0], [true, false, false]),
    ).toEqual([6000, 2000, 2000]);
  });

  test('rejects impossible splits instead of guessing', () => {
    expect(equalizeRouteWeights([12000, 0], [true, false])).toBeNull();
    expect(equalizeRouteWeights([10000, 0], [true, true])).toBeNull();
    expect(equalizeRouteWeights([10000], [true, false])).toBeNull();
    expect(equalizeRouteWeights([])).toBeNull();
  });
});

describe('classic channel route draft comparison', () => {
  const items = [
    { channel_id: 1, route_weight_bps: 5000 },
    { channel_id: 2, route_weight_bps: 5000 },
  ];

  test('treats formatting differences as equal to the persisted values', () => {
    expect(
      routeDraftMatchesServer(items, { 1: '50.0', 2: '50.00' }, 11, 11),
    ).toBe(true);
    expect(routeDraftMatchesServer(items, { 1: '50', 2: '50' }, '11', 11)).toBe(
      true,
    );
  });

  test('flags real differences, missing values and invalid input', () => {
    expect(routeDraftMatchesServer(items, { 1: '60', 2: '40' }, 11, 11)).toBe(
      false,
    );
    expect(routeDraftMatchesServer(items, { 1: '50' }, 11, 11)).toBe(false);
    expect(routeDraftMatchesServer(items, { 1: '', 2: '100' }, 11, 11)).toBe(
      false,
    );
    expect(
      routeDraftMatchesServer(items, { 1: '100.01', 2: '0' }, 11, 11),
    ).toBe(false);
  });

  test('flags a pending priority edit or a cleared priority input', () => {
    expect(routeDraftMatchesServer(items, { 1: '50', 2: '50' }, 10, 11)).toBe(
      false,
    );
    expect(routeDraftMatchesServer(items, { 1: '50', 2: '50' }, '', 0)).toBe(
      false,
    );
  });

  test('handles zero-weight and unnormalized persisted items', () => {
    expect(
      routeDraftMatchesServer(
        [{ channel_id: 1, route_weight_bps: 0 }],
        { 1: '0' },
        0,
        0,
      ),
    ).toBe(true);
    expect(
      routeDraftMatchesServer(
        [
          { channel_id: 1, route_weight_bps: 10000 },
          { channel_id: 2, route_weight_bps: 10000 },
        ],
        { 1: '100', 2: '100' },
        12,
        12,
      ),
    ).toBe(true);
  });
});
