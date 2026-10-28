// Package cache keeps answers worth reusing (model answers, plans): in memory, bounded, and on
// disk so they survive a restart.
package cache

import (
	"container/list"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

type entry struct {
	key, value string
}

type Cache struct {
	mu    sync.Mutex
	max   int
	order *list.List
	items map[string]*list.Element
	dir   string // "" = memory only
	Hits  int
	Miss  int
}

// New keeps up to max entries in memory; dir (optional) keeps every entry on disk too.
func New(max int, dir string) *Cache {
	if dir != "" {
		os.MkdirAll(dir, 0o755)
	}
	return &Cache{max: max, order: list.New(), items: map[string]*list.Element{}, dir: dir}
}

// Key hashes its parts into a cache key.
func Key(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])
}

func (c *Cache) Get(key string) (string, bool) {
	if c == nil {
		return "", false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[key]; ok {
		c.order.MoveToFront(el)
		c.Hits++
		return el.Value.(*entry).value, true
	}
	if c.dir != "" {
		if b, err := os.ReadFile(filepath.Join(c.dir, key)); err == nil {
			c.put(key, string(b))
			c.Hits++
			return string(b), true
		}
	}
	c.Miss++
	return "", false
}

func (c *Cache) Put(key, value string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.put(key, value)
	if c.dir != "" {
		os.WriteFile(filepath.Join(c.dir, key), []byte(value), 0o644)
	}
}

func (c *Cache) put(key, value string) {
	if el, ok := c.items[key]; ok {
		el.Value.(*entry).value = value
		c.order.MoveToFront(el)
		return
	}
	c.items[key] = c.order.PushFront(&entry{key, value})
	for c.order.Len() > c.max {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.items, last.Value.(*entry).key)
	}
}

func (c *Cache) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.order.Len()
}
