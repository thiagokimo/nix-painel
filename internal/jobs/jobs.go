// Package jobs runs long commands, such as a system update on every machine,
// so painel can follow them while they run and show how they went.
//
// A job is a command recorded by script(1), like a kept output (see package
// output), with a status file next to it: <name>.json and <name>.log in Dir,
// in $XDG_RUNTIME_DIR, private to the user and gone at logout.
//
// `painel job run` runs one in the current terminal. `painel job start` runs
// it in the background, in a tmux session on painel's own server (tmux -L
// painel), so painel can hand the terminal to it: to watch it live, or to
// answer a password prompt. The job's command can mark its steps by printing
// a line that starts with "==> ", which painel shows as what it's doing.
package jobs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/thiagokimo/nix-painel/internal/output"
)

// Dir is where the jobs are kept.
func Dir() string {
	return filepath.Join(filepath.Dir(output.Dir()), "jobs")
}

// Socket is the name of painel's tmux server, apart from any other.
const Socket = "painel"

// EnvName is set to the job's name in its command's environment, so a command
// that starts itself as a job can tell it already is one.
const EnvName = "PAINEL_JOB"

var validName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// CheckName refuses names that aren't a plain file name.
func CheckName(name string) error {
	if !validName.MatchString(name) {
		return fmt.Errorf("job name %q: use letters, digits, '.', '_' and '-'", name)
	}
	return nil
}

// Status is what a job's runner writes about it: when it began and, once
// done, how it ended.
type Status struct {
	Name    string    `json:"name"`
	Cmd     []string  `json:"cmd"`
	PID     int       `json:"pid"` // the runner's
	Started time.Time `json:"started"`
	Ended   time.Time `json:"ended,omitzero"`
	Exit    *int      `json:"exit,omitempty"`
	// Session is the tmux session it runs in, when started in the
	// background.
	Session string `json:"session,omitempty"`
}

// State is where a job is at.
type State string

const (
	Running State = "running"
	Waiting State = "waiting" // for an answer at a prompt, such as a password
	Done    State = "done"
	Failed  State = "failed"
	Stopped State = "stopped" // the runner went away without an exit code
)

// Job is a job as painel shows it.
type Job struct {
	Status
	State State
	// Step is the last "==> " line, without the arrow.
	Step string
	// Prompt is the line a waiting job asks on.
	Prompt string
	// Log is the recording; LogTime when it last grew.
	Log     string
	LogTime time.Time
}

// Finished is whether the job is over, one way or another.
func (j Job) Finished() bool {
	return j.State == Done || j.State == Failed || j.State == Stopped
}

func statusPath(dir, name string) string { return filepath.Join(dir, name+".json") }

// LogPath is where the named job's recording is.
func LogPath(dir, name string) string { return filepath.Join(dir, name+".log") }

// SessionName is the tmux session a background job runs in.
func SessionName(name string) string { return "painel-" + name }

func writeStatus(dir string, s Status) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	tmp := statusPath(dir, s.Name) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, statusPath(dir, s.Name))
}

func readStatus(path string) (Status, error) {
	var s Status
	data, err := os.ReadFile(path)
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(data, &s)
}

// alive is whether a process is still there.
func alive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// running is the named job's status if it's still going.
func running(dir, name string) (Status, bool) {
	s, err := readStatus(statusPath(dir, name))
	if err != nil || s.Exit != nil || !alive(s.PID) {
		return s, false
	}
	return s, true
}

// Run runs cmd as the named job in this terminal and returns its exit code.
// With session, it runs in that tmux session (see Start), and waits for enter
// at the end if someone is watching, so the end can be read before the
// session closes.
func Run(dir, name string, cmd []string, session string) (int, error) {
	if err := CheckName(name); err != nil {
		return 1, err
	}
	if len(cmd) == 0 {
		return 1, errors.New("no command to run")
	}
	if _, err := exec.LookPath("script"); err != nil {
		return 1, errors.New("script (from util-linux) isn't on PATH, and it records the job")
	}
	if s, ok := running(dir, name); ok && s.PID != os.Getpid() {
		return 1, fmt.Errorf("job %s is already running (pid %d)", name, s.PID)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 1, err
	}
	log := LogPath(dir, name)
	if err := os.WriteFile(log, nil, 0o600); err != nil {
		return 1, err
	}
	st := Status{Name: name, Cmd: cmd, PID: os.Getpid(), Started: time.Now(), Session: session}
	if err := writeStatus(dir, st); err != nil {
		return 1, err
	}

	// The terminal is script's: ctrl+c reaches the command through it. A
	// signal that still gets here (a hangup, say) must not take the runner
	// down before it writes how the job ended. Notify, unlike Ignore, isn't
	// inherited by the command.
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT)
	defer signal.Stop(sigs)

	c := exec.Command("script", "-qefc", quote(cmd), log)
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	c.Env = append(os.Environ(), EnvName+"="+name)
	code := 0
	// A background job no one is watching says so on the desktop when it
	// stops at a prompt: sudo gives up after a few minutes. Not when it was
	// started over SSH, where the desktop isn't the caller's.
	if session != "" && os.Getenv("SSH_CONNECTION") == "" {
		stop := make(chan struct{})
		defer close(stop)
		go WatchPrompts(NewReader(dir), name, time.Second, watched, Notify, stop)
	}
	if err := c.Run(); err != nil {
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return 1, err
		}
		code = exit.ExitCode()
		if code < 0 { // killed by a signal
			code = 128
			if ws, ok := exit.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				code += int(ws.Signal())
			}
		}
	}
	st.Ended, st.Exit = time.Now(), &code
	// Unless a new run of the same name took over the status meanwhile.
	if cur, err := readStatus(statusPath(dir, name)); err == nil && cur.PID == st.PID && cur.Started.Equal(st.Started) {
		if err := writeStatus(dir, st); err != nil {
			return code, err
		}
	}
	if session != "" && watched() {
		fmt.Printf("\n\033[2m%s exited with %d, press enter to close\033[0m", name, code)
		fmt.Scanln() //nolint:errcheck // any line, or none, will do
	}
	return code, nil
}

// WatchPrompts checks the named job every so often until stop closes, and
// calls notify once each time it starts waiting at a prompt, unless someone
// watches it already.
func WatchPrompts(r *Reader, name string, every time.Duration, watched func() bool, notify func(title, body string), stop <-chan struct{}) {
	t := time.NewTicker(every)
	defer t.Stop()
	waiting := false
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		j, ok := r.Get(name, time.Now())
		switch {
		case !ok || j.State != Waiting:
			waiting = false
		case !waiting:
			waiting = true
			if !watched() {
				notify(name+" is waiting for you", j.Prompt+"\nEnter on it in painel, or: painel job attach "+name)
			}
		}
	}
}

// Notify shows a desktop notification, with notify-send when it's
// installed and otherwise straight over D-Bus with busctl, from systemd.
// Without either, or without a notification service, nothing shows.
func Notify(title, body string) {
	const icon = "dialog-password"
	var c *exec.Cmd
	if _, err := exec.LookPath("notify-send"); err == nil {
		c = exec.Command("notify-send", "--app-name=painel", "--icon="+icon, title, body)
	} else if _, err := exec.LookPath("busctl"); err == nil {
		// -- so the -1 (expire as the server likes) isn't read as an option.
		c = exec.Command("busctl", "--user", "call", "--", "org.freedesktop.Notifications",
			"/org/freedesktop/Notifications", "org.freedesktop.Notifications", "Notify",
			"susssasa{sv}i", "painel", "0", icon, title, body, "0", "0", "-1")
	} else {
		return
	}
	c.Run() //nolint:errcheck // a missing notification is no reason to stop the job
}

// watched is whether a terminal shows this job's tmux session right now.
func watched() bool {
	out, err := exec.Command("tmux", "display-message", "-p", "#{session_attached}").Output()
	return err == nil && strings.TrimSpace(string(out)) != "0"
}

// quote joins argv into one sh command line, each word in single quotes.
func quote(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(words, " ")
}

// tmux runs a command on painel's tmux server. -f /dev/null keeps the user's
// own tmux config out of it: painel sets what it needs.
func tmux(args ...string) *exec.Cmd {
	c := exec.Command("tmux", append([]string{"-L", Socket, "-f", "/dev/null"}, args...)...)
	c.Env = withoutTmux(os.Environ())
	return c
}

// withoutTmux drops the variables that tie a process to an outer tmux, so
// attaching from inside one works.
func withoutTmux(env []string) []string {
	var out []string
	for _, e := range env {
		if !strings.HasPrefix(e, "TMUX=") && !strings.HasPrefix(e, "TMUX_PANE=") {
			out = append(out, e)
		}
	}
	return out
}

// Start runs cmd as the named job in the background, in a tmux session, by
// running self (painel) as `job run` there. The session gets this
// environment, so the job sees the same PATH and SSH agent as the caller,
// whenever painel's tmux server started.
func Start(dir, self, name string, cmd []string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if len(cmd) == 0 {
		return errors.New("no command to run")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		return errors.New("tmux isn't on PATH, and background jobs run in it")
	}
	if s, ok := running(dir, name); ok {
		return fmt.Errorf("job %s is already running (pid %d)", name, s.PID)
	}
	session := SessionName(name)
	if Attachable(name) {
		return fmt.Errorf("tmux session %s is still open: attach with `painel job attach %s`", session, name)
	}

	args := []string{
		// The server is painel's alone, so its options are global: a
		// status line that says which job this is and how to leave it,
		// the mouse to scroll back, and room to scroll back into.
		"set-option", "-g", "history-limit", "100000", ";",
		"set-option", "-g", "mouse", "on", ";",
		"set-option", "-g", "status-left-length", "60", ";",
		"set-option", "-g", "status-left", " painel · #{s/^painel-//:session_name} ", ";",
		"set-option", "-g", "status-right", " ctrl+b d · back to painel ", ";",
		"set-option", "-g", "window-status-format", "", ";",
		"set-option", "-g", "window-status-current-format", "", ";",
		"new-session", "-d", "-s", session, "-x", "200", "-y", "50",
	}
	for _, e := range withoutTmux(os.Environ()) {
		args = append(args, "-e", e)
	}
	args = append(args, self, "job", "run", "-session", session, name, "--")
	for _, a := range cmd {
		if a == ";" {
			a = `\;` // or tmux reads it as the end of the command
		}
		args = append(args, a)
	}
	c := tmux(args...)
	if out, err := c.CombinedOutput(); err != nil {
		return fmt.Errorf("tmux: %v: %s", err, bytes.TrimSpace(out))
	}
	return nil
}

// Attachable is whether the named job's tmux session is open.
func Attachable(name string) bool {
	if _, err := exec.LookPath("tmux"); err != nil {
		return false
	}
	return tmux("has-session", "-t", "="+SessionName(name)).Run() == nil
}

// AttachCommand hands the terminal to the named job's tmux session, until
// it's detached (ctrl+b d) or the job ends.
func AttachCommand(name string) *exec.Cmd {
	return tmux("attach-session", "-t", "="+SessionName(name))
}

// Remove forgets a finished job: its status, recording and text copy.
func Remove(dir, name string) error {
	if err := CheckName(name); err != nil {
		return err
	}
	if _, ok := running(dir, name); ok {
		return fmt.Errorf("job %s is still running", name)
	}
	for _, p := range []string{statusPath(dir, name), LogPath(dir, name), filepath.Join(dir, name+".txt")} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Reader lists the jobs. It remembers how far it read each recording, so
// following a long one reads only what's new.
type Reader struct {
	Dir string
	// Quiet is how long a recording must stay still on a prompt for its
	// job to count as waiting.
	Quiet time.Duration

	seen map[string]*progress
}

type progress struct {
	started time.Time // of the run read, to start over on a new one
	offset  int64
	step    string
	rest    string // the line being written, not ended yet
	last    string // the last whole line that wasn't blank
}

func NewReader(dir string) *Reader {
	return &Reader{Dir: dir, Quiet: 2 * time.Second, seen: map[string]*progress{}}
}

// A line that asks for an answer: a password or passphrase, yes or no.
var prompt = regexp.MustCompile(`(?i)((password|passphrase|pin)[^:]*:|\[y/n\]|\(y/n\)|\(yes/no[^)]*\)\??)\s*$`)

// Get reads the named job.
func (r *Reader) Get(name string, now time.Time) (Job, bool) {
	st, err := readStatus(statusPath(r.Dir, name))
	if err != nil || st.Name != name {
		return Job{}, false
	}
	return r.job(st, now), true
}

// List reads every job, oldest first.
func (r *Reader) List(now time.Time) []Job {
	entries, err := os.ReadDir(r.Dir)
	if err != nil {
		return nil
	}
	var out []Job
	names := map[string]bool{}
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		st, err := readStatus(filepath.Join(r.Dir, e.Name()))
		if err != nil || st.Name != name {
			continue
		}
		names[name] = true
		out = append(out, r.job(st, now))
	}
	for name := range r.seen {
		if !names[name] {
			delete(r.seen, name)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Started.Equal(out[j].Started) {
			return out[i].Started.Before(out[j].Started)
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (r *Reader) job(st Status, now time.Time) Job {
	j := Job{Status: st, Log: LogPath(r.Dir, st.Name)}
	p := r.seen[st.Name]
	if p == nil || !p.started.Equal(st.Started) {
		p = &progress{started: st.Started}
		r.seen[st.Name] = p
	}
	if info, err := os.Stat(j.Log); err == nil {
		j.LogTime = info.ModTime()
		if info.Size() < p.offset { // written again from the start
			*p = progress{started: st.Started}
		}
		r.read(p, j.Log)
	}
	j.Step = p.step

	switch {
	case st.Exit != nil && *st.Exit == 0:
		j.State = Done
	case st.Exit != nil:
		j.State = Failed
	case !alive(st.PID):
		j.State = Stopped
	default:
		j.State = Running
		quiet := !j.LogTime.IsZero() && now.Sub(j.LogTime) >= r.Quiet
		if line := lastLine(p); quiet && prompt.MatchString(line) {
			j.State, j.Prompt = Waiting, line
		}
	}
	return j
}

// lastLine is what the terminal's cursor sits after: the line being written,
// or the last whole one.
func lastLine(p *progress) string {
	if l := strings.TrimSpace(output.Clean(p.rest)); l != "" {
		return l
	}
	return p.last
}

// read takes in what was added to the recording since the last time.
func (r *Reader) read(p *progress, path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	if _, err := f.Seek(p.offset, io.SeekStart); err != nil {
		return
	}
	data, err := io.ReadAll(io.LimitReader(f, 16<<20))
	if err != nil || len(data) == 0 {
		return
	}
	p.offset += int64(len(data))
	text := p.rest + string(data)
	lines := strings.Split(text, "\n")
	p.rest = lines[len(lines)-1]
	for _, l := range lines[:len(lines)-1] {
		l = strings.TrimSpace(output.Clean(l))
		if l == "" || strings.HasPrefix(l, "Script started on") || strings.HasPrefix(l, "Script done on") {
			continue
		}
		p.last = l
		if step, ok := strings.CutPrefix(l, "==> "); ok {
			p.step = strings.TrimSpace(step)
		}
	}
	// A line redrawn in place for long (a progress bar) shouldn't grow
	// without end: only its end matters.
	if len(p.rest) > 4096 {
		p.rest = p.rest[len(p.rest)-4096:]
	}
}
