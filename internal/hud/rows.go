package hud

import (
	"fmt"
	"strings"
	"time"

	"github.com/thiagokimo/nix-painel/internal/jobs"
)

// Tone is how a chip is colored: the terminal and the page map each to a
// theme color.
type Tone string

const (
	Plain Tone = ""     // the usual text
	OK    Tone = "ok"   // green: fine
	Warn  Tone = "warn" // orange: worth a look
	Bad   Tone = "bad"  // red: needs doing
	Info  Tone = "info" // aqua: neither good nor bad
	Dim   Tone = "dim"  // muted: unknown
)

// Chip is one reading on the HUD: "bat ▰▰▰▰▰▰▱▱ 78%", "● t14s", "gen 38 · 9d".
type Chip struct {
	Label string `json:"label,omitempty"`
	// Gauge is how full the bar is, 0..1, or -1 for no bar.
	Gauge float64 `json:"gauge"`
	// Dot puts a status dot first: ● in Tone, or ○ when Dim.
	Dot   bool   `json:"dot,omitempty"`
	Value string `json:"value"`
	Tone  Tone   `json:"tone"`
}

// GaugeCells is how wide a bar is.
const GaugeCells = 8

// Bar draws a gauge as ▰ filled and ▱ empty cells.
func Bar(f float64) string {
	n := int(f*GaugeCells + 0.5)
	n = min(max(n, 0), GaugeCells)
	return strings.Repeat("▰", n) + strings.Repeat("▱", GaugeCells-n)
}

// Rows turn a reading into the HUD's rows, top to bottom: vitals, status, the
// system, the jobs, the runners, the last runs. Empty rows are left out.
func Rows(s Snapshot) [][]Chip {
	var rows [][]Chip
	for _, r := range [][]Chip{vitals(s), status(s), system(s), jobRow(s), ci(s), runs(s)} {
		if len(r) > 0 {
			rows = append(rows, r)
		}
	}
	return rows
}

func level(f, warn, bad float64) Tone {
	switch {
	case f >= bad:
		return Bad
	case f >= warn:
		return Warn
	}
	return OK
}

func vitals(s Snapshot) []Chip {
	var out []Chip
	if b := s.Battery; b != nil {
		tone := OK
		switch {
		case b.Percent <= 15 && !b.Plugged:
			tone = Bad
		case b.Percent <= 30 && !b.Plugged:
			tone = Warn
		}
		v := fmt.Sprintf("%d%%", b.Percent)
		switch {
		case b.Charging:
			v += " ⚡"
		case b.Plugged:
			v += " ac"
		}
		out = append(out, Chip{Label: "bat", Gauge: float64(b.Percent) / 100, Value: v, Tone: tone})
	}
	out = append(out, Chip{Label: "cpu", Gauge: s.CPU, Value: fmt.Sprintf("%d%%", int(s.CPU*100+0.5)), Tone: level(s.CPU, 0.7, 0.9)})
	if s.MemTotal > 0 {
		f := float64(s.MemUsed) / float64(s.MemTotal)
		out = append(out, Chip{Label: "mem", Gauge: f, Value: size(s.MemUsed) + "/" + size(s.MemTotal), Tone: level(f, 0.75, 0.9)})
	}
	if s.DiskTotal > 0 {
		f := float64(s.DiskUsed) / float64(s.DiskTotal)
		out = append(out, Chip{Label: "disk", Gauge: f, Value: fmt.Sprintf("%d%%", int(f*100+0.5)), Tone: level(f, 0.8, 0.92)})
	}
	if s.TempC > 0 {
		out = append(out, Chip{Label: "temp", Gauge: -1, Value: fmt.Sprintf("%d°C", s.TempC), Tone: level(float64(s.TempC), 80, 90)})
	}
	return out
}

func status(s Snapshot) []Chip {
	var out []Chip
	if s.Profile != "" {
		// power-saver is the one that bites: it throttles games and builds.
		tone := Info
		if s.Profile == "power-saver" {
			tone = Warn
		}
		out = append(out, Chip{Dot: true, Gauge: -1, Value: s.Profile, Tone: tone})
	}
	switch {
	case s.Net == "offline":
		out = append(out, Chip{Dot: true, Gauge: -1, Value: "offline", Tone: Bad})
	case s.Net != "":
		label := "wifi"
		if s.Wired {
			label = "wired"
		}
		out = append(out, Chip{Dot: true, Label: label, Gauge: -1, Value: s.Net, Tone: OK})
	}
	if s.Tailscale != "" {
		tone := Bad
		if s.Tailscale == "Running" {
			tone = OK
		}
		out = append(out, Chip{Dot: true, Gauge: -1, Value: "tailscale", Tone: tone})
		for _, h := range s.Hosts {
			tone := Bad
			switch {
			case s.Tailscale != "Running" || !h.Known:
				tone = Dim
			case h.Online:
				tone = OK
			}
			out = append(out, Chip{Dot: true, Gauge: -1, Value: h.Name, Tone: tone})
		}
	}
	if s.Uptime > 0 {
		out = append(out, Chip{Label: "up", Gauge: -1, Value: span(s.Uptime)})
	}
	return out
}

func system(s Snapshot) []Chip {
	var out []Chip
	if s.NixOS != "" {
		out = append(out, Chip{Label: "nixos", Gauge: -1, Value: s.NixOS, Tone: Info})
	}
	if s.Generation > 0 {
		v := fmt.Sprint(s.Generation)
		if !s.GenTime.IsZero() {
			v += " · " + Age(s.Time, s.GenTime)
		}
		out = append(out, Chip{Label: "gen", Gauge: -1, Value: v})
	}
	if !s.Nixpkgs.IsZero() {
		days := s.Time.Sub(s.Nixpkgs).Hours() / 24
		out = append(out, Chip{Label: "nixpkgs", Gauge: -1, Value: Age(s.Time, s.Nixpkgs), Tone: level(days, 14, 30)})
	}
	if s.RebootPending {
		out = append(out, Chip{Gauge: -1, Value: "⟳ reboot pending", Tone: Warn})
	}
	if r := s.Repo; r != nil {
		v := r.Branch
		tone := OK
		if r.Dirty {
			v += " ✱"
			tone = Warn
		}
		if r.Ahead > 0 {
			v += fmt.Sprintf(" ↑%d", r.Ahead)
		}
		if r.Behind > 0 {
			v += fmt.Sprintf(" ↓%d", r.Behind)
			tone = Warn
		}
		out = append(out, Chip{Label: r.Name, Gauge: -1, Value: v, Tone: tone})
	}
	return out
}

// ci is a chip per repository with runners: idle, what's running and for how
// long, how many runs wait, and how many runners are offline.
func ci(s Snapshot) []Chip {
	var out []Chip
	for i, r := range s.CI {
		c := Chip{Dot: true, Gauge: -1, Tone: OK}
		v := repoName(r.Repo)
		switch {
		case r.Err:
			v += " ?"
			c.Tone = Dim
		case r.Online == 0:
			v += " offline"
			c.Tone = Bad
		case len(r.Running) > 0:
			run := r.Running[0]
			v += " ▶ " + run.Workflow
			if run.Branch != "" {
				v += "·" + run.Branch
			}
			v += " " + Age(s.Time, run.Started)
			if n := len(r.Running) - 1; n > 0 {
				v += fmt.Sprintf(" +%d", n)
			}
			c.Tone = Info
		case r.Queued == 0:
			v += " idle"
		}
		if !r.Err {
			if r.Queued > 0 {
				if len(r.Running) > 0 || r.Online == 0 {
					v += " ·"
				}
				v += fmt.Sprintf(" %d queued", r.Queued)
				// Waiting with nothing running: no runner is taking them.
				if len(r.Running) == 0 && c.Tone != Bad {
					c.Tone = Warn
				}
			}
			if r.Online > 0 && r.Online < r.Runners {
				v += fmt.Sprintf(" · %d/%d off", r.Runners-r.Online, r.Runners)
				if c.Tone == OK || c.Tone == Info {
					c.Tone = Warn
				}
			}
		}
		c.Value = v
		if i == 0 {
			c.Label = "ci"
		}
		out = append(out, c)
	}
	return out
}

// jobRow is a chip per job: its step and for how long while it runs, a
// prompt waiting for an answer, or how it ended.
func jobRow(s Snapshot) []Chip {
	var out []Chip
	for i, j := range s.Jobs {
		c := Chip{Dot: true, Gauge: -1}
		v := j.Name
		switch j.State {
		case jobs.Running:
			c.Tone = Info
			if j.Step != "" {
				v += " ▶ " + j.Step
			}
			v += " " + Took(s.Time.Sub(j.Started))
		case jobs.Waiting:
			c.Tone = Warn
			what := "input"
			if strings.Contains(strings.ToLower(j.Prompt), "pass") {
				what = "password"
			}
			v += " ⌨ " + what + "?"
		case jobs.Done:
			c.Tone = OK
			v += " ✓ " + Age(s.Time, j.Ended)
		case jobs.Failed:
			c.Tone = Bad
			v += " ✗"
			if j.Step != "" {
				v += " " + j.Step
			}
			v += " " + Age(s.Time, j.Ended)
		case jobs.Stopped:
			c.Tone = Bad
			v += " stopped"
		}
		c.Value = v
		if i == 0 {
			c.Label = "jobs"
		}
		out = append(out, c)
	}
	return out
}

// Ago is Age as words: "just now", "5m ago".
func Ago(now, then time.Time) string {
	if a := Age(now, then); a != "now" {
		return a + " ago"
	}
	return "just now"
}

// Took is how long something ran, shortly: 40s, 5m, 3h.
func Took(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(max(d, 0).Seconds()))
	}
	return span(d)
}

// runs shows the last few, newest first.
func runs(s Snapshot) []Chip {
	var out []Chip
	for i, r := range s.Runs {
		if i == 4 {
			break
		}
		mark, tone := "✓", OK
		switch {
		case r.Exit < 0:
			mark, tone = "…", Info
		case r.Exit > 0:
			mark, tone = fmt.Sprintf("✗ %d", r.Exit), Bad
		}
		c := Chip{Gauge: -1, Value: r.Name + " " + mark + " " + Age(s.Time, r.Time), Tone: tone}
		if i == 0 {
			c.Label = "ran"
		}
		out = append(out, c)
	}
	return out
}

// Age is how long ago then was, shortly: now, 5m, 3h, 9d.
func Age(now, then time.Time) string {
	d := now.Sub(then)
	if d < time.Minute {
		return "now"
	}
	return span(d)
}

func span(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	days := int(d.Hours() / 24)
	if h := int(d.Hours()) % 24; days < 3 && h > 0 {
		return fmt.Sprintf("%dd %dh", days, h)
	}
	return fmt.Sprintf("%dd", days)
}

// size is bytes in G with one decimal under 10, as 9.1G or 15G.
func size(b uint64) string {
	g := float64(b) / (1 << 30)
	if g < 10 {
		return fmt.Sprintf("%.1fG", g)
	}
	return fmt.Sprintf("%.0fG", g)
}
