package output

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTextCleansARecording(t *testing.T) {
	raw := "Script started on 2026-12-02 13:48:49-03:00 [COMMAND=\"'sysup'\" <not executed on terminal>]\n" +
		"line1\r\n" +
		"\x1b[32mgreen\x1b[0m and \x1b]0;a title\x07plain\r\n" +
		"copying 10%\rcopying 55%\rcopying 100%\r\n" +
		"typo\b\b\bes\r\n" +
		"\r\n" +
		"\nScript done on 2026-12-02 13:48:52-03:00 [COMMAND_EXIT_CODE=\"3\"]\n"
	title, text := Text("sysup", []byte(raw))
	if want := "sysup · 2026-12-02 13:48:49-03:00 · exited with 3"; title != want {
		t.Errorf("title = %q, want %q", title, want)
	}
	if want := "line1\ngreen and plain\ncopying 100%\ntes\n"; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
}

func TestTextWithoutFooter(t *testing.T) {
	title, text := Text("vwbackup", []byte("Script started on 2026-12-02 13:00:00-03:00 [x]\nhalf\r\n"))
	if !strings.HasSuffix(title, "still running or stopped") {
		t.Errorf("title = %q", title)
	}
	if text != "half\n" {
		t.Errorf("text = %q", text)
	}
}

func TestPathKeepsNamesInTheFolder(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/user/1000")
	if got, want := Path("../x y"), "/run/user/1000/painel/output/.._x_y.log"; got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

func TestQuoteSurvivesTheShell(t *testing.T) {
	argv := []string{"printf", "%s|", "it's", "a b", `$HOME "q"`}
	out, err := exec.Command("sh", "-c", "eval \"$0\"", quote(argv)).Output()
	if err != nil {
		t.Fatal(err)
	}
	if want := `it's|a b|$HOME "q"|`; string(out) != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

func TestLatest(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if _, ok := Latest(); ok {
		t.Fatal("nothing kept yet")
	}
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"old", "new"} {
		if err := os.WriteFile(Path(n), []byte(n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The text copies sit next to the recordings; they aren't runs.
	if err := os.WriteFile(filepath.Join(Dir(), "newer.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := Path("old")
	if err := os.Chtimes(old, timeAgo(t, old), timeAgo(t, old)); err != nil {
		t.Fatal(err)
	}
	run, ok := Latest()
	if !ok || run.Name != "new" {
		t.Errorf("Latest = %+v, %v", run, ok)
	}
}

// Wrap records for real when script(1) is there (not in the Nix build).
func TestWrapRecords(t *testing.T) {
	if _, err := exec.LookPath("script"); err != nil {
		t.Skip("no script(1) on PATH")
	}
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	argv := Wrap("demo", []string{"sh", "-c", "echo hello 'there'; exit 4"})
	c := exec.Command(argv[0], argv[1:]...)
	// script(1) passes stdin on to the command, so the final read finds
	// none left and fails; on a terminal it waits for enter.
	c.Stdin = strings.NewReader("")
	_ = c.Run()
	raw, err := os.ReadFile(Path("demo"))
	if err != nil {
		t.Fatal(err)
	}
	title, text := Text("demo", raw)
	if !strings.HasSuffix(title, "exited with 4") || text != "hello there\n" {
		t.Errorf("title %q, text %q", title, text)
	}
	for path, want := range map[string]os.FileMode{Dir(): 0o700, Path("demo"): 0o600} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != want {
			t.Errorf("%s is %o, want %o", path, got, want)
		}
	}
}

func TestWrapWithoutScriptStillPauses(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	argv := Wrap("demo", []string{"true"})
	if argv[0] != "sh" || argv[len(argv)-1] != "true" {
		t.Errorf("argv = %q", argv)
	}
}

func timeAgo(t *testing.T, path string) (tm time.Time) {
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.ModTime().Add(-time.Hour)
}
