/**
 * 公告本地 id 分配。
 *
 * 公告以 JSON 数组存进 console_setting.announcements，数组元素自带 id。前端
 * 已读状态按 `id:<n>` 记录（src/hooks/use-notifications.ts），因此同一条公告
 * 重新出现时不会被再次提示。
 *
 * 旧实现用「现有最大 id + 1」生成新 id：删除末尾条目后再新增，新公告会拿到
 * 刚被删除条目的 id。若该 id 此前已被读过（旧公告曾出现在通知里、用户展开过
 * 公告标签页），新公告会被判定为已读，未读计数少一条且没有任何提示。
 *
 * 改为维护一个只升不降的水位：新 id 同时大于水位与当前所有 id。
 */
export function allocateAnnouncementId(
  watermark: number,
  existingIds: number[]
): number {
  let max = watermark
  for (const id of existingIds) {
    if (id > max) max = id
  }
  return max + 1
}
