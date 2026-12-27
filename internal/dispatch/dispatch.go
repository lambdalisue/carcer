// Package dispatch turns the messages of a runner scale set into VMs.
package dispatch

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/actions/scaleset"
	"github.com/lambdalisue/carcer/internal/policy"
	"github.com/lambdalisue/carcer/internal/tart"
)

// Policy judges a run.
type Policy interface {
	Admit(policy.Run) error
}

// Runs looks a run up at GitHub.
type Runs interface {
	Run(ctx context.Context, repository string, id int64) (policy.Run, error)
}

// Jobs asks GitHub to assign jobs to the scale set.
type Jobs interface {
	AcquireJobs(ctx context.Context, requests []int64) ([]int64, error)
}

// Runners registers a runner for one job. remove takes back a registration
// that was never used.
type Runners interface {
	Register(ctx context.Context, name string) (jit string, remove func(context.Context), err error)
}

// Machines runs a runner in a VM of its own.
type Machines interface {
	Run(ctx context.Context, name, jit string) error
	Allow(ctx context.Context, name string, run int64) error
}

// Slots bounds the VMs of every dispatcher that shares it.
type Slots chan struct{}

// NewSlots allows n VMs at a time.
func NewSlots(n int) Slots { return make(Slots, n) }

// Config is what a Dispatcher works with.
type Config struct {
	Policy       Policy
	Runs         Runs
	Jobs         Jobs
	Runners      Runners
	Machines     Machines
	Slots        Slots
	JobTimeout   time.Duration // from a VM's creation to its destruction
	StartTimeout time.Duration // for the VM to be given a job
	Logger       *slog.Logger
}

const (
	lookupAttempts = 5
	removeTimeout  = 30 * time.Second
	bootRetryDelay = time.Minute
	roomTimeout    = 2 * time.Hour // for a VM to come up at all
	acquireDelay   = 30 * time.Second
	acquireLimit   = 10 * time.Minute
)

var (
	errOver     = errors.New("the job is over")
	errRefused  = errors.New("the VM was given a job that is not admitted")
	errNoJob    = errors.New("the VM was given no job")
	errTimeout  = errors.New("the job reached the time limit")
	errNotGiven = errors.New("GitHub gave the job to somebody else")
)

// Dispatcher implements listener.Scaler for one scale set.
type Dispatcher struct {
	Config
	wg sync.WaitGroup

	mu   sync.Mutex
	jobs map[int64]*task  // by request, while carcer works on them
	vms  map[string]*task // by runner name, while they run
}

// task is one job on its way to a VM, and then that VM.
type task struct {
	cancel context.CancelCauseFunc
	over   bool          // cancelled because its job ended
	done   chan struct{} // closed when nothing is left of it
	// request is the job the VM is running. It may differ from the one the
	// VM was started for: GitHub hands a runner any job of the scale set.
	request int64
	started chan struct{} // closed when the VM has a job
}

func (t *task) hasJob() bool {
	select {
	case <-t.started:
		return true
	default:
		return false
	}
}

// New returns a Dispatcher.
func New(c Config) *Dispatcher {
	return &Dispatcher{Config: c, jobs: map[int64]*task{}, vms: map[string]*task{}}
}

// Wait returns when every VM is gone.
func (d *Dispatcher) Wait() { d.wg.Wait() }

// Scale handles one message. It never waits for a VM: the listener polls again
// only after it returns.
func (d *Dispatcher) Scale(ctx context.Context, m *scaleset.RunnerScaleSetMessage) error {
	if m == nil {
		return nil
	}
	for _, j := range m.JobStartedMessages {
		d.jobStarted(ctx, j)
	}
	// Before the offers: a job that GitHub takes back and offers again is
	// completed first, under the same request.
	for _, j := range m.JobCompletedMessages {
		d.jobCompleted(j)
	}
	for _, j := range m.JobAvailableMessages {
		d.take(ctx, j.JobMessageBase, true)
	}
	for _, j := range m.JobAssignedMessages {
		d.take(ctx, j.JobMessageBase, false)
	}
	return nil
}

func (d *Dispatcher) take(ctx context.Context, j scaleset.JobMessageBase, acquire bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	earlier, ok := d.jobs[j.RunnerRequestID]
	if ok && !earlier.over {
		return
	}
	ctx, cancel := context.WithCancelCause(ctx)
	t := &task{cancel: cancel, started: make(chan struct{}), done: make(chan struct{})}
	d.jobs[j.RunnerRequestID] = t
	d.wg.Go(func() {
		defer func() {
			cancel(nil)
			d.mu.Lock()
			if d.jobs[j.RunnerRequestID] == t {
				delete(d.jobs, j.RunnerRequestID)
			}
			d.mu.Unlock()
			close(t.done)
		}()
		if earlier != nil {
			<-earlier.done
		}
		log := d.log(j)
		if err := d.judge(ctx, j); err != nil {
			log.Warn("refused", "reason", err)
			return
		}
		log.Info("admitted")
		if err := d.serve(ctx, log, t, j, acquire); err != nil {
			log.Error("not run to its end", "reason", err)
			return
		}
		log.Info("finished")
	})
}

// judge returns nil only when GitHub described the run and the policy admits it.
func (d *Dispatcher) judge(ctx context.Context, j scaleset.JobMessageBase) error {
	var lookup error
	for attempt := range lookupAttempts {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return context.Cause(ctx)
			case <-time.After(time.Second << attempt):
			}
		}
		var run policy.Run
		run, lookup = d.Runs.Run(ctx, j.OwnerName+"/"+j.RepositoryName, j.WorkflowRunID)
		if lookup == nil {
			return d.Policy.Admit(run)
		}
	}
	return fmt.Errorf("the run could not be looked up: %w", lookup)
}

func (d *Dispatcher) serve(ctx context.Context, log *slog.Logger, t *task, j scaleset.JobMessageBase, acquire bool) error {
	select {
	case d.Slots <- struct{}{}:
		defer func() { <-d.Slots }()
	case <-ctx.Done():
		return context.Cause(ctx)
	}
	// Only now: a job that is acquired and left waiting is taken back.
	if acquire {
		if err := d.acquire(ctx, log, j.RunnerRequestID); err != nil {
			return err
		}
	}

	giveUp := time.Now().Add(roomTimeout)
	for {
		err := d.attempt(ctx, log, t)
		if err == nil || ctx.Err() != nil || t.hasJob() || time.Now().After(giveUp) {
			return err
		}
		// Most likely other VMs hold the Mac's two places. The job stays
		// ours meanwhile.
		log.Warn("the VM did not come up", "reason", err, "retry_in", bootRetryDelay.String())
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(bootRetryDelay):
		}
	}
}

// acquire outlasts a lost connection: the offer is not repeated.
func (d *Dispatcher) acquire(ctx context.Context, log *slog.Logger, request int64) error {
	giveUp := time.Now().Add(acquireLimit)
	for {
		got, err := d.Jobs.AcquireJobs(ctx, []int64{request})
		if err == nil {
			if !slices.Contains(got, request) {
				return errNotGiven
			}
			return nil
		}
		if time.Now().After(giveUp) {
			return err
		}
		log.Warn("the job could not be acquired", "reason", err, "retry_in", acquireDelay.String())
		select {
		case <-ctx.Done():
			return context.Cause(ctx)
		case <-time.After(acquireDelay):
		}
	}
}

// attempt runs one VM until its job is over.
func (d *Dispatcher) attempt(ctx context.Context, log *slog.Logger, t *task) error {
	ctx, stop := context.WithTimeoutCause(ctx, d.JobTimeout, errTimeout)
	defer stop()
	name := tart.Prefix + strings.ToLower(rand.Text()[:10])
	d.mu.Lock()
	d.vms[name] = t
	d.mu.Unlock()
	defer func() {
		d.mu.Lock()
		delete(d.vms, name)
		d.mu.Unlock()
	}()

	jit, remove, err := d.Runners.Register(ctx, name)
	if err != nil {
		return err
	}
	defer func() {
		if t.hasJob() {
			return // GitHub removes a runner that has had its job
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeTimeout)
		defer cancel()
		remove(ctx)
	}()

	idle := time.AfterFunc(d.StartTimeout, func() {
		if !t.hasJob() {
			t.cancel(errNoJob)
		}
	})
	defer idle.Stop()

	log.Info("starting a VM", "vm", name)
	err = d.Machines.Run(ctx, name, jit)
	if cause := context.Cause(ctx); cause != nil {
		// Stopping the VM of a job that is over makes Run fail; only a VM
		// that is still there is news.
		if errors.Is(cause, errOver) && !errors.Is(err, tart.ErrLeftBehind) {
			return nil
		}
		return errors.Join(cause, err)
	}
	if err == nil && !t.hasJob() {
		return errNoJob // the runner also ends well when GitHub turns it away
	}
	return err
}

func (d *Dispatcher) jobStarted(ctx context.Context, j *scaleset.JobStarted) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, ok := d.vms[j.RunnerName]
	if !ok || t.request != 0 {
		return
	}
	t.request = j.RunnerRequestID
	close(t.started)
	d.wg.Go(func() {
		log := d.log(j.JobMessageBase).With("vm", j.RunnerName)
		// Judged again even if this VM was started for the same job: the
		// answer decides what runs, so it is not taken from memory.
		if err := d.judge(ctx, j.JobMessageBase); err != nil {
			log.Warn("destroying the VM: its job is not admitted", "reason", err)
			t.cancel(errRefused)
			return
		}
		if err := d.Machines.Allow(ctx, j.RunnerName, j.WorkflowRunID); err != nil {
			log.Error("could not tell the VM to go ahead", "reason", err)
			t.cancel(err)
			return
		}
		log.Info("running")
	})
}

func (d *Dispatcher) jobCompleted(j *scaleset.JobCompleted) {
	d.mu.Lock()
	defer d.mu.Unlock()
	// The VM that ran it, whichever job that VM was started for.
	if t, ok := d.vms[j.RunnerName]; ok && t.request == j.RunnerRequestID {
		t.over = true
		t.cancel(errOver)
		return
	}
	// A job that ended without a runner: stop what was being prepared for it,
	// unless that VM has meanwhile taken another job.
	if t, ok := d.jobs[j.RunnerRequestID]; ok && t.request == 0 {
		t.over = true
		t.cancel(errOver)
	}
}

func (d *Dispatcher) log(j scaleset.JobMessageBase) *slog.Logger {
	return d.Logger.With("repository", j.OwnerName+"/"+j.RepositoryName, "run", j.WorkflowRunID, "job", j.JobDisplayName)
}
