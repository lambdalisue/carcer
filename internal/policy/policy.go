// Package policy decides which workflow runs may use the Mac.
package policy

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Events that only somebody with write access can raise. The list is fixed
// here rather than configurable: any other event would let a stranger's code in.
var events = []string{"release", "workflow_dispatch"}

const workflowDir = ".github/workflows/"

// Run is what GitHub says about a workflow run.
type Run struct {
	ID              int64
	Repository      string // owner/name
	HeadRepository  string // where the code comes from; empty when it was deleted
	Event           string
	WorkflowPath    string
	Ref             string // branch or tag name
	Actor           string
	TriggeringActor string // who started this attempt
}

// Workflow is a workflow file that may use the Mac, and the event it may do so for.
type Workflow struct {
	Event string `toml:"event"`
	Path  string `toml:"path"`
	Ref   string `toml:"ref"` // pattern of path.Match; empty allows any
}

// Policy admits a run only when every condition holds.
type Policy struct {
	repositories []string
	actors       []string
	workflows    []Workflow
}

// New returns an error for rules that would admit more than they appear to.
func New(repositories, actors []string, workflows []Workflow) (*Policy, error) {
	if len(repositories) == 0 {
		return nil, errors.New("no repository is allowed")
	}
	for _, r := range repositories {
		owner, name, ok := strings.Cut(r, "/")
		if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
			return nil, fmt.Errorf("repository %q is not owner/name", r)
		}
	}
	if len(actors) == 0 || slices.Contains(actors, "") {
		return nil, errors.New("actors must name at least one account, and none may be empty")
	}
	if len(workflows) == 0 {
		return nil, errors.New("no workflow is allowed")
	}
	for _, w := range workflows {
		if !slices.Contains(events, w.Event) {
			return nil, fmt.Errorf("event %q cannot be allowed: only %s need write access to raise",
				w.Event, strings.Join(events, " and "))
		}
		if !strings.HasPrefix(w.Path, workflowDir) {
			return nil, fmt.Errorf("workflow path %q is not under %s", w.Path, workflowDir)
		}
		if w.Event == "release" && w.Ref == "" {
			return nil, fmt.Errorf("workflow %s: a release needs a ref pattern such as \"v*\"", w.Path)
		}
		if _, err := path.Match(w.Ref, ""); err != nil {
			return nil, fmt.Errorf("workflow %s: ref pattern %q: %w", w.Path, w.Ref, err)
		}
	}
	return &Policy{repositories, actors, workflows}, nil
}

// Admit returns nil when the run may use the Mac, and the reason when not.
func (p *Policy) Admit(r Run) error {
	if !containsFold(p.repositories, r.Repository) {
		return fmt.Errorf("repository %q is not allowed", r.Repository)
	}
	if !strings.EqualFold(r.Repository, r.HeadRepository) {
		return fmt.Errorf("the code comes from %q, not from %s", r.HeadRepository, r.Repository)
	}
	// Both: the first actor chose what to run, the second when to run it.
	for _, actor := range []string{r.Actor, r.TriggeringActor} {
		if !containsFold(p.actors, actor) {
			return fmt.Errorf("actor %q is not allowed", actor)
		}
	}
	file, _, _ := strings.Cut(r.WorkflowPath, "@")
	for _, w := range p.workflows {
		if w.Event == r.Event && w.Path == file && matchRef(w.Ref, r.Ref) {
			return nil
		}
	}
	return fmt.Errorf("no rule allows %s on %q from event %s", file, r.Ref, r.Event)
}

func matchRef(pattern, ref string) bool {
	if pattern == "" {
		return true
	}
	ok, err := path.Match(pattern, ref)
	return err == nil && ok
}

func containsFold(list []string, s string) bool {
	return slices.ContainsFunc(list, func(e string) bool { return strings.EqualFold(e, s) })
}
