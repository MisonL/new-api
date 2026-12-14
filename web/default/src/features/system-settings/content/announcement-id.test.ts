import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import {
  allocateAnnouncementId,
  readAnnouncementIdWatermark,
  writeAnnouncementIdWatermark,
} from './announcement-id'

describe('allocateAnnouncementId', () => {
  test('returns one past the largest existing id', () => {
    assert.equal(allocateAnnouncementId(0, [3, 1, 2]), 4)
  })

  test('does not reuse the id of a deleted tail entry', () => {
    // 列表原本是 [1,2,3]，删除末尾的 3 之后只剩 [1,2]。旧实现会重新分配 3，
    // 与已删除公告撞号；水位必须保证新 id 仍然大于曾出现过的 3。
    assert.equal(allocateAnnouncementId(3, [1, 2]), 4)
  })

  test('keeps increasing across consecutive allocations', () => {
    let watermark = 0
    const ids: number[] = []
    for (let i = 0; i < 3; i += 1) {
      const next = allocateAnnouncementId(watermark, ids)
      watermark = next
      ids.push(next)
    }
    assert.deepEqual(ids, [1, 2, 3])
    // 删除全部后再次新增，仍然不回退到 1。
    assert.equal(allocateAnnouncementId(watermark, []), 4)
  })

  test('handles an empty list from a fresh watermark', () => {
    assert.equal(allocateAnnouncementId(0, []), 1)
  })
})

function createMemoryStorage(): Pick<Storage, 'getItem' | 'setItem'> {
  const data = new Map<string, string>()
  return {
    getItem: (key) => data.get(key) ?? null,
    setItem: (key, value) => {
      data.set(key, value)
    },
  }
}

describe('announcement id watermark persistence', () => {
  test('watermark survives a reload via storage', () => {
    const storage = createMemoryStorage()
    // 首次会话：分配出 id 3 并持久化。
    writeAnnouncementIdWatermark(3, storage)
    // 模拟刷新：列表只剩 [1,2]，水位仍从 3 继续。
    const restored = readAnnouncementIdWatermark(storage)
    assert.equal(restored, 3)
    assert.equal(allocateAnnouncementId(restored, [1, 2]), 4)
  })

  test('returns 0 when storage is missing or empty', () => {
    assert.equal(readAnnouncementIdWatermark(undefined), 0)
    assert.equal(readAnnouncementIdWatermark(createMemoryStorage()), 0)
  })

  test('ignores a corrupt stored value', () => {
    const storage = createMemoryStorage()
    storage.setItem('announcement-id-watermark', 'not-a-number')
    assert.equal(readAnnouncementIdWatermark(storage), 0)
  })

  test('write is a no-op when storage is unavailable', () => {
    assert.doesNotThrow(() => writeAnnouncementIdWatermark(5, undefined))
  })
})
