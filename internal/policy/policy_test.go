package policy

import (
	"strings"
	"testing"
)

func testPolicy(t *testing.T) *Policy {
	t.Helper()
	p, err := New(
		[]string{"arto-app/Arto"},
		[]string{"lambdalisue"},
		[]Workflow{
			{Event: "release", Path: ".github/workflows/release.yml", Ref: "v*"},
			{Event: "workflow_dispatch", Path: ".github/workflows/native.yml"},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func releaseRun() Run {
	return Run{
		ID:              1,
		Repository:      "arto-app/Arto",
		HeadRepository:  "arto-app/Arto",
		Event:           "release",
		WorkflowPath:    ".github/workflows/release.yml",
		Ref:             "v1.2.3",
		Actor:           "lambdalisue",
		TriggeringActor: "lambdalisue",
	}
}

func TestAdmitsWhatTheMaintainerStarted(t *testing.T) {
	dispatch := releaseRun()
	dispatch.Event = "workflow_dispatch"
	dispatch.WorkflowPath = ".github/workflows/native.yml"
	dispatch.Ref = "feat/some-branch"

	otherCase := releaseRun()
	otherCase.Repository = "Arto-App/arto"
	otherCase.HeadRepository = "Arto-App/arto"
	otherCase.Actor = "LambdaLisue"

	// GitHub appends the ref to the path of some runs.
	withRef := releaseRun()
	withRef.WorkflowPath = ".github/workflows/release.yml@refs/tags/v1.2.3"

	for name, run := range map[string]Run{
		"a release":                          releaseRun(),
		"a manual run on any branch":         dispatch,
		"names that differ only in case":     otherCase,
		"a workflow path that carries a ref": withRef,
	} {
		t.Run(name, func(t *testing.T) {
			if err := testPolicy(t).Admit(run); err != nil {
				t.Errorf("refused: %v", err)
			}
		})
	}
}

func TestRefusesEverythingElse(t *testing.T) {
	for name, change := range map[string]func(*Run){
		"a repository that is not listed":              func(r *Run) { r.Repository, r.HeadRepository = "arto-app/other", "arto-app/other" },
		"code from a fork":                             func(r *Run) { r.HeadRepository = "stranger/Arto" },
		"a run whose head repository is gone":          func(r *Run) { r.HeadRepository = "" },
		"a pull request":                               func(r *Run) { r.Event = "pull_request" },
		"a pull request that uses pull_request_target": func(r *Run) { r.Event = "pull_request_target" },
		"a push":                func(r *Run) { r.Event = "push" },
		"another workflow file": func(r *Run) { r.WorkflowPath = ".github/workflows/evil.yml" },
		"a workflow allowed only for another event": func(r *Run) { r.WorkflowPath = ".github/workflows/native.yml" },
		"a tag that does not match":                 func(r *Run) { r.Ref = "nightly" },
		"a release without a tag":                   func(r *Run) { r.Ref = "" },
		"somebody else's run":                       func(r *Run) { r.Actor, r.TriggeringActor = "stranger", "stranger" },
		"a run somebody else started again":         func(r *Run) { r.TriggeringActor = "stranger" },
		"a run the maintainer started again":        func(r *Run) { r.Actor = "stranger" },
		"an empty run":                              func(r *Run) { *r = Run{} },
	} {
		t.Run(name, func(t *testing.T) {
			run := releaseRun()
			change(&run)
			if err := testPolicy(t).Admit(run); err == nil {
				t.Error("admitted")
			}
		})
	}
}

func TestRefusalSaysWhy(t *testing.T) {
	run := releaseRun()
	run.TriggeringActor = "stranger"
	err := testPolicy(t).Admit(run)
	if err == nil || !strings.Contains(err.Error(), "stranger") {
		t.Errorf("got %v, want the actor named", err)
	}
}

func TestPolicyCannotBeWidenedToUnsafeRules(t *testing.T) {
	repos, actors := []string{"o/r"}, []string{"me"}
	release := Workflow{Event: "release", Path: ".github/workflows/r.yml", Ref: "v*"}
	for name, c := range map[string]struct {
		repos, actors []string
		workflows     []Workflow
	}{
		"pull_request":               {repos, actors, []Workflow{{Event: "pull_request", Path: ".github/workflows/r.yml"}}},
		"pull_request_target":        {repos, actors, []Workflow{{Event: "pull_request_target", Path: ".github/workflows/r.yml"}}},
		"push":                       {repos, actors, []Workflow{{Event: "push", Path: ".github/workflows/r.yml"}}},
		"a release without a ref":    {repos, actors, []Workflow{{Event: "release", Path: ".github/workflows/r.yml"}}},
		"a malformed ref pattern":    {repos, actors, []Workflow{{Event: "release", Path: ".github/workflows/r.yml", Ref: "v["}}},
		"a path outside workflows":   {repos, actors, []Workflow{{Event: "release", Path: "r.yml", Ref: "v*"}}},
		"no repositories":            {nil, actors, []Workflow{release}},
		"a repository without owner": {[]string{"r"}, actors, []Workflow{release}},
		"no actors":                  {repos, nil, []Workflow{release}},
		"an empty actor":             {repos, []string{""}, []Workflow{release}},
		"no workflows":               {repos, actors, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := New(c.repos, c.actors, c.workflows); err == nil {
				t.Error("accepted")
			}
		})
	}
}
