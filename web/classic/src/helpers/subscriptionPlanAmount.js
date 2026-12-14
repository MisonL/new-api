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

// classic 管理端的套餐总额度以展示货币编辑：回填时换算成展示金额并保留
// 两位小数，提交时再换回原生额度。展示精度远粗于额度粒度
// （quota_per_unit=500000 时 0.01 展示金额等于 5000 额度），未修改的字段
// 往返一次就会丢尾数：quota=12345 回填 0.02，保存后变 10000。
// 展示金额与回填值一致即视为管理员未修改，直接提交库里的原始额度；只有
// 金额真正变化时才按当前展示值换算。
export function resolveSubscriptionPlanTotalAmount({
  originalQuota,
  initialDisplayAmount,
  submittedDisplayAmount,
  displayAmountToQuota,
}) {
  const submitted = Number(submittedDisplayAmount || 0);
  if (
    originalQuota !== null &&
    originalQuota !== undefined &&
    Number.isFinite(submitted) &&
    submitted === initialDisplayAmount
  ) {
    return originalQuota;
  }
  return displayAmountToQuota(submitted);
}
