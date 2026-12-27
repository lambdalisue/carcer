package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const valid = `
actors = ["me"]

[app]
client_id = "Iv1"
private_key_file = "key.pem"

[vm]
golden = "carcer-golden"

[[owner]]
name = "arto-app"
installation_id = 7
repositories = ["Arto"]

[[workflow]]
event = "release"
path = ".github/workflows/release.yml"
ref = "v*"
`

func write(t *testing.T, text string, keyMode os.FileMode) string {
	t.Helper()
	dir := t.TempDir()
	key := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(key, []byte("key"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(key, keyMode); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestDefaultsAndPaths(t *testing.T) {
	c, err := Load(write(t, valid, 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if c.VM.Max != 2 || c.VM.CPUs != 6 || c.VM.MemoryMB != 16384 || c.JobTimeout.Duration != 90*time.Minute || c.Label != "carcer" {
		t.Errorf("defaults: %+v", c)
	}
	if c.Owners[0].RunnerGroup != "Default" {
		t.Errorf("runner group = %q", c.Owners[0].RunnerGroup)
	}
	key, err := c.App.PrivateKey()
	if err != nil || string(key) != "key" {
		t.Errorf("the key next to the config file: %q, %v", key, err)
	}
	if got := c.Repositories(); len(got) != 1 || got[0] != "arto-app/Arto" {
		t.Errorf("repositories = %v", got)
	}
}

func TestAKeyOthersCanReadIsRefused(t *testing.T) {
	for _, mode := range []os.FileMode{0o640, 0o604} {
		c, err := Load(write(t, valid, mode))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.App.PrivateKey(); err == nil {
			t.Errorf("read a key with mode %o", mode)
		}
	}
}

func TestMistakesStopTheStart(t *testing.T) {
	replace := func(from, to string) string {
		if !strings.Contains(valid, from) {
			t.Fatalf("%q is not in the valid configuration", from)
		}
		return strings.Replace(valid, from, to, 1)
	}
	for name, text := range map[string]string{
		"an unknown setting":                     replace("actors", "actorz"),
		"an unsafe event":                        replace(`event = "release"`, `event = "pull_request"`),
		"more VMs than macOS allows":             replace("[vm]", "[vm]\nmax = 3"),
		"no VM at all":                           replace("[vm]", "[vm]\nmax = -1"),
		"no golden image":                        replace(`golden = "carcer-golden"`, ""),
		"a golden image carcer would sweep away": replace("carcer-golden", "carcer-job-golden"),
		"no installation":                        replace("installation_id = 7", ""),
		"no client ID":                           replace(`client_id = "Iv1"`, ""),
		"no key file":                            replace(`private_key_file = "key.pem"`, ""),
		"an owner without a name":                replace(`name = "arto-app"`, ""),
		"a closed network that is no network":    replace("[vm]", "[vm]\nclosed_networks = [\"office\"]"),
		"a negative time limit":                  "job_timeout = \"-1m\"\n" + valid,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(write(t, text, 0o600)); err == nil {
				t.Error("accepted")
			}
		})
	}
}
