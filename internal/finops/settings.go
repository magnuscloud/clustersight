package finops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"

	"github.com/magnuscloud/clustersight/internal/apphome"
)

// Settings are the person's per-cluster pricing choices.
type Settings struct {
	// DiscountPercent is taken off On-Demand node prices (Savings Plans,
	// Reserved Instances, an enterprise discount): the blended rate.
	DiscountPercent float64 `json:"discountPercent"`
	// SpotDiscountPercent is how far below On-Demand Spot nodes are priced
	// when no live Spot price is known. 0 uses the default for the provider.
	SpotDiscountPercent float64 `json:"spotDiscountPercent"`
	// PriceOverrides sets a list price per hour for an instance type, for
	// regions or SKUs ClusterSight has no price for.
	PriceOverrides map[string]float64 `json:"priceOverrides,omitempty"`
}

// Normalised clamps the settings to sane values.
func (s Settings) Normalised() Settings {
	clamp := func(v, lo, hi float64) float64 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	s.DiscountPercent = clamp(s.DiscountPercent, 0, 90)
	s.SpotDiscountPercent = clamp(s.SpotDiscountPercent, 0, 95)
	for k, v := range s.PriceOverrides {
		if v <= 0 {
			delete(s.PriceOverrides, k)
		}
	}
	return s
}

// Config keeps Settings per cluster context in a small local file.
type Config struct {
	Path string
	mu   sync.Mutex
}

// DefaultConfig is $CLUSTERSIGHT_HOME/finops.json (default ~/.clustersight).
func DefaultConfig() *Config {
	home, err := apphome.Dir()
	if err != nil {
		return &Config{}
	}
	return &Config{Path: filepath.Join(home, "finops.json")}
}

// ConfigIn returns the config under a ClusterSight home directory.
func ConfigIn(home string) *Config { return &Config{Path: filepath.Join(home, "finops.json")} }

func (c *Config) load() map[string]Settings {
	m := map[string]Settings{}
	if c == nil || c.Path == "" {
		return m
	}
	if b, err := os.ReadFile(c.Path); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// Get returns the settings for a context (zero values when none).
func (c *Config) Get(context string) Settings {
	if c == nil {
		return Settings{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.load()[context].Normalised()
}

// Set stores the settings for a context.
func (c *Config) Set(context string, s Settings) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	m := c.load()
	m[context] = s.Normalised()
	if err := os.MkdirAll(filepath.Dir(c.Path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(c.Path, b, 0o600)
}
