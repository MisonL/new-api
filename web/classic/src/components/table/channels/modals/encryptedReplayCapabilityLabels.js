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
// 加密推理回放能力的三个枚举（capability / source / observation.status）后端返回的是
// 枚举原值，见 dto/channel_settings.go 的 ResponsesEncryptedReasoningReplayCapability*、
// ResponsesEncryptedReplayResolutionSource*、ResponsesEncryptedReplayObservationStatus*。
// 直接铺到界面上就是英文原文，与 classic 其余界面文案不一致，所以这里按值映射成
// 可翻译的中文源文案，调用方再交给 t()。单独成模块是为了能被 node --test 直接加载：
// EditChannelModal.jsx 本身依赖 JSX 与运行时上下文，不适合被测试直接 import。

export const CAPABILITY_LABELS = {
  supported: '支持',
  unsupported: '不支持',
  unknown: '未知',
};

export const CAPABILITY_SOURCE_LABELS = {
  strip_setting: '手动清理开关',
  manual_setting: '手动能力设置',
  observation: '观测调用证据',
  profile: '上游配置',
  default: '渠道类型默认',
};

export const OBSERVATION_STATUS_LABELS = {
  accepted: '已接受',
  rejected: '已拒绝',
};

// 未知或缺失一律落到「未知」：面板不得因为后端加了新枚举就渲染成 undefined。
export const resolveCapabilityLabel = (data) =>
  CAPABILITY_LABELS[data?.encrypted_reasoning_replay?.capability] ||
  CAPABILITY_LABELS.unknown;

export const resolveCapabilitySourceLabel = (source) =>
  CAPABILITY_SOURCE_LABELS[source] || CAPABILITY_LABELS.unknown;

export const resolveObservationStatusLabel = (status) =>
  OBSERVATION_STATUS_LABELS[status] || CAPABILITY_LABELS.unknown;
