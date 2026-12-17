package ai

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Price holds USD prices per million tokens.
type Price struct {
	Input      float64 `json:"input"`
	Output     float64 `json:"output"`
	CacheWrite float64 `json:"cache_write"`
	CacheRead  float64 `json:"cache_read"`
}

// defaultPrices are Anthropic first-party list prices (USD per million tokens)
// at the time of writing. They only feed the cost estimate and the daily
// budget; override them at runtime with AI_PRICING_JSON when prices change.
// Cache writes are the 5-minute rate (1.25x input).
var defaultPrices = map[string]Price{
	"claude-fable-5-2":  {Input: 8, Output: 40, CacheWrite: 10, CacheRead: 0.20},
	"claude-opus-5-5":   {Input: 4, Output: 20, CacheWrite: 5, CacheRead: 0.20},
	"claude-opus-5":     {Input: 5, Output: 25, CacheWrite: 6.25, CacheRead: 0.50},
	"claude-sonnet-5-5": {Input: 2, Output: 10, CacheWrite: 2.50, CacheRead: 0.10},
	"claude-sonnet-5":   {Input: 2, Output: 10, CacheWrite: 2.50, CacheRead: 0.20},
	"claude-haiku-5-5":  {Input: 0.10, Output: 0.50, CacheWrite: 0.125, CacheRead: 0.01},
	"claude-haiku-4-5":  {Input: 1, Output: 5, CacheWrite: 1.25, CacheRead: 0.10},
}

// Pricing estimates request cost.
type Pricing struct {
	prices map[string]Price
	keys   []string // longest first, for prefix matching of dated model ids
}

// NewPricing builds the price table, applying JSON overrides of the form
// {"model-id": {"input": 2, "output": 10, "cache_write": 2.5, "cache_read": 0.1}}.
func NewPricing(overrideJSON string) (*Pricing, error) {
	p := &Pricing{prices: map[string]Price{}}
	for k, v := range defaultPrices {
		p.prices[k] = v
	}
	if strings.TrimSpace(overrideJSON) != "" {
		var o map[string]Price
		if err := json.Unmarshal([]byte(overrideJSON), &o); err != nil {
			return nil, fmt.Errorf("AI_PRICING_JSON is not valid: %w", err)
		}
		for k, v := range o {
			if v.Input < 0 || v.Output < 0 || v.CacheWrite < 0 || v.CacheRead < 0 {
				return nil, fmt.Errorf("AI_PRICING_JSON: negative price for %q", k)
			}
			p.prices[k] = v
		}
	}
	for k := range p.prices {
		p.keys = append(p.keys, k)
	}
	sort.Slice(p.keys, func(i, j int) bool { return len(p.keys[i]) > len(p.keys[j]) })
	return p, nil
}

// Lookup returns the price for a model and whether it is known.
func (p *Pricing) Lookup(model string) (Price, bool) {
	if v, ok := p.prices[model]; ok {
		return v, true
	}
	for _, k := range p.keys {
		if strings.HasPrefix(model, k) {
			return p.prices[k], true
		}
	}
	return Price{}, false
}

// Cost estimates the USD cost of a response. Each token is counted exactly
// once: uncached input, cache writes and cache reads are disjoint, and thinking
// tokens are already part of the output total.
func (p *Pricing) Cost(model string, u Usage) float64 {
	price, ok := p.Lookup(model)
	if !ok {
		return 0
	}
	return (float64(u.InputTokens)*price.Input +
		float64(u.OutputTokens)*price.Output +
		float64(u.CacheWriteTokens)*price.CacheWrite +
		float64(u.CacheReadTokens)*price.CacheRead) / 1e6
}

// Known reports whether the model has a price entry.
func (p *Pricing) Known(model string) bool {
	_, ok := p.Lookup(model)
	return ok
}
