// Package seed loads hand-written mysteries: the tutorial and a set of original
// daily mysteries used for development, tests and (optionally) a first launch.
package seed

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/isensehostility/whattheclue/internal/generator"
	"github.com/isensehostility/whattheclue/internal/store"
)

//go:embed mysteries.json
var embedded []byte

// Parse decodes and validates a seed file.
func Parse(data []byte) ([]generator.Candidate, error) {
	var list []generator.Candidate
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&list); err != nil {
		return nil, fmt.Errorf("seed file: %w", err)
	}
	for i := range list {
		c := &list[i]
		c.Normalise()
		if c.Kind == "" {
			c.Kind = "daily"
		}
		if c.Kind != "daily" && c.Kind != "tutorial" {
			return nil, fmt.Errorf("seed mystery %q: unknown kind %q", c.Title, c.Kind)
		}
		if issues := generator.ValidateStructure(c); len(issues) > 0 {
			return nil, fmt.Errorf("seed mystery %q is invalid: %s", c.Title, strings.Join(issues, "; "))
		}
	}
	return list, nil
}

// Embedded returns the mysteries compiled into the binary.
func Embedded() ([]generator.Candidate, error) { return Parse(embedded) }

// File loads mysteries from a JSON file with the same format.
func File(path string) ([]generator.Candidate, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read seed file: %w", err)
	}
	return Parse(data)
}

// Options selects what Apply inserts.
type Options struct {
	Tutorial bool // insert the tutorial when none exists
	Daily    bool // insert daily mysteries whose title is not present yet
}

// Apply inserts seed mysteries idempotently and returns how many were added.
func Apply(ctx context.Context, st *store.Store, list []generator.Candidate, opt Options, now time.Time, log *slog.Logger) (int, error) {
	added := 0
	for i := range list {
		c := &list[i]
		if c.Kind == "tutorial" {
			if !opt.Tutorial {
				continue
			}
			if _, err := st.GetTutorial(ctx); err == nil {
				continue
			} else if !errors.Is(err, store.ErrNotFound) {
				return added, err
			}
		} else {
			if !opt.Daily {
				continue
			}
			exists, err := st.TitleExists(ctx, c.Title)
			if err != nil {
				return added, err
			}
			if exists {
				continue
			}
		}
		m := c.ToMystery(store.MysteryApproved, "seed")
		// Each seed gets its own timestamp so that "oldest first" scheduling
		// follows the order of the file instead of depending on random ids.
		at := now.Add(time.Duration(i) * time.Millisecond)
		err := st.Tx(ctx, func(q *store.Queries) error {
			_, err := q.InsertMystery(ctx, m, at)
			return err
		})
		if err != nil {
			return added, fmt.Errorf("insert seed mystery %q: %w", c.Title, err)
		}
		added++
	}
	if added > 0 && log != nil {
		log.Info("seed mysteries inserted", "count", added)
	}
	return added, nil
}
