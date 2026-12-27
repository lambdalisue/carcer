package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/actions/scaleset"
	"github.com/actions/scaleset/listener"
	"github.com/lambdalisue/carcer/internal/config"
	"github.com/lambdalisue/carcer/internal/dispatch"
	"github.com/lambdalisue/carcer/internal/github"
	"github.com/lambdalisue/carcer/internal/tart"
)

const (
	bootTimeout  = 5 * time.Minute
	startTimeout = 10 * time.Minute // a VM's boot and GitHub's assignment
	retryDelay   = 30 * time.Second
	closeTimeout = 15 * time.Second
)

func serve(ctx context.Context, c *config.Config, log *slog.Logger) error {
	key, err := c.App.PrivateKey()
	if err != nil {
		return err
	}
	app, err := github.NewApp(c.App.ClientID, key)
	if err != nil {
		return err
	}
	rules, err := c.Policy()
	if err != nil {
		return err
	}
	vms := &tart.Tart{
		Binary: c.VM.Tart, Golden: c.VM.Golden, CPUs: c.VM.CPUs, MemoryMB: c.VM.MemoryMB,
		Closed: c.VM.ClosedNetworks, BootTimeout: bootTimeout,
	}
	path, err := lockPath()
	if err != nil {
		return err
	}
	unlock, err := lock(path)
	if err != nil {
		return err
	}
	defer unlock()
	// A VM that survived a crash still holds a job nobody watches.
	if err := vms.Sweep(ctx); err != nil {
		return err
	}

	slots := dispatch.NewSlots(c.VM.Max)
	var wg sync.WaitGroup
	for _, o := range c.Owners {
		s := &owner{Owner: o, config: c, key: string(key), log: log.With("owner", o.Name)}
		s.dispatch = dispatch.Config{
			Policy: rules, Runs: &github.Client{App: app, InstallationID: o.InstallationID},
			Machines: vms, Slots: slots,
			JobTimeout: c.JobTimeout.Duration, StartTimeout: startTimeout,
		}
		wg.Go(func() { s.serve(ctx) })
	}
	wg.Wait()
	return nil
}

// owner is one organization's scale set.
type owner struct {
	config.Owner
	config   *config.Config
	key      string
	dispatch dispatch.Config
	log      *slog.Logger
}

// connection is the current link to GitHub. VMs outlive it: a lost connection
// must not end the jobs that are running.
type connection struct {
	mu      sync.Mutex
	client  *scaleset.Client
	session *scaleset.MessageSessionClient
	set     int
	log     *slog.Logger
}

func (c *connection) replace(client *scaleset.Client, session *scaleset.MessageSessionClient, set int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.client, c.session, c.set = client, session, set
}

func (c *connection) current() (*scaleset.Client, *scaleset.MessageSessionClient, int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.client, c.session, c.set
}

func (c *connection) AcquireJobs(ctx context.Context, requests []int64) ([]int64, error) {
	_, session, _ := c.current()
	return session.AcquireJobs(ctx, requests)
}

// serve keeps the owner connected: one owner's trouble must not stop the others.
func (o *owner) serve(ctx context.Context) {
	link := &connection{log: o.log}
	c := o.dispatch
	c.Jobs, c.Runners, c.Logger = link, link, o.log
	d := dispatch.New(c)
	defer d.Wait()
	for {
		err := o.listen(ctx, link, d)
		if ctx.Err() != nil {
			return
		}
		o.log.Error("disconnected", "reason", err, "retry_in", retryDelay.String())
		select {
		case <-ctx.Done():
			return
		case <-time.After(retryDelay):
		}
	}
}

func (o *owner) listen(ctx context.Context, link *connection, d *dispatch.Dispatcher) error {
	client, err := scaleset.NewClientWithGitHubApp(scaleset.ClientWithGitHubAppConfig{
		GitHubConfigURL: "https://github.com/" + o.Name,
		GitHubAppAuth: scaleset.GitHubAppAuth{
			ClientID: o.config.App.ClientID, InstallationID: o.InstallationID, PrivateKey: o.key,
		},
		SystemInfo: scaleset.SystemInfo{System: "carcer"},
	})
	if err != nil {
		return err
	}
	set, err := o.scaleSet(ctx, client)
	if err != nil {
		return err
	}
	// Not the host's name: GitHub shows this to everyone who manages runners.
	session, err := client.MessageSessionClient(ctx, set.ID, "carcer")
	if err != nil {
		return fmt.Errorf("message session: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
		defer cancel()
		if err := session.Close(ctx); err != nil {
			o.log.Warn("the message session was not closed", "reason", err)
		}
	}()
	l, err := listener.New(session, listener.Config{ScaleSetID: set.ID, MaxRunners: o.config.VM.Max})
	if err != nil {
		return err
	}
	link.replace(client, session, set.ID)
	o.log.Info("listening", "label", set.Name)
	return l.Run(ctx, d)
}

func (o *owner) scaleSet(ctx context.Context, client *scaleset.Client) (*scaleset.RunnerScaleSet, error) {
	group, err := client.GetRunnerGroupByName(ctx, o.RunnerGroup)
	if err != nil {
		return nil, fmt.Errorf("runner group %q: %w", o.RunnerGroup, err)
	}
	set, err := client.GetRunnerScaleSet(ctx, group.ID, o.config.Label)
	if err != nil {
		return nil, fmt.Errorf("scale set %q: %w", o.config.Label, err)
	}
	if set != nil {
		return set, nil
	}
	return client.CreateRunnerScaleSet(ctx, &scaleset.RunnerScaleSet{
		Name: o.config.Label, RunnerGroupID: group.ID,
		// The golden image decides the runner's version. A runner that
		// updates itself would do so in every VM anew.
		RunnerSetting: scaleset.RunnerSetting{DisableUpdate: true},
	})
}

// Register implements dispatch.Runners.
func (c *connection) Register(ctx context.Context, name string) (string, func(context.Context), error) {
	client, _, set := c.current()
	jit, err := client.GenerateJitRunnerConfig(ctx, &scaleset.RunnerScaleSetJitRunnerSetting{Name: name}, set)
	if err != nil {
		return "", nil, fmt.Errorf("register a runner: %w", err)
	}
	if jit.Runner == nil {
		return "", nil, errors.New("register a runner: GitHub returned none")
	}
	return jit.EncodedJITConfig, func(ctx context.Context) {
		if err := client.RemoveRunner(ctx, int64(jit.Runner.ID)); err != nil {
			c.log.Warn("an unused runner stays registered", "runner", name, "reason", err)
		}
	}, nil
}
