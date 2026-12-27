// Command carcer runs GitHub Actions release jobs in disposable macOS VMs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"syscall"

	"github.com/lambdalisue/carcer/internal/config"
	"github.com/lambdalisue/carcer/internal/github"
)

const usage = `usage: carcer [-config <file>] <command>

  serve           run admitted jobs until interrupted
  admit <run URL> say whether a workflow run would be admitted, and run nothing
  check           read the configuration and say what is wrong with it
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, "carcer:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	flags := flag.NewFlagSet("carcer", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	path := flags.String("config", filepath.Join(home, ".config", "carcer", "config.toml"), "")
	if err := flags.Parse(args); err != nil {
		return err
	}
	command, rest := flags.Arg(0), flags.Args()
	want := map[string]int{"serve": 1, "check": 1, "admit": 2}[command]
	if want == 0 || len(rest) != want {
		flags.Usage()
		return errors.New("no such command, or the wrong number of arguments")
	}
	c, err := config.Load(*path)
	if err != nil {
		return err
	}
	switch command {
	case "serve":
		return serve(ctx, c, slog.New(slog.NewJSONHandler(os.Stderr, nil)))
	case "admit":
		return admit(ctx, c, rest[1])
	default:
		if _, err := c.App.PrivateKey(); err != nil {
			return err
		}
		fmt.Println("the configuration is valid")
		return nil
	}
}

var runURL = regexp.MustCompile(`^https://github\.com/([\w.-]+/[\w.-]+)/actions/runs/(\d+)`)

// admit reads the run anonymously, so rules can be tried before the App exists.
func admit(ctx context.Context, c *config.Config, url string) error {
	m := runURL.FindStringSubmatch(url)
	if m == nil {
		return fmt.Errorf("%q is not the URL of a workflow run", url)
	}
	id, err := strconv.ParseInt(m[2], 10, 64)
	if err != nil {
		return err
	}
	p, err := c.Policy()
	if err != nil {
		return err
	}
	r, err := (&github.Client{}).Run(ctx, m[1], id)
	if err != nil {
		return err
	}
	if err := p.Admit(r); err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	fmt.Println("admitted")
	return nil
}
