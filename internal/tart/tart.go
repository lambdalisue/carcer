// Package tart runs jobs in throwaway macOS VMs through the tart command.
package tart

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Prefix marks the VMs carcer owns and may destroy.
const Prefix = "carcer-job-"

//go:embed guest/start.sh
var startScript string

//go:embed guest/allow.sh
var allowScript string

// Tart creates, drives and destroys VMs.
type Tart struct {
	Binary      string
	Golden      string // the VM every job's VM is cloned from
	CPUs        int
	MemoryMB    int
	Closed      []string // networks closed to guests besides the private ones
	BootTimeout time.Duration
	poll        time.Duration
}

// cleanupTimeout bounds the destruction of a VM, which goes on after the
// context that ran it is cancelled.
const cleanupTimeout = time.Minute

// ErrLeftBehind means that a VM could not be destroyed.
var ErrLeftBehind = errors.New("the VM is still there")

// Run gives the runner configuration to a new VM and returns when the runner
// is done or ctx is. The VM is gone by then unless the error says otherwise.
func (t *Tart) Run(ctx context.Context, name, jit string) (err error) {
	if !strings.HasPrefix(name, Prefix) {
		return fmt.Errorf("VM name %q does not start with %s", name, Prefix)
	}
	// Before the clone, not after: an interrupted clone may leave a VM too.
	defer func() {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
		defer cancel()
		err = errors.Join(err, t.destroy(cleanup, name))
	}()
	if err := t.command(ctx, nil, "clone", t.Golden, name); err != nil {
		return err
	}
	if err := t.command(ctx, nil, "set", name,
		"--cpu", strconv.Itoa(t.CPUs), "--memory", strconv.Itoa(t.MemoryMB)); err != nil {
		return err
	}

	args, err := t.runArgs(name)
	if err != nil {
		return err
	}
	vmCtx, stopVM := context.WithCancel(ctx)
	vm, gone := make(chan error, 1), make(chan struct{})
	go func() {
		defer close(gone)
		err := t.command(vmCtx, nil, args...)
		vm <- err
	}()
	// Tart refuses to delete a VM whose process has not ended yet.
	defer func() { stopVM(); <-gone }()
	if err := t.waitReady(ctx, name, vm); err != nil {
		return err
	}
	dns := append([]string{"exec", name, "sudo", "-n", "networksetup", "-setdnsservers", "Ethernet"}, resolvers...)
	if err := t.command(ctx, nil, dns...); err != nil {
		return err
	}
	// The configuration goes through stdin: arguments are visible to every
	// user of the Mac.
	err = t.command(ctx, strings.NewReader(jit+"\n"), "exec", "-i", name, "/bin/bash", "-c", startScript)
	return err
}

// Allow tells the VM which run its job may be.
func (t *Tart) Allow(ctx context.Context, name string, run int64) error {
	err := t.command(ctx, nil, "exec", name, "/bin/bash", "-c", allowScript, "allow", strconv.FormatInt(run, 10))
	return err
}

// Sweep destroys the VMs an earlier process left behind.
func (t *Tart) Sweep(ctx context.Context) error {
	names, err := t.list(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		if strings.HasPrefix(name, Prefix) {
			errs = append(errs, t.destroy(ctx, name))
		}
	}
	return errors.Join(errs...)
}

func (t *Tart) runArgs(name string) ([]string, error) {
	// Read for every VM: the Mac moves between networks.
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	allow, block := networkRules(append(hostNetworks(addrs), t.Closed...))
	return []string{
		"run", name, "--no-graphics", "--no-audio", "--no-clipboard",
		"--net-softnet", "--net-softnet-allow=" + allow, "--net-softnet-block=" + block,
	}, nil
}

func (t *Tart) waitReady(ctx context.Context, name string, vm <-chan error) error {
	ctx, cancel := context.WithTimeout(ctx, t.BootTimeout)
	defer cancel()
	for {
		if err := t.command(ctx, nil, "exec", name, "/usr/bin/true"); err == nil {
			return nil
		}
		select {
		case err := <-vm:
			return fmt.Errorf("VM %s stopped while booting: %w", name, err)
		case <-ctx.Done():
			return fmt.Errorf("VM %s did not boot: %w", name, ctx.Err())
		case <-time.After(t.interval()):
		}
	}
}

// destroy leaves no VM of that name, or returns ErrLeftBehind.
func (t *Tart) destroy(ctx context.Context, name string) error {
	for {
		err := t.tryDestroy(ctx, name)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w: %s: %w", ErrLeftBehind, name, err)
		case <-time.After(t.interval()):
		}
	}
}

func (t *Tart) tryDestroy(ctx context.Context, name string) error {
	// Fails when the VM is not running, which is as good.
	_ = t.command(ctx, nil, "stop", "--timeout", "0", name)
	deleteErr := t.command(ctx, nil, "delete", name)
	if deleteErr == nil {
		return nil
	}
	names, err := t.list(ctx)
	if err != nil {
		return errors.Join(deleteErr, err)
	}
	for _, n := range names {
		if n == name {
			return deleteErr
		}
	}
	return nil
}

func (t *Tart) interval() time.Duration {
	if t.poll != 0 {
		return t.poll
	}
	return time.Second
}

func (t *Tart) list(ctx context.Context) ([]string, error) {
	var out bytes.Buffer
	err := t.commandTo(ctx, &out, nil, "list", "--source", "local", "--format", "json")
	if err != nil {
		return nil, err
	}
	var vms []struct{ Name string }
	if err := json.Unmarshal(out.Bytes(), &vms); err != nil {
		return nil, fmt.Errorf("tart list: %w", err)
	}
	names := make([]string, len(vms))
	for i, vm := range vms {
		names[i] = vm.Name
	}
	return names, nil
}

// command drops the output: a guest decides how much of it there is.
func (t *Tart) command(ctx context.Context, stdin io.Reader, args ...string) error {
	return t.commandTo(ctx, io.Discard, stdin, args...)
}

func (t *Tart) commandTo(ctx context.Context, stdout io.Writer, stdin io.Reader, args ...string) error {
	cmd := exec.CommandContext(ctx, t.Binary, args...)
	cmd.Stdin = stdin
	stderr := &tail{max: 2048}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	// A killed tart may leave a child holding its output open.
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		// The subcommand only: the arguments of exec hold whole scripts.
		return fmt.Errorf("tart %s: %w: %s", args[0], err, strings.TrimSpace(string(stderr.data)))
	}
	return nil
}

// tail keeps the end of what is written to it.
type tail struct {
	max  int
	data []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.data = append(t.data, p...)
	if extra := len(t.data) - t.max; extra > 0 {
		t.data = t.data[extra:]
	}
	return len(p), nil
}
