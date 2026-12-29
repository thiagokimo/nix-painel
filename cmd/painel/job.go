package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/thiagokimo/nix-painel/internal/hud"
	"github.com/thiagokimo/nix-painel/internal/jobs"
)

const jobUsage = `usage:
  painel job start <name> -- <command...>   run it in the background, in painel's tmux
  painel job run <name> -- <command...>     run it here, followed in painel
  painel job list                           every job and how it's going
  painel job attach <name>                  watch a background job (ctrl+b d leaves it)
  painel job rm <name>                      forget a finished job

A line the command prints starting with "==> " is shown as its step.
`

// job runs a `painel job` subcommand and returns the exit code.
func job(args []string) int {
	usage := func() int {
		fmt.Fprint(os.Stderr, jobUsage)
		return 2
	}
	if len(args) == 0 {
		return usage()
	}
	dir := jobs.Dir()
	sub, args := args[0], args[1:]
	switch sub {
	case "start", "run":
		fs := flag.NewFlagSet("job "+sub, flag.ContinueOnError)
		session := fs.String("session", "", "the tmux session it runs in (set by start)")
		if err := fs.Parse(args); err != nil {
			return 2
		}
		rest := fs.Args()
		if len(rest) < 3 || rest[1] != "--" {
			return usage()
		}
		name, cmd := rest[0], rest[2:]
		if sub == "run" {
			code, err := jobs.Run(dir, name, cmd, *session)
			if err != nil {
				fmt.Fprintln(os.Stderr, "painel:", err)
			}
			return code
		}
		self, err := os.Executable()
		if err == nil {
			err = jobs.Start(dir, self, name, cmd)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "painel:", err)
			return 1
		}
		return 0

	case "list":
		if len(args) != 0 {
			return usage()
		}
		now := time.Now()
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		for _, j := range jobs.NewReader(dir).List(now) {
			fmt.Fprintf(w, "%s\t%s\t%s\n", j.Name, describe(j, now), strings.Join(j.Cmd, " "))
		}
		w.Flush()
		return 0

	case "attach":
		if len(args) != 1 {
			return usage()
		}
		if !jobs.Attachable(args[0]) {
			fmt.Fprintf(os.Stderr, "painel: job %s isn't running in the background; its output is in %s\n", args[0], jobs.LogPath(dir, args[0]))
			return 1
		}
		c := jobs.AttachCommand(args[0])
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			return 1
		}
		return 0

	case "rm":
		if len(args) != 1 {
			return usage()
		}
		if err := jobs.Remove(dir, args[0]); err != nil {
			fmt.Fprintln(os.Stderr, "painel:", err)
			return 1
		}
		return 0
	}
	return usage()
}

// describe is a job's state in a few words, for `painel job list`.
func describe(j jobs.Job, now time.Time) string {
	s := string(j.State)
	if j.Step != "" {
		s += " · " + j.Step
	}
	switch {
	case j.State == jobs.Waiting:
		s += " · " + j.Prompt
	case j.Finished() && !j.Ended.IsZero():
		s += fmt.Sprintf(" · exit %d · took %s · %s", *j.Exit, hud.Took(j.Ended.Sub(j.Started)), hud.Ago(now, j.Ended))
	default:
		s += " · " + hud.Took(now.Sub(j.Started))
	}
	return s
}
