// Package common holds the pieces both cluster programs share: goconfig
// loading helpers, logger construction, latency metrics and the load generator.
package common

import (
	"fmt"
	"time"

	"github.com/majiddarvishan/goconfig"
)

// LoadConfig reads a JSON config file, validates it against schema and
// returns the live goconfig Manager.
func LoadConfig(path, schema string) (*goconfig.Manager, error) {
	source, err := goconfig.NewFileSource(path, schema)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	manager, err := goconfig.NewManager(source)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	return manager, nil
}

// Child returns n[key], or nil when n is nil or has no such key.
func Child(n *goconfig.Node, key string) *goconfig.Node {
	if n == nil {
		return nil
	}
	c, err := n.At(key)
	if err != nil {
		return nil
	}
	return c
}

// Str returns the string at n[key] or def. The schema guarantees the type.
func Str(n *goconfig.Node, key, def string) string {
	if c := Child(n, key); c != nil {
		if v, err := c.GetString(); err == nil {
			return v
		}
	}
	return def
}

// Int returns the integer at n[key] or def.
func Int(n *goconfig.Node, key string, def int) int {
	if c := Child(n, key); c != nil {
		if v, err := c.GetInt(); err == nil {
			return v
		}
	}
	return def
}

// Bool returns the boolean at n[key] or def.
func Bool(n *goconfig.Node, key string, def bool) bool {
	if c := Child(n, key); c != nil {
		if v, err := c.GetBool(); err == nil {
			return v
		}
	}
	return def
}

// Duration parses the Go duration string at n[key] ("5s", "250ms") or returns def.
func Duration(n *goconfig.Node, key string, def time.Duration) (time.Duration, error) {
	s := Str(n, key, "")
	if s == "" {
		return def, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	return d, nil
}

// Strings returns the string array at n[key].
func Strings(n *goconfig.Node, key string) []string {
	c := Child(n, key)
	if c == nil {
		return nil
	}
	items, err := c.GetArray()
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if v, err := item.GetString(); err == nil {
			out = append(out, v)
		}
	}
	return out
}
