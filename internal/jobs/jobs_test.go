package jobs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func write(t *testing.T, dir string, st Status, log string, age time.Duration) {
	t.Helper()
	if err := writeStatus(dir, st); err != nil {
		t.Fatal(err)
	}
	p := LogPath(dir, st.Name)
	if err := os.WriteFile(p, []byte(log), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
}

func exit(n int) *int { return &n }

// deadPID is a process that has come and gone.
func deadPID(t *testing.T) int {
	c := exec.Command("true")
	if err := c.Run(); err != nil {
		t.Skip("no true:", err)
	}
	return c.Process.Pid
}

const sysupLog = "Script started on 2026-12-29 10:00:00-03:00 [COMMAND=\"sysup\"]\n" +
	"\x1b[1m==> pull\x1b[0m\r\nAlready up to date.\r\n==> nixos\r\n" +
	"building... 3/10\rbuilding... 10/10\r\n[sudo] password for thiago: "

func TestStates(t *testing.T) {
	dir := t.TempDir()
	start := time.Now().Add(-5 * time.Minute)
	me := os.Getpid()
	write(t, dir, Status{Name: "waits", PID: me, Started: start}, sysupLog, time.Minute)
	write(t, dir, Status{Name: "busy", PID: me, Started: start.Add(time.Second)}, sysupLog, 0)
	write(t, dir, Status{Name: "ok", PID: me, Started: start.Add(2 * time.Second), Ended: time.Now(), Exit: exit(0)}, "==> home\n", time.Minute)
	write(t, dir, Status{Name: "bad", PID: me, Started: start.Add(3 * time.Second), Ended: time.Now(), Exit: exit(1)}, "==> pull\nerror\n", time.Minute)
	write(t, dir, Status{Name: "gone", PID: deadPID(t), Started: start.Add(4 * time.Second)}, "==> firmware\n", time.Minute)

	js := NewReader(dir).List(time.Now())
	want := []struct {
		name, step string
		state      State
	}{
		{"waits", "nixos", Waiting},
		{"busy", "nixos", Running},
		{"ok", "home", Done},
		{"bad", "pull", Failed},
		{"gone", "firmware", Stopped},
	}
	if len(js) != len(want) {
		t.Fatalf("got %d jobs, want %d", len(js), len(want))
	}
	for i, w := range want {
		j := js[i]
		if j.Name != w.name || j.State != w.state || j.Step != w.step {
			t.Errorf("job %d: got %s %s %q, want %s %s %q", i, j.Name, j.State, j.Step, w.name, w.state, w.step)
		}
	}
	if js[0].Prompt != "[sudo] password for thiago:" {
		t.Errorf("prompt: %q", js[0].Prompt)
	}
	if !js[2].Finished() || js[1].Finished() {
		t.Error("Finished")
	}
}

func TestReadsOnlyWhatsNew(t *testing.T) {
	dir := t.TempDir()
	st := Status{Name: "up", PID: os.Getpid(), Started: time.Now()}
	write(t, dir, st, "==> pull\r\nhalf a li", 0)
	r := NewReader(dir)
	if j := r.List(time.Now())[0]; j.Step != "pull" {
		t.Fatalf("step %q", j.Step)
	}
	f, err := os.OpenFile(LogPath(dir, "up"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("ne\r\n==> nixos\r\n")
	f.Close()
	j := r.List(time.Now())[0]
	if j.Step != "nixos" || r.seen["up"].last != "==> nixos" {
		t.Errorf("after appending: step %q, last %q", j.Step, r.seen["up"].last)
	}

	// The same name run again starts over.
	st.Started = st.Started.Add(time.Minute)
	write(t, dir, st, "==> again\n", 0)
	if j := r.List(time.Now())[0]; j.Step != "again" {
		t.Errorf("a new run: step %q", j.Step)
	}
}

func TestRemove(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, Status{Name: "live", PID: os.Getpid(), Started: time.Now()}, "", 0)
	write(t, dir, Status{Name: "over", PID: os.Getpid(), Started: time.Now(), Exit: exit(0)}, "", 0)
	if err := Remove(dir, "live"); err == nil {
		t.Error("removed a running job")
	}
	if err := Remove(dir, "over"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(LogPath(dir, "over")); !os.IsNotExist(err) {
		t.Error("log left behind")
	}
	if err := Remove(dir, "../x"); err == nil {
		t.Error("removed outside the folder")
	}
}

func TestCheckName(t *testing.T) {
	for _, n := range []string{"sysup-t14s", "a.b_c"} {
		if err := CheckName(n); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
	for _, n := range []string{"", "-x", "a/b", "..", "a b"} {
		if CheckName(n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestRun(t *testing.T) {
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("script isn't on PATH")
	}
	dir := filepath.Join(t.TempDir(), "jobs")
	code, err := Run(dir, "try", []string{"sh", "-c", `echo "==> one"; echo "job $` + EnvName + `"; exit 3`}, "")
	if err != nil || code != 3 {
		t.Fatalf("Run: %d, %v", code, err)
	}
	j := NewReader(dir).List(time.Now())[0]
	if j.State != Failed || *j.Exit != 3 || j.Step != "one" || j.Ended.IsZero() {
		t.Errorf("after the run: %+v", j)
	}
	log, _ := os.ReadFile(j.Log)
	if !strings.Contains(string(log), "job try") {
		t.Errorf("%s not set: %q", EnvName, log)
	}
	if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("folder mode: %v %v", info.Mode(), err)
	}
}

func TestWatchPrompts(t *testing.T) {
	dir := t.TempDir()
	st := Status{Name: "up", PID: os.Getpid(), Started: time.Now()}
	write(t, dir, st, "==> nixos\r\n[sudo] password for thiago: ", 0)
	r := NewReader(dir)
	r.Quiet = 20 * time.Millisecond

	got := make(chan string, 10)
	var watching atomic.Bool
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		WatchPrompts(r, "up", 10*time.Millisecond, watching.Load, func(title, body string) { got <- title + "|" + body }, stop)
		close(done)
	}()

	select {
	case n := <-got:
		if !strings.HasPrefix(n, "up is waiting for you|[sudo] password for thiago:") || !strings.Contains(n, "painel job attach up") {
			t.Errorf("notification: %q", n)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no notification for a waiting job")
	}
	// Still waiting: no second one.
	time.Sleep(100 * time.Millisecond)
	if len(got) != 0 {
		t.Errorf("notified again while still waiting: %q", <-got)
	}
	// Answered, then waiting again while someone watches: none.
	watching.Store(true)
	f, _ := os.OpenFile(LogPath(dir, "up"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("\r\nok\r\n")
	time.Sleep(15 * time.Millisecond)
	f.WriteString("Passphrase for key: ")
	f.Close()
	time.Sleep(150 * time.Millisecond)
	close(stop)
	<-done
	if len(got) != 0 {
		t.Errorf("notified while watched: %q", <-got)
	}
}
