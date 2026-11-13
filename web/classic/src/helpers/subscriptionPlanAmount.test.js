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
import { resolveSubscriptionPlanTotalAmount } from './subscriptionPlanAmount.js';

// 与 getQuotaPerUnit()=500000 的 USD 展示一致。
const displayAmountToQuota = (display) =>
  Math.round(Number(display || 0) * 500000);

describe('classic subscription plan total amount', () => {
  test('keeps the stored quota when the displayed amount is untouched', () => {
    // quota=12345 回填为 0.02469 -> 两位小数 0.02。旧实现按 0.02 回算，
    // 保存后变成 10000；未修改时必须原样提交 12345。
    expect(
      resolveSubscriptionPlanTotalAmount({
        originalQuota: 12345,
        initialDisplayAmount: 0.02,
        submittedDisplayAmount: 0.02,
        displayAmountToQuota,
      }),
    ).toBe(12345);
  });

  test('converts the submitted amount after a real edit', () => {
    expect(
      resolveSubscriptionPlanTotalAmount({
        originalQuota: 12345,
        initialDisplayAmount: 0.02,
        submittedDisplayAmount: 3,
        displayAmountToQuota,
      }),
    ).toBe(1500000);
  });

  test('converts in create mode where no stored quota exists', () => {
    expect(
      resolveSubscriptionPlanTotalAmount({
        originalQuota: null,
        initialDisplayAmount: 0,
        submittedDisplayAmount: 2,
        displayAmountToQuota,
      }),
    ).toBe(1000000);
  });

  test('keeps an explicitly unlimited plan at zero', () => {
    expect(
      resolveSubscriptionPlanTotalAmount({
        originalQuota: 0,
        initialDisplayAmount: 0,
        submittedDisplayAmount: 0,
        displayAmountToQuota,
      }),
    ).toBe(0);
  });
});
