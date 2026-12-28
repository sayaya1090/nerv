package soak

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Only launch times persist. Missing or truncated coverage is never a zero.
func recordStart(dir string, now time.Time) []time.Time {
	if dir == "" {
		return nil
	}
	path := filepath.Join(dir, "soak-starts.json")
	var starts []time.Time
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &starts) != nil {
			starts = nil
		}
		for i, t := range starts {
			if t.IsZero() || !t.Before(now) || (i > 0 && !t.After(starts[i-1])) {
				starts = nil
				break
			}
		}
	}
	if len(starts) >= 64 {
		starts = starts[len(starts)-63:]
	}
	starts = append(starts, now)
	b, err := json.Marshal(starts)
	if err != nil {
		return nil
	}
	f, err := os.CreateTemp(dir, ".soak-*")
	if err != nil {
		return nil
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if f.Close() != nil || err != nil || os.Rename(f.Name(), path) != nil {
		return nil
	}
	return starts
}
