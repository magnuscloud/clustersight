package metrics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/magnuscloud/clustersight/internal/apphome"
)

// Config remembers, per cluster context, the Prometheus service the person
// chose, in a small file next to ClusterSight's other local settings.
type Config struct {
	Path string
	mu   sync.Mutex
}

// DefaultConfig is $CLUSTERSIGHT_HOME/prometheus.json (default ~/.clustersight).
func DefaultConfig() *Config {
	home, err := apphome.Dir()
	if err != nil {
		return &Config{}
	}
	return &Config{Path: filepath.Join(home, "prometheus.json")}
}

func (c *Config) load() map[string]string {
	m := map[string]string{}
	if c == nil || c.Path == "" {
		return m
	}
	if b, err := os.ReadFile(c.Path); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// Get returns the chosen service for a context, or "".
func (c *Config) Get(context string) string {
	if c == nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load()[context]
}

// Set stores (or, with "", clears) the choice for a context.
func (c *Config) Set(context, target string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.load()
	if target == "" {
		delete(m, context)
	} else {
		m[context] = target
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(c.Path, append(b, '\n'), 0o600)
}
