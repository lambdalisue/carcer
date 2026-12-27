package dispatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/actions/scaleset"
	"github.com/lambdalisue/carcer/internal/policy"
)

// world is GitHub and the Mac as the dispatcher sees them.
type world struct {
	mu       sync.Mutex
	runs     map[int64]string // run ID to the actor who started it
	lookups  int
	broken   int // lookups that still fail
	acquired []int64
	taken    bool // somebody else took the jobs
	live     map[string]context.CancelFunc
	peak     int
	started  []string
	allowed  map[string]int64
	removed  int
	noRoom   int // VMs that still fail to start
	offline  int // acquisitions that still fail
	turnAway int // runners that still end without a job
}

// vms is locked: a VM may stop on a timer, with nothing ordering it after the read.
func (w *world) vms() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.live)
}

func newWorld() *world {
	return &world{
		runs:    map[int64]string{},
		live:    map[string]context.CancelFunc{},
		allowed: map[string]int64{},
	}
}

func (w *world) Run(_ context.Context, repository string, id int64) (policy.Run, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lookups++
	if w.broken > 0 {
		w.broken--
		return policy.Run{}, errors.New("GitHub is down")
	}
	return policy.Run{ID: id, Repository: repository, Actor: w.runs[id]}, nil
}

func (w *world) Admit(r policy.Run) error {
	if r.Actor != "me" {
		return fmt.Errorf("actor %q is not allowed", r.Actor)
	}
	return nil
}

func (w *world) AcquireJobs(_ context.Context, ids []int64) ([]int64, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.offline > 0 {
		w.offline--
		return nil, errors.New("the session is gone")
	}
	if w.taken {
		return nil, nil
	}
	w.acquired = append(w.acquired, ids...)
	return ids, nil
}

func (w *world) Register(context.Context, string) (string, func(context.Context), error) {
	return "jit", func(context.Context) { w.mu.Lock(); w.removed++; w.mu.Unlock() }, nil
}

func (w *world) vmRun(ctx context.Context, name, _ string) error {
	w.mu.Lock()
	if w.noRoom > 0 {
		w.noRoom--
		w.mu.Unlock()
		return errors.New("the number of VMs exceeds the system limit")
	}
	if w.turnAway > 0 {
		w.turnAway--
		w.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	w.live[name] = cancel
	w.started = append(w.started, name)
	w.peak = max(w.peak, len(w.live))
	w.mu.Unlock()
	<-ctx.Done()
	w.mu.Lock()
	delete(w.live, name)
	w.mu.Unlock()
	return errors.New("tart exec: signal: killed")
}

func (w *world) Allow(_ context.Context, name string, run int64) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.allowed[name] = run
	return nil
}

type machines struct{ *world }

func (m machines) Run(ctx context.Context, name, jit string) error { return m.vmRun(ctx, name, jit) }

func start(t *testing.T, w *world, slots int) (*Dispatcher, context.Context) {
	t.Helper()
	d := New(Config{
		Policy: w, Runs: w, Jobs: w, Runners: w, Machines: machines{w},
		Slots: NewSlots(slots), JobTimeout: time.Hour, StartTimeout: 5 * time.Minute,
		Logger: slog.New(slog.DiscardHandler),
	})
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(func() { cancel(); d.Wait() })
	return d, ctx
}

func job(request, run int64) scaleset.JobMessageBase {
	return scaleset.JobMessageBase{RunnerRequestID: request, OwnerName: "o", RepositoryName: "r", WorkflowRunID: run}
}

func send(t *testing.T, d *Dispatcher, ctx context.Context, m *scaleset.RunnerScaleSetMessage) {
	t.Helper()
	if err := d.Scale(ctx, m); err != nil {
		t.Fatal(err)
	}
	synctest.Wait()
}

func available(jobs ...scaleset.JobMessageBase) *scaleset.RunnerScaleSetMessage {
	m := &scaleset.RunnerScaleSetMessage{}
	for _, j := range jobs {
		m.JobAvailableMessages = append(m.JobAvailableMessages, &scaleset.JobAvailable{JobMessageBase: j})
	}
	return m
}

func assigned(j scaleset.JobMessageBase) *scaleset.RunnerScaleSetMessage {
	return &scaleset.RunnerScaleSetMessage{JobAssignedMessages: []*scaleset.JobAssigned{{JobMessageBase: j}}}
}

func started(j scaleset.JobMessageBase, runner string) *scaleset.RunnerScaleSetMessage {
	return &scaleset.RunnerScaleSetMessage{JobStartedMessages: []*scaleset.JobStarted{{JobMessageBase: j, RunnerName: runner}}}
}

func completed(j scaleset.JobMessageBase, runner string) *scaleset.RunnerScaleSetMessage {
	return &scaleset.RunnerScaleSetMessage{JobCompletedMessages: []*scaleset.JobCompleted{{JobMessageBase: j, RunnerName: runner}}}
}

func TestAnAdmittedJobGetsAVMOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "me"
		d, ctx := start(t, w, 2)
		send(t, d, ctx, available(job(1, 42)))
		if !slices.Equal(w.acquired, []int64{1}) || w.vms() != 1 {
			t.Fatalf("acquired %v, %d VMs", w.acquired, len(w.live))
		}
		vm := w.started[0]
		if _, ok := w.allowed[vm]; ok {
			t.Fatal("the VM was given a verdict before it had a job")
		}
		send(t, d, ctx, started(job(1, 42), vm))
		if w.allowed[vm] != 42 {
			t.Errorf("allowed = %v", w.allowed)
		}
		send(t, d, ctx, completed(job(1, 42), vm))
		if w.vms() != 0 {
			t.Error("the VM outlived its job")
		}
	})
}

func TestARefusedJobIsNeverTaken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "stranger"
		d, ctx := start(t, w, 2)
		send(t, d, ctx, available(job(1, 42)))
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(w.acquired) != 0 || len(w.started) != 0 {
			t.Errorf("acquired %v, started %v", w.acquired, w.started)
		}
	})
}

func TestARefusedJobThatGitHubAssignsAnywayGetsNoVM(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "stranger"
		d, ctx := start(t, w, 2)
		send(t, d, ctx, assigned(job(1, 42)))
		if len(w.started) != 0 {
			t.Errorf("started %v", w.started)
		}
	})
}

func TestAJobAssignedWithoutBeingOfferedStillRuns(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "me"
		d, ctx := start(t, w, 2)
		send(t, d, ctx, assigned(job(1, 42)))
		if w.vms() != 1 || len(w.acquired) != 0 {
			t.Errorf("%d VMs, acquired %v", w.vms(), w.acquired)
		}
	})
}

// GitHub gives a runner whichever job of the scale set comes first.
func TestAVMThatReceivesARefusedJobIsDestroyed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.runs[66] = "me", "stranger"
		d, ctx := start(t, w, 2)
		send(t, d, ctx, available(job(1, 42)))
		vm := w.started[0]
		send(t, d, ctx, started(job(2, 66), vm))
		if _, ok := w.allowed[vm]; ok {
			t.Error("the refused job was allowed")
		}
		if w.vms() != 0 {
			t.Error("the VM holding a refused job is still running")
		}
	})
}

func TestTwoVMsMayTakeEachOthersJobs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.runs[43] = "me", "me"
		d, ctx := start(t, w, 2)
		send(t, d, ctx, available(job(1, 42)))
		send(t, d, ctx, available(job(2, 43)))
		a, b := w.started[0], w.started[1]
		send(t, d, ctx, started(job(2, 43), a))
		send(t, d, ctx, started(job(1, 42), b))
		if w.allowed[a] != 43 || w.allowed[b] != 42 {
			t.Errorf("allowed = %v", w.allowed)
		}
		send(t, d, ctx, completed(job(1, 42), b))
		if _, ok := w.live[a]; !ok || w.vms() != 1 {
			t.Error("finishing one job stopped the VM of the other")
		}
	})
}

func TestNeverMoreVMsThanSlots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		var jobs []scaleset.JobMessageBase
		for i := range int64(5) {
			w.runs[i] = "me"
			jobs = append(jobs, job(100+i, i))
		}
		d, ctx := start(t, w, 2)
		send(t, d, ctx, available(jobs...))
		if w.vms() != 2 || len(w.acquired) != 2 {
			t.Fatalf("%d VMs, acquired %v; want two of each", w.vms(), w.acquired)
		}
		for i := range int64(5) {
			vm := w.started[i]
			send(t, d, ctx, started(jobs[i], vm))
			send(t, d, ctx, completed(jobs[i], vm))
		}
		if len(w.started) != 5 || w.peak != 2 {
			t.Errorf("ran %d jobs with up to %d VMs", len(w.started), w.peak)
		}
	})
}

func TestARepeatedMessageStartsNothingTwice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "me"
		d, ctx := start(t, w, 2)
		send(t, d, ctx, available(job(1, 42)))
		send(t, d, ctx, available(job(1, 42)))
		send(t, d, ctx, assigned(job(1, 42)))
		if len(w.started) != 1 {
			t.Errorf("started %d VMs", len(w.started))
		}
	})
}

func TestAJobCancelledBeforeItStartsFreesItsVM(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.runs[43] = "me", "me"
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		send(t, d, ctx, available(job(2, 43)))
		send(t, d, ctx, completed(job(2, 43), "")) // cancelled while waiting for a slot
		send(t, d, ctx, completed(job(1, 42), "")) // cancelled while its VM boots
		if w.vms() != 0 || len(w.started) != 1 {
			t.Errorf("%d VMs live, %d started", w.vms(), len(w.started))
		}
		if w.removed != 1 {
			t.Errorf("removed %d runners that never got a job", w.removed)
		}
	})
}

func TestAVMWithoutAJobIsGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "me"
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		time.Sleep(6 * time.Minute)
		synctest.Wait()
		if w.vms() != 0 || w.removed != 1 {
			t.Errorf("%d VMs live, %d runners removed", w.vms(), w.removed)
		}
	})
}

func TestAVMThatFindsNoRoomIsTriedAgain(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.noRoom = "me", 3
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		if w.vms() != 0 {
			t.Fatal("a VM runs although there was no room")
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if w.vms() != 1 || len(w.acquired) != 1 {
			t.Errorf("%d VMs, acquired %v", w.vms(), w.acquired)
		}
	})
}

func TestALostConnectionDoesNotLoseTheJob(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.offline = "me", 3
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if w.vms() != 1 {
			t.Error("the job was given up")
		}
	})
}

func TestARunnerGitHubTurnsAwayIsReplaced(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.turnAway = "me", 1
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if w.vms() != 1 || w.removed != 1 {
			t.Errorf("%d VMs, %d runners removed", w.vms(), w.removed)
		}
	})
}

func TestAJobGitHubTakesBackAndOffersAgainRuns(t *testing.T) {
	again := available(job(1, 42))
	again.JobCompletedMessages = completed(job(1, 42), "").JobCompletedMessages
	for name, messages := range map[string][]*scaleset.RunnerScaleSetMessage{
		"in one message":  {again},
		"in two messages": {completed(job(1, 42), ""), available(job(1, 42))},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWorld()
				w.runs[42] = "me"
				d, ctx := start(t, w, 1)
				send(t, d, ctx, available(job(1, 42)))
				for _, m := range messages {
					if err := d.Scale(ctx, m); err != nil {
						t.Fatal(err)
					}
				}
				synctest.Wait()
				if w.vms() != 1 || len(w.started) != 2 {
					t.Errorf("%d VMs live, %d started", w.vms(), len(w.started))
				}
			})
		})
	}
}

func TestWaitingForRoomTakesNothingFromTheJobsTime(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.noRoom = "me", 50
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		time.Sleep(51 * time.Minute)
		synctest.Wait()
		send(t, d, ctx, started(job(1, 42), w.started[0]))
		time.Sleep(45 * time.Minute)
		synctest.Wait()
		if w.vms() != 1 {
			t.Error("stopped before its own time was up")
		}
	})
}

func TestAJobIsStoppedAtTheTimeLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "me"
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		send(t, d, ctx, started(job(1, 42), w.started[0]))
		time.Sleep(59 * time.Minute)
		synctest.Wait()
		if w.vms() != 1 {
			t.Fatal("stopped before the limit")
		}
		time.Sleep(2 * time.Minute)
		synctest.Wait()
		if w.vms() != 0 {
			t.Error("still running after the limit")
		}
	})
}

func TestAJobSomebodyElseTookGetsNoVM(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.taken = "me", true
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		if len(w.started) != 0 {
			t.Error("started a VM for a job that is not ours")
		}
	})
}

func TestALookupIsRetriedAndThenRefuses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42], w.broken = "me", 2
		d, ctx := start(t, w, 1)
		send(t, d, ctx, available(job(1, 42)))
		time.Sleep(time.Minute)
		synctest.Wait()
		if w.vms() != 1 {
			t.Error("a passing failure lost the job")
		}

		w.broken = 1000
		send(t, d, ctx, available(job(2, 42)))
		time.Sleep(time.Hour)
		synctest.Wait()
		if len(w.started) != 1 {
			t.Error("ran a job it could not judge")
		}
	})
}

func TestStoppingDestroysEveryVM(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld()
		w.runs[42] = "me"
		d, parent := start(t, w, 1)
		ctx, cancel := context.WithCancel(parent)
		send(t, d, ctx, available(job(1, 42)))
		cancel()
		d.Wait()
		if w.vms() != 0 {
			t.Error("a VM outlived carcer")
		}
	})
}
