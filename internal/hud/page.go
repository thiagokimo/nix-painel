package hud

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/thiagokimo/nix-painel/internal/output"
)

// File is where `painel hud` keeps the start page's HUD: next to the kept
// outputs, in memory and private to the user.
func File() string {
	return filepath.Join(filepath.Dir(output.Dir()), "hud.js")
}

// pageHUD is window.PAINEL_HUD: the rows as the terminal draws them, and when
// they were read, so the page can tell when `painel hud` stopped.
type pageHUD struct {
	Time int64    `json:"time"` // Unix milliseconds
	Rows [][]Chip `json:"rows"`
}

// WriteFile writes one reading's rows to path, replacing it whole so the page
// never loads half of it.
func WriteFile(path string, s Snapshot) error {
	data, err := json.Marshal(pageHUD{Time: s.Time.UnixMilli(), Rows: Rows(s)})
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, fmt.Appendf(nil, "window.PAINEL_HUD = %s;\n", data), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Serve writes a reading to path every interval until ctx ends.
func Serve(ctx context.Context, c *Collector, path string, every time.Duration) error {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := WriteFile(path, c.Collect(time.Now())); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
		}
	}
}
