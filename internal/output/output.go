// Package output keeps the last output of every command that runs with pause,
// so it can be read again after painel takes the screen back.
//
// The command runs under script(1) from util-linux, which records what the
// terminal shows, prompts included, into <name>.log in Dir. Dir is in
// $XDG_RUNTIME_DIR: memory only, private to the user, gone at logout, since
// output can hold things like an email address or a code. Without script on
// PATH, commands still run, unrecorded.
package output

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Dir is where the outputs are kept.
func Dir() string {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		base = filepath.Join(os.TempDir(), fmt.Sprintf("painel-%d", os.Getuid()))
	}
	return filepath.Join(base, "painel", "output")
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// Path is where the named command's last output is kept.
func Path(name string) string {
	return filepath.Join(Dir(), unsafe.ReplaceAllString(name, "_")+".log")
}

// The shell around a recorded command. $0 is the entry's name, $1 the folder,
// $2 the log, $3 the command, quoted for sh. The folder and the log are made
// private first; the command itself keeps the usual umask. After it exits,
// it waits for enter so the output can be read.
const recordScript = `(umask 077 && mkdir -p "$1" && : >"$2") || exit 1
script -qefc "$3" "$2"; s=$?
printf '\n\033[2m%s exited with %d, press enter to go back (ctrl+o in painel shows it again)\033[0m' "$0" "$s"; read -r _`

// The shell around a command that pauses without being recorded.
const pauseScript = `"$@"; s=$?; printf '\n\033[2m%s exited with %d, press enter to go back\033[0m' "$0" "$s"; read -r _`

// Wrap is what runs for a command with pause: it records the output when
// script is on PATH, and always waits for enter after the command exits.
func Wrap(name string, cmd []string) []string {
	if _, err := exec.LookPath("script"); err == nil {
		return []string{"sh", "-c", recordScript, name, Dir(), Path(name), quote(cmd)}
	}
	return append([]string{"sh", "-c", pauseScript, name}, cmd...)
}

// quote joins argv into one sh command line, each word in single quotes.
func quote(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(words, " ")
}

// Run is one recorded output.
type Run struct {
	Name string
	Path string
	Time time.Time
}

// Latest is the most recent recorded output, if any.
func Latest() (Run, bool) {
	entries, err := os.ReadDir(Dir())
	if err != nil {
		return Run{}, false
	}
	var best Run
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".log")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		if best.Path == "" || info.ModTime().After(best.Time) {
			best = Run{Name: name, Path: filepath.Join(Dir(), e.Name()), Time: info.ModTime()}
		}
	}
	return best, best.Path != ""
}

var (
	// CSI sequences (colors, cursor moves, erasing), OSC sequences (titles,
	// links) ended by BEL or ESC \, and any other two-byte escape.
	escapes  = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)
	started  = regexp.MustCompile(`^Script started on (\S+ \S+)`)
	done     = regexp.MustCompile(`^Script done on .*COMMAND_EXIT_CODE="(\d+)"`)
	controls = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f]`)
)

// Text is a recorded output as plain text, as it looked at the end: without
// colors or other terminal codes, with lines that were redrawn in place
// (progress bars, spinners) showing only their last state. It also returns
// script's header line turned into a title, such as
// "sysup · 2026-12-02 13:48:49-03:00 · exited with 0".
func Text(name string, raw []byte) (title, text string) {
	lines := strings.Split(string(bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))), "\n")
	when, exit := "", ""
	var out []string
	for i, l := range lines {
		if i == 0 {
			if m := started.FindStringSubmatch(l); m != nil {
				when = m[1]
				continue
			}
		}
		if m := done.FindStringSubmatch(l); m != nil {
			exit = m[1]
			continue
		}
		out = append(out, clean(l))
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}

	title = name
	if when != "" {
		title += " · " + when
	}
	switch exit {
	case "":
		title += " · still running or stopped"
	default:
		title += " · exited with " + exit
	}
	return title, strings.Join(out, "\n") + "\n"
}

// Clean turns one recorded line into what it showed last: no colors or
// other terminal codes, only the last state of a line redrawn in place.
func Clean(l string) string { return clean(l) }

func clean(l string) string {
	l = escapes.ReplaceAllString(l, "")
	if i := strings.LastIndexByte(strings.TrimRight(l, "\r"), '\r'); i >= 0 {
		l = l[i+1:]
	}
	// Backspaces erase the character before them.
	if strings.ContainsRune(l, '\b') {
		var b []rune
		for _, r := range l {
			if r == '\b' {
				if len(b) > 0 {
					b = b[:len(b)-1]
				}
				continue
			}
			b = append(b, r)
		}
		l = string(b)
	}
	l = strings.ReplaceAll(l, "\t", "    ")
	return strings.TrimRight(controls.ReplaceAllString(l, ""), " ")
}
