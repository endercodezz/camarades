package app

import (
	"context"
	"log"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"camarades/internal/adapter/postgres"
)

// maxConcurrent is the number of simultaneous requests per personal key. A
// coding agent runs several subtasks at once and names the session in parallel.
const maxConcurrent = 8

type concurrency struct {
	sync.Mutex
	keys map[int]int
}

func (c *concurrency) take(id int) bool {
	c.Lock()
	defer c.Unlock()
	if c.keys == nil {
		c.keys = make(map[int]int)
	}
	if c.keys[id] >= maxConcurrent {
		return false
	}
	c.keys[id]++
	return true
}
func (c *concurrency) release(id int) {
	c.Lock()
	defer c.Unlock()
	c.keys[id]--
	if c.keys[id] == 0 {
		delete(c.keys, id)
	}
}

// Fixed one-minute windows with bounded memory. Once maxSources keys are known,
// new ones share a common budget for the rest of the minute: a flood of
// addresses slows newcomers down but does not lock all of them out.
type windows[K comparable] struct {
	sync.Mutex
	minute   int64
	counts   map[K]int
	overflow int
}

const (
	maxSources     = 16384
	overflowBudget = 600
)

func (l *windows[K]) allow(key K, limit int, now time.Time) bool {
	l.Lock()
	defer l.Unlock()
	if m := now.Unix() / 60; l.counts == nil || l.minute != m {
		l.minute = m
		l.counts = make(map[K]int)
		l.overflow = 0
	}
	if l.counts[key] >= limit {
		return false
	}
	if l.counts[key] == 0 && len(l.counts) >= maxSources {
		l.overflow++
		return l.overflow <= overflowBudget
	}
	l.counts[key]++
	return true
}

// Trust exactly one proxy hop. It must replace XFF or append its peer last.
func clientIP(r *http.Request, trusted netip.Prefix) string {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return "unknown"
	}
	ip := peer.Addr().Unmap()
	if trusted.Contains(ip) {
		raw := r.Header.Get("X-Real-IP")
		if values := r.Header.Values("X-Forwarded-For"); len(values) > 0 {
			last := values[len(values)-1]
			raw = last[strings.LastIndexByte(last, ',')+1:]
		}
		if addr, err := netip.ParseAddr(strings.TrimSpace(raw)); err == nil && addr.Zone() == "" {
			ip = addr.Unmap()
		}
	}
	if ip.Is6() {
		return netip.PrefixFrom(ip, 64).Masked().String()
	}
	return ip.String()
}

// Cleanup runs each batch in its own short transaction using existing indexes.
func Cleanup(ctx context.Context, db *postgres.DB) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		cleanupBatch(ctx, db)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func cleanupBatch(ctx context.Context, db *postgres.DB) {
	for _, query := range []string{
		`DELETE FROM sessions WHERE digest IN (SELECT digest FROM sessions WHERE expires<=now() ORDER BY expires LIMIT 1000)`,
		`DELETE FROM requests WHERE id IN (SELECT id FROM requests WHERE started<now()-interval '30 days' ORDER BY started LIMIT 1000)`,
	} {
		for range 10 {
			batch, cancel := context.WithTimeout(ctx, 3*time.Second)
			tag, err := db.Exec(batch, query)
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					log.Print("retention cleanup failed")
				}
				break
			}
			if tag.RowsAffected() < 1000 {
				break
			}
		}
	}
}
