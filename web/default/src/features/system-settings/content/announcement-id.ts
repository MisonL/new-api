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
 * 改为维护一个只升不降的水位：新 id 同时大于水位与当前所有 id。水位写入
 * localStorage，页面重载后仍从上次分配处继续；否则重载后水位会回落到「当前
 * 列表最大值」，已删除条目的 id 依旧可能被重新分配。
 */

const WATERMARK_STORAGE_KEY = 'announcement-id-watermark'

type WatermarkStorage = Pick<Storage, 'getItem' | 'setItem'>

function defaultStorage(): WatermarkStorage | undefined {
  try {
    if (typeof window !== 'undefined' && window.localStorage) {
      return window.localStorage
    }
  } catch {
    // 隐私模式或存储被禁用时访问 localStorage 会抛错，退回仅内存水位。
  }
  return undefined
}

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

/** 读取上次分配的水位；存储不可用或内容非法时返回 0。 */
export function readAnnouncementIdWatermark(
  storage: WatermarkStorage | undefined = defaultStorage()
): number {
  if (!storage) return 0
  try {
    const raw = storage.getItem(WATERMARK_STORAGE_KEY)
    if (!raw) return 0
    const parsed = Number(raw)
    return Number.isFinite(parsed) && parsed > 0 ? Math.floor(parsed) : 0
  } catch {
    return 0
  }
}

/** 持久化水位；存储不可用时静默跳过，不影响本次会话内的分配。 */
export function writeAnnouncementIdWatermark(
  watermark: number,
  storage: WatermarkStorage | undefined = defaultStorage()
): void {
  if (!storage) return
  try {
    storage.setItem(WATERMARK_STORAGE_KEY, String(watermark))
  } catch {
    // 配额写满或隐私模式：仅内存水位仍然保证本次会话内不重复。
  }
}
