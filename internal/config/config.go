// Package config reads the file that says who may use the Mac.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lambdalisue/carcer/internal/policy"
	"github.com/lambdalisue/carcer/internal/tart"
	"github.com/pelletier/go-toml/v2"
)

// macOS runs at most two macOS guests at a time.
const maxVMs = 2

// Config is the whole file.
type Config struct {
	Label      string            `toml:"label"`
	Actors     []string          `toml:"actors"`
	JobTimeout Duration          `toml:"job_timeout"`
	App        App               `toml:"app"`
	VM         VM                `toml:"vm"`
	Owners     []Owner           `toml:"owner"`
	Workflows  []policy.Workflow `toml:"workflow"`

	// LockFile is held while carcer serves.
	LockFile string `toml:"-"`
}

// App is the GitHub App carcer acts as.
type App struct {
	ClientID       string `toml:"client_id"`
	PrivateKeyFile string `toml:"private_key_file"`
}

// VM describes the guests.
type VM struct {
	Golden         string   `toml:"golden"`
	Max            int      `toml:"max"`
	CPUs           int      `toml:"cpus"`
	MemoryMB       int      `toml:"memory_mb"`
	Tart           string   `toml:"tart"`
	ClosedNetworks []string `toml:"closed_networks"`
}

// Owner is an organization whose repositories may use the Mac.
type Owner struct {
	Name           string   `toml:"name"`
	InstallationID int64    `toml:"installation_id"`
	RunnerGroup    string   `toml:"runner_group"`
	Repositories   []string `toml:"repositories"`
}

// Duration is written like "90m".
type Duration struct{ time.Duration }

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(text []byte) (err error) {
	d.Duration, err = time.ParseDuration(string(text))
	return err
}

// Load reads and checks the file.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c := &Config{
		Label:      "carcer",
		JobTimeout: Duration{90 * time.Minute},
		VM:         VM{Max: maxVMs, CPUs: 6, MemoryMB: 16384, Tart: "tart"},
	}
	if err := toml.NewDecoder(bytes.NewReader(data)).DisallowUnknownFields().Decode(c); err != nil {
		var strict *toml.StrictMissingError
		if errors.As(err, &strict) {
			return nil, fmt.Errorf("%s: unknown setting:\n%s", path, strict.String())
		}
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.LockFile = path + ".lock"
	for i := range c.Owners {
		if c.Owners[i].RunnerGroup == "" {
			c.Owners[i].RunnerGroup = "Default"
		}
	}
	if f := c.App.PrivateKeyFile; f != "" && !filepath.IsAbs(f) {
		c.App.PrivateKeyFile = filepath.Join(filepath.Dir(path), f)
	}
	if err := c.check(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c *Config) check() error {
	if c.Label == "" {
		return errors.New("label is empty")
	}
	if c.JobTimeout.Duration <= 0 {
		return errors.New("job_timeout must be positive")
	}
	if c.App.ClientID == "" || c.App.PrivateKeyFile == "" {
		return errors.New("app needs client_id and private_key_file")
	}
	if c.VM.Golden == "" {
		return errors.New("vm needs golden, the VM to clone")
	}
	if strings.HasPrefix(c.VM.Golden, tart.Prefix) {
		return fmt.Errorf("vm.golden must not start with %s: carcer destroys such VMs", tart.Prefix)
	}
	if c.VM.Max < 1 || c.VM.Max > maxVMs {
		return fmt.Errorf("vm.max must be between 1 and %d, as many as macOS runs", maxVMs)
	}
	if c.VM.CPUs < 1 || c.VM.MemoryMB < 1 {
		return errors.New("vm.cpus and vm.memory_mb must be positive")
	}
	for _, n := range c.VM.ClosedNetworks {
		if p, err := netip.ParsePrefix(n); err != nil || !p.Addr().Is4() {
			return fmt.Errorf("vm.closed_networks: %q is not an IPv4 network such as 203.0.113.0/24", n)
		}
	}
	for _, o := range c.Owners {
		if o.Name == "" || o.InstallationID == 0 {
			return errors.New("every owner needs name and installation_id")
		}
	}
	_, err := c.Policy()
	return err
}

// Policy returns the rules of the file.
func (c *Config) Policy() (*policy.Policy, error) {
	return policy.New(c.Repositories(), c.Actors, c.Workflows)
}

// Repositories lists what every owner allows, as owner/name.
func (c *Config) Repositories() []string {
	var all []string
	for _, o := range c.Owners {
		for _, r := range o.Repositories {
			all = append(all, o.Name+"/"+r)
		}
	}
	return all
}

// PrivateKey reads the App's key, unless other accounts of the Mac can too.
func (a App) PrivateKey() ([]byte, error) {
	info, err := os.Stat(a.PrivateKeyFile)
	if err != nil {
		return nil, err
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		return nil, fmt.Errorf("%s can be read by others (mode %o): run chmod 600 on it", a.PrivateKeyFile, mode)
	}
	return os.ReadFile(a.PrivateKeyFile)
}
