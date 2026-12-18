package search

import (
	"container/list"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// 进程内跨请求缓存（移植 dsh，M9 多租户适配，§3.9.6）。
//
// 边界：LRU 上限 50 条、按用户隔离、默认关闭、不落盘。缓存与冷却都是进程级
// 全局状态，多副本部署各自独立；一个租户的命中会占用其他租户的淘汰名额，这是
// 已接受的多租户边界（与 dsh 相同），不按用户配额。

const cacheCapacity = 50

// minimumFallbackTTL 是回退条目 TTL 的下限：配置 cache_ttl_minutes=1 时，
// 1/5 只有 12 秒，仍需保证正数。
const minimumFallbackTTL = time.Second

type cacheEntry struct {
	key       string
	response  Response
	expiresAt time.Time
}

type responseCache struct {
	mu       sync.Mutex
	capacity int
	order    *list.List // 前端为最近使用
	items    map[string]*list.Element
	now      func() time.Time
}

func newResponseCache(capacity int) *responseCache {
	if capacity <= 0 {
		capacity = cacheCapacity
	}
	return &responseCache{
		capacity: capacity,
		order:    list.New(),
		items:    make(map[string]*list.Element, capacity),
		now:      func() time.Time { return chainNow() },
	}
}

// get 返回缓存副本。调用方拿到的 Results/SeenIn 都是新切片，改不出缓存污染。
func (c *responseCache) get(key string) (Response, bool) {
	if key == "" {
		return Response{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	element, ok := c.items[key]
	if !ok {
		return Response{}, false
	}
	entry := element.Value.(*cacheEntry)
	if !c.now().Before(entry.expiresAt) {
		c.order.Remove(element)
		delete(c.items, key)
		return Response{}, false
	}
	c.order.MoveToFront(element)
	return cloneResponse(entry.response), true
}

// put 只缓存成功结果。ttl<=0 表示不缓存。
func (c *responseCache) put(key string, response Response, ttl time.Duration) {
	if key == "" || ttl <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if element, ok := c.items[key]; ok {
		c.order.MoveToFront(element)
		element.Value.(*cacheEntry).response = cloneResponse(response)
		element.Value.(*cacheEntry).expiresAt = c.now().Add(ttl)
		return
	}
	entry := &cacheEntry{key: key, response: cloneResponse(response), expiresAt: c.now().Add(ttl)}
	c.items[key] = c.order.PushFront(entry)
	for c.order.Len() > c.capacity {
		oldest := c.order.Back()
		if oldest == nil {
			return
		}
		c.order.Remove(oldest)
		delete(c.items, oldest.Value.(*cacheEntry).key)
	}
}

func (c *responseCache) len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.items)
}

func (c *responseCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	c.items = make(map[string]*list.Element, c.capacity)
}

func cloneResponse(response Response) Response {
	cloned := response
	if response.Results != nil {
		cloned.Results = make([]Result, len(response.Results))
		for i, result := range response.Results {
			cloned.Results[i] = result
			if result.SeenIn != nil {
				cloned.Results[i].SeenIn = append([]string(nil), result.SeenIn...)
			}
		}
	}
	return cloned
}

// buildCacheKey 生成缓存键：用户 ID、query、max_results、time_range 原始值、
// language、排序后的 allowed/blocked domains、实际首选 engine、显式 engines、
// 排序后的 disabled 与链顺序。CacheScope 为空时返回空串（禁用缓存，不把空串
// 当成共享租户）。
func buildCacheKey(req ChainRequest, query string, opt Options, preferred string, chain []string, disabled []string) string {
	scope := strings.TrimSpace(req.CacheScope)
	if scope == "" {
		return ""
	}
	parts := []string{
		"user=" + scope,
		"q=" + strings.TrimSpace(query),
		"n=" + strconv.Itoa(opt.MaxResults),
		"tr=" + strings.TrimSpace(opt.TimeRange),
		"lang=" + strings.TrimSpace(opt.Language),
		"allowed=" + joinSorted(opt.AllowedDomains),
		"blocked=" + joinSorted(opt.BlockedDomains),
		"preferred=" + preferred,
		"engines=" + joinList(req.Engines),
		"disabled=" + joinSorted(disabled),
		"chain=" + joinList(chain),
	}
	return strings.Join(parts, "|")
}

func joinSorted(list []string) string {
	if len(list) == 0 {
		return ""
	}
	values := make([]string, 0, len(list))
	for _, item := range list {
		if trimmed := strings.ToLower(strings.TrimSpace(item)); trimmed != "" {
			values = append(values, trimmed)
		}
	}
	sort.Strings(values)
	return strings.Join(values, ",")
}

func joinList(items []string) string {
	values := make([]string, 0, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			values = append(values, normalizeProviderID(trimmed))
		}
	}
	return strings.Join(values, ",")
}
