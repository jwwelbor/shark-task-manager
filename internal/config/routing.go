package config

import "github.com/jwwelbor/shark-task-manager/internal/routing"

// Routing parses and validates the optional "routing" section from c.RawData
// on demand (TD-03). Non-routing commands never call Routing(), so a malformed
// "routing" block does not break Manager.Load() or `shark admin config`.
func (c *Config) Routing() (*routing.Config, error) {
	if c == nil || c.RawData == nil {
		return nil, nil
	}
	raw, present := c.RawData["routing"]
	if !present {
		return nil, nil
	}
	return routing.ParseConfig(raw)
}
