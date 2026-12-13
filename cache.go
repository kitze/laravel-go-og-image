package ogimage

import (
	"bytes"
	"container/list"
	"sync"
	"time"
)

type cacheEntry struct {
	key       string
	value     []byte
	expiresAt time.Time
}

type lruCache struct {
	mu       sync.Mutex
	capacity int
	ttl      time.Duration
	now      func() time.Time
	ll       *list.List
	items    map[string]*list.Element
}

func newLRUCache(capacity int, ttl time.Duration) *lruCache {
	if capacity <= 0 {
		capacity = DefaultCacheCapacity
	}
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return &lruCache{
		capacity: capacity,
		ttl:      ttl,
		now:      time.Now,
		ll:       list.New(),
		items:    make(map[string]*list.Element, capacity),
	}
}

func (c *lruCache) nowTime() time.Time {
	if c.now != nil {
		return c.now()
	}
	return time.Now()
}

func (c *lruCache) purgeExpiredLocked(now time.Time) {
	for key, elem := range c.items {
		entry := elem.Value.(*cacheEntry)
		if !now.Before(entry.expiresAt) {
			c.ll.Remove(elem)
			delete(c.items, key)
		}
	}
}

func (c *lruCache) Get(key string) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	elem, ok := c.items[key]
	if !ok {
		return nil, false
	}
	entry := elem.Value.(*cacheEntry)
	if !c.nowTime().Before(entry.expiresAt) {
		c.ll.Remove(elem)
		delete(c.items, key)
		return nil, false
	}
	c.ll.MoveToFront(elem)
	return bytes.Clone(entry.value), true
}

func (c *lruCache) Set(key string, value []byte) {
	if c == nil || c.capacity <= 0 {
		return
	}
	copied := bytes.Clone(value)
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowTime()
	exp := now.Add(c.ttl)

	if elem, ok := c.items[key]; ok {
		c.ll.MoveToFront(elem)
		entry := elem.Value.(*cacheEntry)
		entry.value = copied
		entry.expiresAt = exp
		return
	}

	elem := c.ll.PushFront(&cacheEntry{key: key, value: copied, expiresAt: exp})
	c.items[key] = elem
	if c.ll.Len() > c.capacity {
		c.purgeExpiredLocked(now)
	}
	for c.ll.Len() > c.capacity {
		back := c.ll.Back()
		if back == nil {
			break
		}
		evicted := back.Value.(*cacheEntry)
		delete(c.items, evicted.key)
		c.ll.Remove(back)
	}
}

func (c *lruCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.ll.Init()
	clear(c.items)
	c.mu.Unlock()
}

func (c *lruCache) Len() int {
	if c == nil {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.purgeExpiredLocked(c.nowTime())
	return c.ll.Len()
}
