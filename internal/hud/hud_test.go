package hud

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thiagokimo/nix-painel/internal/config"
	"github.com/thiagokimo/nix-painel/internal/jobs"
)

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}

// fakeMachine is a laptop on battery with a mouse, a new kernel switched to
// but not booted, a dirty repo, and two kept runs.
func fakeMachine(t *testing.T) *Collector {
	cpuPrime = 0
	root := t.TempDir()
	sys := filepath.Join(root, "sys")
	ps := filepath.Join(sys, "class", "power_supply")
	write(t, filepath.Join(ps, "AC", "type"), "Mains\n")
	write(t, filepath.Join(ps, "AC", "online"), "0\n")
	write(t, filepath.Join(ps, "hidpp_battery_0", "type"), "Battery\n")
	write(t, filepath.Join(ps, "hidpp_battery_0", "scope"), "Device\n")
	write(t, filepath.Join(ps, "hidpp_battery_0", "capacity"), "5\n")
	write(t, filepath.Join(ps, "BAT0", "type"), "Battery\n")
	write(t, filepath.Join(ps, "BAT0", "capacity"), "12\n")
	write(t, filepath.Join(ps, "BAT0", "status"), "Discharging\n")
	write(t, filepath.Join(sys, "class", "hwmon", "hwmon0", "name"), "nvme\n")
	write(t, filepath.Join(sys, "class", "hwmon", "hwmon0", "temp1_input"), "30000\n")
	write(t, filepath.Join(sys, "class", "hwmon", "hwmon4", "name"), "coretemp\n")
	write(t, filepath.Join(sys, "class", "hwmon", "hwmon4", "temp1_input"), "93000\n")
	write(t, filepath.Join(sys, "firmware", "acpi", "platform_profile"), "low-power\n")

	proc := filepath.Join(root, "proc")
	write(t, filepath.Join(proc, "stat"), "cpu  100 0 100 700 100 0 0 0 0 0\ncpu0 1 2 3\n")
	write(t, filepath.Join(proc, "meminfo"), "MemTotal:       16000000 kB\nMemFree:  1 kB\nMemAvailable:    4000000 kB\n")
	write(t, filepath.Join(proc, "uptime"), "93784.12 1000.00\n")

	run := filepath.Join(root, "run")
	booted := filepath.Join(root, "store", "nixos-system-t14-26.11.20261101.aaaaaaa")
	current := filepath.Join(root, "store", "nixos-system-t14-26.11.20261121.2786a2a")
	link(t, "/nix/store/old-linux/bzImage", filepath.Join(booted, "kernel"))
	link(t, "/nix/store/new-linux/bzImage", filepath.Join(current, "kernel"))
	link(t, current, filepath.Join(run, "current-system"))
	link(t, booted, filepath.Join(run, "booted-system"))

	profiles := filepath.Join(root, "profiles")
	link(t, current, filepath.Join(profiles, "system-38-link"))
	link(t, "system-38-link", filepath.Join(profiles, "system"))
	genTime := time.Date(2026, 12, 5, 19, 39, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(profiles, "system-38-link"), genTime, genTime); err != nil {
		// Chtimes follows the link; the age then comes from the store path,
		// which is fine for the test.
		t.Log(err)
	}

	runs := filepath.Join(root, "runs")
	write(t, filepath.Join(runs, "sysup.log"), "Script started on 2026-12-12 10:00:00-03:00\nok\nScript done on 2026-12-12 10:05:00-03:00 [COMMAND_EXIT_CODE=\"0\"]\n")
	write(t, filepath.Join(runs, "vwbackup.log"), "Script started on 2026-12-14 09:00:00-03:00\nrsync failed\nScript done on 2026-12-14 09:00:05-03:00 [COMMAND_EXIT_CODE=\"23\"]\n")
	write(t, filepath.Join(runs, "notes.txt"), "not a run\n")
	for name, at := range map[string]time.Time{
		"sysup.log":    time.Date(2026, 12, 12, 10, 5, 0, 0, time.Local),
		"vwbackup.log": time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local),
	} {
		if err := os.Chtimes(filepath.Join(runs, name), at, at); err != nil {
			t.Fatal(err)
		}
	}

	c := NewCollector(config.HUD{Hosts: []string{"t14s", "pi", "gone"}, Repo: "/src/nix-config"})
	c.Sys, c.Proc, c.Run, c.Profiles, c.Disk, c.RunsDir = sys, proc, run, profiles, root, runs
	c.Jobs = jobs.NewReader(t.TempDir())
	c.Command = func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "nmcli":
			return []byte("lo:loopback\nCafé\\: 5G:802-11-wireless\ntailscale0:tun\n"), nil
		case "tailscale":
			return []byte(`{"BackendState":"Running","Peer":{
				"a":{"HostName":"t14s","DNSName":"t14s.tail.ts.net.","Online":true},
				"b":{"HostName":"raspberrypi","DNSName":"pi.tail.ts.net.","Online":false}}}`), nil
		case "git":
			if strings.Join(args, " ") != "--no-optional-locks -C /src/nix-config status --porcelain=v2 --branch" {
				t.Errorf("git %v", args)
			}
			return []byte("# branch.oid abc\n# branch.head hud\n# branch.upstream origin/hud\n# branch.ab +2 -1\n1 .M N... 100644 100644 100644 a b flake.nix\n"), nil
		}
		return nil, errors.New("not installed") // powerprofilesctl
	}
	return c
}

func TestCollect(t *testing.T) {
	c := fakeMachine(t)
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.Local)
	s := c.Collect(now)

	if s.Battery == nil || s.Battery.Percent != 12 || s.Battery.Plugged || s.Battery.Charging {
		t.Errorf("battery: %+v (the mouse's should be skipped)", s.Battery)
	}
	if s.MemTotal != 16000000*1024 || s.MemUsed != 12000000*1024 {
		t.Errorf("memory: %d of %d", s.MemUsed, s.MemTotal)
	}
	if s.TempC != 93 {
		t.Errorf("temp %d, want coretemp's 93", s.TempC)
	}
	if s.Uptime != 93784*time.Second {
		t.Errorf("uptime %v", s.Uptime)
	}
	if s.Profile != "power-saver" {
		t.Errorf("profile %q, want platform_profile's low-power named power-saver", s.Profile)
	}
	if s.Net != "Café: 5G" || s.Wired {
		t.Errorf("net %q wired %v", s.Net, s.Wired)
	}
	want := []Host{{"t14s", true, true}, {"pi", true, false}, {"gone", false, false}}
	if s.Tailscale != "Running" || len(s.Hosts) != 3 || s.Hosts[0] != want[0] || s.Hosts[1] != want[1] || s.Hosts[2] != want[2] {
		t.Errorf("tailnet %q %+v", s.Tailscale, s.Hosts)
	}
	if s.NixOS != "26.11" || s.Nixpkgs.Format("2006-01-02") != "2026-11-21" || s.Generation != 38 || !s.RebootPending {
		t.Errorf("nixos %q nixpkgs %v gen %d reboot %v", s.NixOS, s.Nixpkgs, s.Generation, s.RebootPending)
	}
	if r := s.Repo; r == nil || *r != (Repo{Name: "nix-config", Branch: "hud", Dirty: true, Ahead: 2, Behind: 1}) {
		t.Errorf("repo %+v", r)
	}
	if len(s.Runs) != 2 || s.Runs[0].Name != "vwbackup" || s.Runs[0].Exit != 23 || s.Runs[1].Name != "sysup" || s.Runs[1].Exit != 0 {
		t.Errorf("runs %+v", s.Runs)
	}
	if s.DiskTotal == 0 {
		t.Error("no disk")
	}

	// CPU is the share busy between two readings: 200 busy of 300 more.
	write(t, filepath.Join(c.Proc, "stat"), "cpu  250 0 150 800 100 0 0 0 0 0\n")
	if s := c.Collect(now.Add(2 * time.Second)); s.CPU < 0.66 || s.CPU > 0.67 {
		t.Errorf("cpu %v, want 2/3", s.CPU)
	}
}

func TestSlowReadingsWaitUnlessRefreshed(t *testing.T) {
	c := fakeMachine(t)
	calls := 0
	inner := c.Command
	c.Command = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "git" {
			calls++
		}
		return inner(ctx, name, args...)
	}
	now := time.Now()
	c.Collect(now)
	c.Collect(now.Add(2 * time.Second))
	if calls != 1 {
		t.Errorf("git ran %d times in 2s, want once", calls)
	}
	c.Refresh()
	c.Collect(now.Add(4 * time.Second))
	c.Collect(now.Add(40 * time.Second))
	if calls != 3 {
		t.Errorf("git ran %d times, want again after Refresh and after SlowEvery", calls)
	}
}

func TestNothingThere(t *testing.T) {
	c := NewCollector(config.HUD{Hosts: []string{"t14s"}, Repo: "/nowhere"})
	empty := t.TempDir()
	c.Sys, c.Proc, c.Run, c.Profiles, c.RunsDir = empty, empty, empty, empty, empty
	c.Jobs = jobs.NewReader(empty)
	c.Command = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("no") }
	s := c.Collect(time.Now())
	if s.Battery != nil || s.TempC != 0 || s.NixOS != "" || s.Repo != nil || s.Tailscale != "" || len(s.Runs) != 0 {
		t.Errorf("readings from nothing: %+v", s)
	}
	for _, r := range Rows(s) {
		for _, c := range r {
			if c.Label == "bat" || c.Label == "nixos" || c.Value == "tailscale" {
				t.Errorf("chip for something missing: %+v", c)
			}
		}
	}
}

func find(rows [][]Chip, pred func(Chip) bool) (Chip, bool) {
	for _, r := range rows {
		for _, c := range r {
			if pred(c) {
				return c, true
			}
		}
	}
	return Chip{}, false
}

func TestRows(t *testing.T) {
	c := fakeMachine(t)
	s := c.Collect(time.Date(2026, 12, 14, 13, 0, 0, 0, time.Local))
	rows := Rows(s)
	if len(rows) != 4 {
		t.Fatalf("%d rows, want vitals, status, system, runs", len(rows))
	}
	for _, tc := range []struct {
		label, value string
		tone         Tone
	}{
		{"bat", "12%", Bad},
		{"mem", "11G/15G", Warn},
		{"temp", "93°C", Bad},
		{"", "power-saver", Warn},
		{"wifi", "Café: 5G", OK},
		{"", "t14s", OK},
		{"", "pi", Bad},
		{"", "gone", Dim},
		{"up", "1d 2h", Plain},
		{"nixpkgs", "23d", Warn},
		{"", "⟳ reboot pending", Warn},
		{"nix-config", "hud ✱ ↑2 ↓1", Warn},
		{"ran", "vwbackup ✗ 23 4h", Bad},
		{"", "sysup ✓ 2d 2h", OK},
	} {
		got, ok := find(rows, func(c Chip) bool {
			return c.Label == tc.label && strings.HasPrefix(c.Value, strings.Fields(tc.value)[0])
		})
		if !ok {
			t.Errorf("no chip %q %q", tc.label, tc.value)
			continue
		}
		if got.Value != tc.value || got.Tone != tc.tone {
			t.Errorf("chip %q: %q %q, want %q %q", tc.label, got.Value, got.Tone, tc.value, tc.tone)
		}
	}
}

func TestJobRow(t *testing.T) {
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	one, zero := 1, 0
	s := Snapshot{Time: now, Jobs: []jobs.Job{
		{Status: jobs.Status{Name: "sysup-t14s", Started: now.Add(-3 * time.Minute)}, State: jobs.Running, Step: "home"},
		{Status: jobs.Status{Name: "sysup-pi", Started: now.Add(-40 * time.Second)}, State: jobs.Waiting, Prompt: "[sudo] password for thiago:"},
		{Status: jobs.Status{Name: "sysup-t14", Ended: now.Add(-2 * time.Hour), Exit: &zero}, State: jobs.Done, Step: "firmware"},
		{Status: jobs.Status{Name: "sysup-gaming-desktop", Ended: now.Add(-time.Minute), Exit: &one}, State: jobs.Failed, Step: "nixos"},
		{Status: jobs.Status{Name: "old"}, State: jobs.Stopped},
	}}
	want := []Chip{
		{Label: "jobs", Dot: true, Gauge: -1, Value: "sysup-t14s ▶ home 3m", Tone: Info},
		{Dot: true, Gauge: -1, Value: "sysup-pi ⌨ password?", Tone: Warn},
		{Dot: true, Gauge: -1, Value: "sysup-t14 ✓ 2h", Tone: OK},
		{Dot: true, Gauge: -1, Value: "sysup-gaming-desktop ✗ nixos 1m", Tone: Bad},
		{Dot: true, Gauge: -1, Value: "old stopped", Tone: Bad},
	}
	rows := Rows(s)
	if len(rows) != 2 { // the CPU chip, and the jobs
		t.Fatalf("rows: %v", rows)
	}
	for i, w := range want {
		if rows[1][i] != w {
			t.Errorf("chip %d: %+v, want %+v", i, rows[1][i], w)
		}
	}
	if Took(40*time.Second) != "40s" || Took(90*time.Minute) != "1h" {
		t.Error("Took")
	}
}

func TestBar(t *testing.T) {
	for f, want := range map[float64]string{0: "▱▱▱▱▱▱▱▱", 0.5: "▰▰▰▰▱▱▱▱", 1: "▰▰▰▰▰▰▰▰", 1.7: "▰▰▰▰▰▰▰▰", -1: "▱▱▱▱▱▱▱▱"} {
		if got := Bar(f); got != want {
			t.Errorf("Bar(%v) = %s, want %s", f, got, want)
		}
	}
}

func TestWriteFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "painel", "hud.js")
	now := time.UnixMilli(1797267270008)
	if err := WriteFile(path, Snapshot{Time: now, Net: "</script>"}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	js, ok := strings.CutPrefix(string(data), "window.PAINEL_HUD = ")
	if !ok || strings.Contains(js, "</script>") {
		t.Fatalf("hud.js: %s", data)
	}
	var got pageHUD
	if err := json.Unmarshal([]byte(strings.TrimSuffix(js, ";\n")), &got); err != nil {
		t.Fatal(err)
	}
	if got.Time != now.UnixMilli() || len(got.Rows) == 0 {
		t.Errorf("hud.js: %+v", got)
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Errorf("hud.js mode %v, want 0600", info.Mode().Perm())
	}
}

func TestCI(t *testing.T) {
	c := NewCollector(config.HUD{Runners: []string{"me/idle", "me/busy", "me/down", "me/gone"}})
	empty := t.TempDir()
	c.Sys, c.Proc, c.Run, c.Profiles, c.RunsDir = empty, empty, empty, empty, empty
	c.Jobs = jobs.NewReader(empty)
	cpuPrime = 0
	calls := 0
	api := map[string]string{
		"repos/me/idle/actions/runners":                             `{"runners":[{"status":"online","busy":false}]}`,
		"repos/me/idle/actions/runs?status=in_progress&per_page=20": `{"workflow_runs":[]}`,
		"repos/me/idle/actions/runs?status=queued&per_page=20":      `{"workflow_runs":[]}`,
		"repos/me/busy/actions/runners":                             `{"runners":[{"status":"online","busy":true},{"status":"online","busy":true},{"status":"offline","busy":false}]}`,
		"repos/me/busy/actions/runs?status=in_progress&per_page=20": `{"workflow_runs":[
			{"name":"Deploy","head_branch":"v1.2.0","run_started_at":"2026-12-14T12:58:00Z"},
			{"name":"CI","head_branch":"main","run_started_at":"2026-12-14T12:55:00Z"}]}`,
		"repos/me/busy/actions/runs?status=queued&per_page=20":      `{"workflow_runs":[{"name":"CI","head_branch":"x"}]}`,
		"repos/me/down/actions/runners":                             `{"runners":[{"status":"offline","busy":false},{"status":"offline","busy":false}]}`,
		"repos/me/down/actions/runs?status=in_progress&per_page=20": `{"workflow_runs":[]}`,
		"repos/me/down/actions/runs?status=queued&per_page=20":      `{"workflow_runs":[{"name":"CI"},{"name":"CI"}]}`,
	}
	var mu sync.Mutex
	c.Command = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name != "gh" {
			return nil, errors.New("no")
		}
		mu.Lock()
		calls++
		mu.Unlock()
		if len(args) != 2 || args[0] != "api" {
			t.Errorf("gh %v", args)
		}
		if out, ok := api[args[1]]; ok {
			return []byte(out), nil
		}
		return nil, errors.New("HTTP 404") // me/gone
	}
	now := time.Date(2026, 12, 14, 13, 0, 0, 0, time.UTC)
	s := c.Collect(now)
	if calls != 12 {
		t.Errorf("%d calls, want 3 per repository", calls)
	}
	if b := s.CI[1]; b.Runners != 3 || b.Online != 2 || b.Busy != 2 || b.Queued != 1 || len(b.Running) != 2 || b.Running[0].Workflow != "CI" {
		t.Errorf("busy: %+v", b)
	}

	rows := Rows(s)
	var got []Chip
	for _, r := range rows {
		if len(r) > 0 && r[0].Label == "ci" {
			got = r
		}
	}
	want := []Chip{
		{Label: "ci", Dot: true, Gauge: -1, Value: "idle idle", Tone: OK},
		{Dot: true, Gauge: -1, Value: "busy ▶ CI·main 5m +1 · 1 queued · 1/3 off", Tone: Warn},
		{Dot: true, Gauge: -1, Value: "down offline · 2 queued", Tone: Bad},
		{Dot: true, Gauge: -1, Value: "gone ?", Tone: Dim},
	}
	if len(got) != len(want) {
		t.Fatalf("ci row %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("chip %d: %+v, want %+v", i, got[i], want[i])
		}
	}

	// GitHub is asked again only after CIEvery.
	c.Collect(now.Add(30 * time.Second))
	if calls != 12 {
		t.Errorf("asked GitHub again after 30s")
	}
	c.Collect(now.Add(time.Minute))
	if calls != 24 {
		t.Errorf("%d calls, want another round after a minute", calls)
	}
}

func TestNoRunnersNoGitHub(t *testing.T) {
	c := fakeMachine(t)
	inner := c.Command
	c.Command = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "gh" {
			t.Errorf("gh %v without hud.runners", args)
		}
		return inner(ctx, name, args...)
	}
	if s := c.Collect(time.Now()); len(s.CI) != 0 {
		t.Errorf("ci %+v", s.CI)
	}
}
