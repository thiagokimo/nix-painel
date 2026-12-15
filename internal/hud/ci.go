package hud

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
)

// CI is a GitHub repository's self-hosted runners and the workflows running or
// waiting there, as GitHub sees them: a runner whose service is up but can't
// reach GitHub counts as offline.
type CI struct {
	Repo string `json:"repo"` // owner/name
	// Err is set when GitHub couldn't be asked: offline, or gh isn't
	// logged in.
	Err     bool    `json:"err,omitempty"`
	Runners int     `json:"runners"`
	Online  int     `json:"online"`
	Busy    int     `json:"busy"`
	Running []CIRun `json:"running"` // the longest running first
	Queued  int     `json:"queued"`
}

// CIRun is a workflow run in progress.
type CIRun struct {
	Workflow string    `json:"workflow"`
	Branch   string    `json:"branch"`
	Started  time.Time `json:"started"`
}

// ciTimeout is how long one call to GitHub may take.
const ciTimeout = 8 * time.Second

// ciAll asks about every configured repository at once.
func (c *Collector) ciAll() []CI {
	out := make([]CI, len(c.cfg.Runners))
	var wg sync.WaitGroup
	for i, repo := range c.cfg.Runners {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out[i] = c.ciRepo(repo)
		}()
	}
	wg.Wait()
	return out
}

// ciRepo reads one repository's runners, then its runs in progress and queued,
// with three calls to the GitHub API through gh, which brings its login.
func (c *Collector) ciRepo(repo string) CI {
	r := CI{Repo: repo}
	var runners struct {
		Runners []struct {
			Status string `json:"status"`
			Busy   bool   `json:"busy"`
		} `json:"runners"`
	}
	type runs struct {
		Runs []struct {
			Name    string    `json:"name"`
			Branch  string    `json:"head_branch"`
			Started time.Time `json:"run_started_at"`
		} `json:"workflow_runs"`
	}
	var running, queued runs

	base := "repos/" + repo + "/actions/"
	calls := []struct {
		path string
		into any
	}{
		{base + "runners", &runners},
		{base + "runs?status=in_progress&per_page=20", &running},
		{base + "runs?status=queued&per_page=20", &queued},
	}
	errs := make([]bool, len(calls))
	var wg sync.WaitGroup
	for i, call := range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), ciTimeout)
			defer cancel()
			out, err := c.Command(ctx, "gh", "api", call.path)
			errs[i] = err != nil || json.Unmarshal(out, call.into) != nil
		}()
	}
	wg.Wait()
	for _, e := range errs {
		if e {
			return CI{Repo: repo, Err: true}
		}
	}

	for _, rn := range runners.Runners {
		r.Runners++
		if rn.Status == "online" {
			r.Online++
		}
		if rn.Busy {
			r.Busy++
		}
	}
	for _, run := range running.Runs {
		r.Running = append(r.Running, CIRun{Workflow: run.Name, Branch: run.Branch, Started: run.Started})
	}
	sort.SliceStable(r.Running, func(i, j int) bool { return r.Running[i].Started.Before(r.Running[j].Started) })
	r.Queued = len(queued.Runs)
	return r
}

// repoName is the name without its owner: pixel-pong for thiagokimo/pixel-pong.
func repoName(repo string) string {
	if i := strings.LastIndexByte(repo, '/'); i >= 0 {
		return repo[i+1:]
	}
	return repo
}
