package tart

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

const jobVM = Prefix + "1"

type fake struct {
	*Tart
	t    *testing.T
	root string
}

// newFake has a golden VM whose runner does what the script says.
func newFake(t *testing.T, runner string) *fake {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "vms", "golden", "actions-runner")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/bash\n"+runner), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_TART", root)
	binary, err := filepath.Abs("testdata/tart")
	if err != nil {
		t.Fatal(err)
	}
	return &fake{t: t, root: root, Tart: &Tart{
		Binary: binary, Golden: "golden", CPUs: 6, MemoryMB: 16384,
		BootTimeout: 5 * time.Second, poll: 10 * time.Millisecond,
	}}
}

func (f *fake) vms() string {
	f.t.Helper()
	entries, err := os.ReadDir(filepath.Join(f.root, "vms"))
	if err != nil {
		f.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return strings.Join(names, " ")
}

func (f *fake) read(name string) string {
	b, _ := os.ReadFile(filepath.Join(f.root, name))
	return string(b)
}

func TestRunnerGetsItsConfigurationAndTheVMIsDestroyed(t *testing.T) {
	f := newFake(t, `echo "$ACTIONS_RUNNER_INPUT_JITCONFIG" >"$FAKE_TART/got"`)
	if err := f.Run(context.Background(), jobVM, "the-secret"); err != nil {
		t.Fatal(err)
	}
	if got := f.read("got"); got != "the-secret\n" {
		t.Errorf("runner got %q", got)
	}
	if got := f.vms(); got != "golden" {
		t.Errorf("VMs left: %s", got)
	}
	if strings.Contains(f.read("calls"), "the-secret") {
		t.Error("the configuration was passed as an argument, where every user of the Mac can read it")
	}
}

func TestTheRunnerFindsSystemCommands(t *testing.T) {
	// What Tart's guest agent gives, seen on a real guest.
	t.Setenv("PATH", "/bin:/usr/bin:/usr/sbin:/usr/local/bin:/opt/homebrew/bin")
	f := newFake(t, `echo "$PATH" >"$FAKE_TART/path"`)
	if err := f.Run(context.Background(), jobVM, "x"); err != nil {
		t.Fatal(err)
	}
	got := ":" + strings.TrimSpace(f.read("path")) + ":"
	for _, dir := range []string{"/sbin", "/opt/homebrew/bin"} {
		if !strings.Contains(got, ":"+dir+":") {
			t.Errorf("PATH lacks %s: %s", dir, got)
		}
	}
}

func TestGuestIsStartedCutOff(t *testing.T) {
	f := newFake(t, "")
	if err := f.Run(context.Background(), jobVM, "x"); err != nil {
		t.Fatal(err)
	}
	var run string
	for line := range strings.Lines(f.read("calls")) {
		if strings.HasPrefix(line, "run ") {
			run = line
		}
	}
	for _, want := range []string{"--net-softnet ", "--net-softnet-block=0.0.0.0/0,", "--no-clipboard", "--no-audio"} {
		if !strings.Contains(run, want) {
			t.Errorf("tart run lacks %s", want)
		}
	}
	for _, bad := range []string{"--dir", "--net-bridged", "--net-host", "--net-softnet-expose"} {
		if strings.Contains(run, bad) {
			t.Errorf("tart run has %s", bad)
		}
	}
}

func TestVMIsDestroyedWhateverGoesWrong(t *testing.T) {
	for _, step := range []string{"clone-late", "set", "run", "exec"} {
		t.Run(step, func(t *testing.T) {
			f := newFake(t, "")
			f.BootTimeout = 200 * time.Millisecond
			t.Setenv("FAKE_FAIL", step)
			if err := f.Run(context.Background(), jobVM, "x"); err == nil {
				t.Error("no error")
			}
			if got := f.vms(); got != "golden" {
				t.Errorf("VMs left: %s", got)
			}
		})
	}
	t.Run("the runner fails", func(t *testing.T) {
		f := newFake(t, "exit 3")
		if err := f.Run(context.Background(), jobVM, "x"); err == nil {
			t.Error("no error")
		}
		if got := f.vms(); got != "golden" {
			t.Errorf("VMs left: %s", got)
		}
	})
	t.Run("the job is cancelled", func(t *testing.T) {
		f := newFake(t, `touch "$FAKE_TART/started"; exec sleep 60`)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- f.Run(ctx, jobVM, "x") }()
		waitFor(t, func() bool { _, err := os.Stat(filepath.Join(f.root, "started")); return err == nil })
		cancel()
		if err := <-done; err == nil {
			t.Error("no error")
		}
		if got := f.vms(); got != "golden" {
			t.Errorf("VMs left: %s", got)
		}
	})
}

func TestAVMThatCannotBeDestroyedIsReported(t *testing.T) {
	f := newFake(t, "")
	if err := os.Mkdir(filepath.Join(f.root, "vms", jobVM), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_FAIL", "delete")
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if err := f.destroy(ctx, jobVM); !errors.Is(err, ErrLeftBehind) {
		t.Errorf("got %v", err)
	}
}

func TestDeletionIsTriedAgain(t *testing.T) {
	f := newFake(t, "")
	if err := os.WriteFile(filepath.Join(f.root, "busy"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := f.Run(context.Background(), jobVM, "x"); err != nil {
		t.Fatal(err)
	}
	if got := f.vms(); got != "golden" {
		t.Errorf("VMs left: %s", got)
	}
}

func TestAGuestCannotFillTheHostsMemory(t *testing.T) {
	f := newFake(t, "head -c 200000000 /dev/zero")
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := f.Run(context.Background(), jobVM, "x"); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 20_000_000 {
		t.Errorf("200 MB of output made carcer allocate %d MB", got/1_000_000)
	}
}

func TestTheMacsOwnNetworksAreClosed(t *testing.T) {
	addr := func(s string) net.Addr {
		ip, n, err := net.ParseCIDR(s)
		if err != nil {
			t.Fatal(err)
		}
		return &net.IPNet{IP: ip, Mask: n.Mask}
	}
	got := hostNetworks([]net.Addr{addr("133.1.2.3/16"), addr("8.8.4.4/1"), addr("fe80::1/64")})
	if want := "133.1.0.0/16 8.8.4.4/32"; strings.Join(got, " ") != want {
		t.Errorf("got %v, want %s", got, want)
	}
}

func TestOnlyItsOwnVMsAreTouched(t *testing.T) {
	f := newFake(t, "")
	for _, name := range []string{Prefix + "old", "somebody-elses"} {
		if err := os.Mkdir(filepath.Join(f.root, "vms", name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.vms(); got != "golden somebody-elses" {
		t.Errorf("VMs after the sweep: %s", got)
	}
	if err := f.Run(context.Background(), "somebody-elses", "x"); err == nil {
		t.Error("ran a job under a name that is not carcer's")
	}
	if got := f.vms(); got != "golden somebody-elses" {
		t.Errorf("VMs after the refused run: %s", got)
	}
}

// The runner here does what the real one does with a job whose steps are all
// marked always(): it cuts the hook off at the job's time limit, and runs the
// steps whatever became of the hook.
const hookedRunner = `
export GITHUB_RUN_ID=42
touch "$FAKE_TART/started"
"$ACTIONS_RUNNER_HOOK_JOB_STARTED" &
hook=$!
for ((i = 0; i < 10; i++)); do
  kill -0 $hook 2>/dev/null || break
  sleep 0.1
done
kill -KILL $hook 2>/dev/null
touch "$FAKE_TART/job-ran"
`

func TestJobRunsOnlyWhenTheHostAdmitsThatRun(t *testing.T) {
	for name, c := range map[string]struct {
		allow int64
		ran   bool
	}{
		"the host admits it":           {42, true},
		"the host admits another run":  {43, false},
		"the host never says anything": {0, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, hookedRunner)
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- f.Run(ctx, jobVM, "x") }()
			waitFor(t, func() bool { _, err := os.Stat(filepath.Join(f.root, "started")); return err == nil })
			if c.allow != 0 {
				if err := f.Allow(context.Background(), jobVM, c.allow); err != nil {
					t.Fatal(err)
				}
			}
			<-done
			if _, err := os.Stat(filepath.Join(f.root, "job-ran")); (err == nil) != c.ran {
				t.Errorf("job ran = %v, want %v", err == nil, c.ran)
			}
		})
	}
}

func TestEveryClosedNetworkIsBlockedByPort(t *testing.T) {
	_, block := networkRules([]string{"198.41.0.0/24"})
	rules := strings.Split(block, ",")
	has := func(want string) bool {
		for _, r := range rules {
			if r == want {
				return true
			}
		}
		return false
	}
	for _, network := range append([]string{"198.41.0.0/24"}, closed...) {
		for _, proto := range []string{"tcp", "udp"} {
			if want := "out proto " + proto + " " + network + " port 1:65535"; !has(want) {
				t.Errorf("missing %q", want)
			}
		}
	}
}

func TestMissingTartIsAnError(t *testing.T) {
	err := (&Tart{Binary: "/nonexistent/tart"}).Sweep(context.Background())
	if !errors.Is(err, os.ErrNotExist) && !errors.Is(err, exec.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatal("timed out")
}
