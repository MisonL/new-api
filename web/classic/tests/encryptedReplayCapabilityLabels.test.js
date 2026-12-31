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
import { describe, it } from 'node:test';
import assert from 'node:assert/strict';

import {
  CAPABILITY_LABELS,
  CAPABILITY_SOURCE_LABELS,
  OBSERVATION_STATUS_LABELS,
  resolveCapabilityLabel,
  resolveCapabilitySourceLabel,
  resolveObservationStatusLabel,
} from '../src/components/table/channels/modals/encryptedReplayCapabilityLabels.js';

// 枚举原值必须与 dto/channel_settings.go 一致，否则后端新增取值时界面静默显示「未知」。
const CAPABILITY_VALUES = ['supported', 'unsupported', 'unknown'];
const SOURCE_VALUES = [
  'strip_setting',
  'manual_setting',
  'observation',
  'profile',
  'default',
];
const STATUS_VALUES = ['accepted', 'rejected'];

describe('encrypted replay capability labels', () => {
  it('maps every backend enum value to its own label', () => {
    for (const capability of CAPABILITY_VALUES) {
      assert.equal(
        resolveCapabilityLabel({
          encrypted_reasoning_replay: { capability },
        }),
        CAPABILITY_LABELS[capability],
        capability,
      );
      assert.ok(CAPABILITY_LABELS[capability], capability);
    }
    // 三个取值必须各不相同：全映射成同一个词就等于没显示能力结论。
    const distinct = new Set(
      CAPABILITY_VALUES.map((capability) => CAPABILITY_LABELS[capability]),
    );
    assert.equal(distinct.size, CAPABILITY_VALUES.length);
    for (const source of SOURCE_VALUES) {
      assert.ok(
        CAPABILITY_SOURCE_LABELS[source],
        `missing label for source ${source}`,
      );
      assert.notEqual(resolveCapabilitySourceLabel(source), '未知');
    }
    for (const status of STATUS_VALUES) {
      assert.notEqual(resolveObservationStatusLabel(status), '未知');
    }
  });

  it('falls back to unknown instead of rendering raw or empty values', () => {
    assert.equal(resolveCapabilityLabel(undefined), '未知');
    assert.equal(
      resolveCapabilityLabel({
        encrypted_reasoning_replay: { capability: 'new' },
      }),
      '未知',
    );
    assert.equal(resolveCapabilitySourceLabel('brand_new_source'), '未知');
    assert.equal(resolveObservationStatusLabel(''), '未知');
  });
});
