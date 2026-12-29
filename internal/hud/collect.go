// Package hud gathers what the gauge panel at the top of painel shows: the
// machine's vitals, its network and tailnet, the NixOS system it runs, the
// GitHub runners it watches, the jobs it follows, and the last scripts painel
// ran. Rows turns that into chips, which the terminal and
// the start page draw the same way.
//
// Everything is read from /sys, /proc and /run, or from a quick command
// (powerprofilesctl, nmcli, tailscale, git, gh) with a short timeout. Anything
// missing is left out: a desktop has no battery, a machine without Tailscale
// no tailnet.
package hud

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/thiagokimo/nix-painel/internal/config"
	"github.com/thiagokimo/nix-painel/internal/jobs"
	"github.com/thiagokimo/nix-painel/internal/output"
)

// Battery is the first system battery, not a mouse's or a headset's.
type Battery struct {
	Percent  int  `json:"percent"`
	Charging bool `json:"charging"`
	// Plugged is on mains power, charging or not (a charge threshold holds
	// it, or it's full).
	Plugged bool `json:"plugged"`
}

// Host is a tailnet machine from the config.
type Host struct {
	Name   string `json:"name"`
	Known  bool   `json:"known"` // the tailnet lists it
	Online bool   `json:"online"`
}

// Repo is the state of the configured git folder.
type Repo struct {
	Name   string `json:"name"`
	Branch string `json:"branch"`
	Dirty  bool   `json:"dirty"`
	Ahead  int    `json:"ahead"`
	Behind int    `json:"behind"`
}

// Run is the last kept output of a script, and how it ended.
type Run struct {
	Name string    `json:"name"`
	Time time.Time `json:"time"`
	// Exit is the exit code, or -1 while it runs (or when it was stopped).
	Exit int `json:"exit"`
}

// Snapshot is one reading. Zero values mean "not there": no battery, no
// temperature sensor, not NixOS.
type Snapshot struct {
	Time time.Time `json:"time"`

	Battery   *Battery      `json:"battery,omitempty"`
	CPU       float64       `json:"cpu"` // 0..1, since the last reading
	MemUsed   uint64        `json:"memUsed"`
	MemTotal  uint64        `json:"memTotal"`
	DiskUsed  uint64        `json:"diskUsed"`
	DiskTotal uint64        `json:"diskTotal"`
	TempC     int           `json:"tempC"`
	Uptime    time.Duration `json:"uptime"`
	Profile   string        `json:"profile"` // power-saver, balanced, performance

	// Net is the active Wi-Fi or wired connection's name; Wired says which.
	Net       string `json:"net"`
	Wired     bool   `json:"wired"`
	Tailscale string `json:"tailscale"` // its backend state, "" without it
	Hosts     []Host `json:"hosts"`

	NixOS         string    `json:"nixos"` // release, such as 26.11
	Nixpkgs       time.Time `json:"nixpkgs"`
	Generation    int       `json:"generation"`
	GenTime       time.Time `json:"genTime"`
	RebootPending bool      `json:"rebootPending"`
	Repo          *Repo     `json:"repo,omitempty"`

	Runs []Run `json:"runs"`

	Jobs []jobs.Job `json:"jobs"`

	CI []CI `json:"ci"`
}

// Collector takes readings. Fast things (CPU, memory, battery) are read every
// time; slow ones (commands, the disk, the system profile) every SlowEvery,
// or on the next reading after Refresh.
type Collector struct {
	cfg config.HUD

	// Roots of the filesystems read, so tests can fake them.
	Sys, Proc, Run, Profiles, Disk string
	RunsDir                        string
	// Jobs reads the jobs, every reading: following them is the point.
	Jobs *jobs.Reader
	// Command runs a program and returns its output.
	Command   func(ctx context.Context, name string, args ...string) ([]byte, error)
	SlowEvery time.Duration
	// CIEvery is how often GitHub is asked about the runners: each reading
	// is three API calls per repository.
	CIEvery time.Duration

	prevIdle, prevTotal uint64
	slow                Snapshot
	slowAt              time.Time
	ci                  []CI
	ciAt                time.Time
	stale               atomic.Bool
}

// cpuPrime is how long the first reading measures the CPU over.
var cpuPrime = 250 * time.Millisecond

func NewCollector(cfg config.HUD) *Collector {
	return &Collector{
		cfg: cfg,
		Sys: "/sys", Proc: "/proc", Run: "/run", Profiles: "/nix/var/nix/profiles", Disk: "/",
		RunsDir:   output.Dir(),
		Jobs:      jobs.NewReader(jobs.Dir()),
		Command:   runCommand,
		SlowEvery: 30 * time.Second,
		CIEvery:   time.Minute,
	}
}

func runCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	if _, err := exec.LookPath(name); err != nil {
		return nil, err
	}
	return exec.CommandContext(ctx, name, args...).Output()
}

// Refresh makes the next reading take the slow things again too, as after a
// script ran: a rebuild changes the generation, and there's a new run. Safe
// to call while a reading is being taken.
func (c *Collector) Refresh() { c.stale.Store(true) }

// Collect takes a reading. Readings must not overlap: each one compares the
// CPU counters with the last.
func (c *Collector) Collect(now time.Time) Snapshot {
	if c.stale.Swap(false) || c.slowAt.IsZero() || now.Sub(c.slowAt) >= c.SlowEvery {
		c.slow = c.collectSlow()
		c.slowAt = now
	}
	if len(c.cfg.Runners) > 0 && (c.ciAt.IsZero() || now.Sub(c.ciAt) >= c.CIEvery) {
		c.ci = c.ciAll()
		c.ciAt = now
	}
	if c.prevTotal == 0 {
		// The first reading has nothing to compare the CPU counters with,
		// so it takes a short one of its own first.
		c.cpu()
		time.Sleep(cpuPrime)
	}
	s := c.slow
	s.Time = now
	s.Battery = c.battery()
	s.CPU = c.cpu()
	s.MemUsed, s.MemTotal = c.memory()
	s.TempC = c.temperature()
	s.Uptime = c.uptime()
	s.Profile = c.profile()
	s.CI = c.ci
	if c.Jobs != nil {
		s.Jobs = c.Jobs.List(now)
	}
	return s
}

func (c *Collector) collectSlow() Snapshot {
	var s Snapshot
	s.DiskUsed, s.DiskTotal = disk(c.Disk)
	s.Net, s.Wired = c.network()
	s.Tailscale, s.Hosts = c.tailnet()
	c.nixos(&s)
	s.Repo = c.repo()
	s.Runs = c.runs()
	return s
}

func (c *Collector) cmd(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return c.Command(ctx, name, args...)
}

func readTrim(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (c *Collector) battery() *Battery {
	dir := filepath.Join(c.Sys, "class", "power_supply")
	entries, _ := os.ReadDir(dir)
	var bat *Battery
	plugged := false
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		switch readTrim(filepath.Join(p, "type")) {
		case "Mains":
			if readTrim(filepath.Join(p, "online")) == "1" {
				plugged = true
			}
		case "Battery":
			// Scope "Device" is a peripheral's battery.
			if bat != nil || readTrim(filepath.Join(p, "scope")) == "Device" {
				continue
			}
			n, err := strconv.Atoi(readTrim(filepath.Join(p, "capacity")))
			if err != nil {
				continue
			}
			bat = &Battery{Percent: n, Charging: readTrim(filepath.Join(p, "status")) == "Charging"}
		}
	}
	if bat != nil {
		bat.Plugged = plugged || bat.Charging
	}
	return bat
}

func (c *Collector) cpu() float64 {
	f, err := os.Open(filepath.Join(c.Proc, "stat"))
	if err != nil {
		return 0
	}
	defer f.Close()
	line, _ := bufio.NewReader(f).ReadString('\n')
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0
	}
	var total, idle uint64
	for i, v := range fields[1:] {
		n, _ := strconv.ParseUint(v, 10, 64)
		total += n
		if i == 3 || i == 4 { // idle, iowait
			idle += n
		}
	}
	dt, di := total-c.prevTotal, idle-c.prevIdle
	first := c.prevTotal == 0
	c.prevTotal, c.prevIdle = total, idle
	if first || dt == 0 {
		return 0
	}
	return 1 - float64(di)/float64(dt)
}

func (c *Collector) memory() (used, total uint64) {
	data, err := os.ReadFile(filepath.Join(c.Proc, "meminfo"))
	if err != nil {
		return 0, 0
	}
	var avail uint64
	for _, l := range strings.Split(string(data), "\n") {
		f := strings.Fields(l)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseUint(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = n * 1024
		case "MemAvailable:":
			avail = n * 1024
		}
	}
	if avail > total {
		return 0, total
	}
	return total - avail, total
}

func disk(path string) (used, total uint64) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0
	}
	bs := uint64(st.Bsize)
	used = (st.Blocks - st.Bfree) * bs
	// As df counts it: what's usable, without the blocks kept for root.
	return used, used + st.Bavail*bs
}

// temperature is the CPU package's, from the first sensor that knows it.
func (c *Collector) temperature() int {
	hw := filepath.Join(c.Sys, "class", "hwmon")
	entries, _ := os.ReadDir(hw)
	for _, want := range []string{"coretemp", "k10temp", "zenpower", "cpu_thermal"} {
		for _, e := range entries {
			if readTrim(filepath.Join(hw, e.Name(), "name")) == want {
				if n, err := strconv.Atoi(readTrim(filepath.Join(hw, e.Name(), "temp1_input"))); err == nil {
					return n / 1000
				}
			}
		}
	}
	tz := filepath.Join(c.Sys, "class", "thermal")
	zones, _ := os.ReadDir(tz)
	for _, want := range []string{"x86_pkg_temp", "acpitz"} {
		for _, z := range zones {
			if readTrim(filepath.Join(tz, z.Name(), "type")) == want {
				if n, err := strconv.Atoi(readTrim(filepath.Join(tz, z.Name(), "temp"))); err == nil {
					return n / 1000
				}
			}
		}
	}
	return 0
}

func (c *Collector) uptime() time.Duration {
	f := strings.Fields(readTrim(filepath.Join(c.Proc, "uptime")))
	if len(f) == 0 {
		return 0
	}
	secs, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	return time.Duration(secs) * time.Second
}

// profile is power-profiles-daemon's, or the firmware's under its names.
func (c *Collector) profile() string {
	if out, err := c.cmd("powerprofilesctl", "get"); err == nil {
		return strings.TrimSpace(string(out))
	}
	switch p := readTrim(filepath.Join(c.Sys, "firmware", "acpi", "platform_profile")); p {
	case "low-power", "quiet", "cool":
		return "power-saver"
	default:
		return p
	}
}

// network is NetworkManager's active Wi-Fi or wired connection.
func (c *Collector) network() (name string, wired bool) {
	out, err := c.cmd("nmcli", "-t", "-f", "NAME,TYPE", "connection", "show", "--active")
	if err != nil {
		return "", false
	}
	for _, l := range strings.Split(string(out), "\n") {
		i := strings.LastIndexByte(l, ':')
		if i < 0 {
			continue
		}
		name := strings.ReplaceAll(l[:i], `\:`, ":")
		switch l[i+1:] {
		case "802-11-wireless":
			return name, false
		case "802-3-ethernet":
			return name, true
		}
	}
	return "offline", false
}

func (c *Collector) tailnet() (string, []Host) {
	out, err := c.cmd("tailscale", "status", "--json")
	if err != nil {
		return "", nil
	}
	var st struct {
		BackendState string
		Peer         map[string]struct {
			HostName string
			DNSName  string
			Online   bool
		}
	}
	if json.Unmarshal(out, &st) != nil {
		return "", nil
	}
	var hosts []Host
	for _, name := range c.cfg.Hosts {
		h := Host{Name: name}
		for _, p := range st.Peer {
			dns, _, _ := strings.Cut(p.DNSName, ".")
			if strings.EqualFold(p.HostName, name) || strings.EqualFold(dns, name) {
				h.Known, h.Online = true, p.Online
				break
			}
		}
		hosts = append(hosts, h)
	}
	return st.BackendState, hosts
}

var (
	// nixos-system-t14-26.11.20261121.2786a2a, or 26.11pre-git.20261121.x
	systemName = regexp.MustCompile(`-(\d+\.\d+)[^.]*\.(\d{8})\.[0-9a-f]+$`)
	genLink    = regexp.MustCompile(`^system-(\d+)-link$`)
)

func (c *Collector) nixos(s *Snapshot) {
	current, err := os.Readlink(filepath.Join(c.Run, "current-system"))
	if err != nil {
		return
	}
	if m := systemName.FindStringSubmatch(current); m != nil {
		s.NixOS = m[1]
		s.Nixpkgs, _ = time.ParseInLocation("20060102", m[2], time.Local)
	}
	if link, err := os.Readlink(filepath.Join(c.Profiles, "system")); err == nil {
		if m := genLink.FindStringSubmatch(filepath.Base(link)); m != nil {
			s.Generation, _ = strconv.Atoi(m[1])
			if info, err := os.Lstat(filepath.Join(c.Profiles, filepath.Base(link))); err == nil {
				s.GenTime = info.ModTime()
			}
		}
	}
	// A switch that changed the kernel needs a reboot to run it.
	for _, part := range []string{"kernel", "initrd", "kernel-modules"} {
		booted, err1 := os.Readlink(filepath.Join(c.Run, "booted-system", part))
		now, err2 := os.Readlink(filepath.Join(c.Run, "current-system", part))
		if err1 == nil && err2 == nil && booted != now {
			s.RebootPending = true
		}
	}
}

func (c *Collector) repo() *Repo {
	dir := c.cfg.Repo
	if dir == "" {
		return nil
	}
	if rest, ok := strings.CutPrefix(dir, "~/"); ok {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, rest)
	}
	// --no-optional-locks: status would otherwise refresh the index under
	// .git/index.lock, and a status that runs past the timeout is killed
	// before it can remove the lock, leaving it behind for the next git
	// pull to trip over.
	out, err := c.cmd("git", "--no-optional-locks", "-C", dir, "status", "--porcelain=v2", "--branch")
	if err != nil {
		return nil
	}
	r := &Repo{Name: filepath.Base(dir)}
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		switch {
		case strings.HasPrefix(l, "# branch.head "):
			r.Branch = strings.TrimPrefix(l, "# branch.head ")
		case strings.HasPrefix(l, "# branch.ab "):
			f := strings.Fields(strings.TrimPrefix(l, "# branch.ab "))
			if len(f) == 2 {
				r.Ahead, _ = strconv.Atoi(strings.TrimPrefix(f[0], "+"))
				r.Behind, _ = strconv.Atoi(strings.TrimPrefix(f[1], "-"))
			}
		case l != "" && !strings.HasPrefix(l, "#"):
			r.Dirty = true
		}
	}
	return r
}

var exitCode = regexp.MustCompile(`COMMAND_EXIT_CODE="(\d+)"`)

// runs are the kept outputs, newest first, with the exit code script wrote
// at the end of each.
func (c *Collector) runs() []Run {
	entries, _ := os.ReadDir(c.RunsDir)
	var runs []Run
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".log")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		r := Run{Name: name, Time: info.ModTime(), Exit: -1}
		if tail := readTail(filepath.Join(c.RunsDir, e.Name()), 512); tail != nil {
			if m := exitCode.FindSubmatch(tail); m != nil {
				r.Exit, _ = strconv.Atoi(string(m[1]))
			}
		}
		runs = append(runs, r)
	}
	sort.Slice(runs, func(i, j int) bool { return runs[i].Time.After(runs[j].Time) })
	return runs
}

func readTail(path string, n int64) []byte {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	off := max(info.Size()-n, 0)
	buf := make([]byte, info.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return nil
	}
	return bytes.TrimSpace(buf)
}
