// Package infracli implements the dev command port. Run goes through
// runner.Runner; Stream attaches the process to the terminal for logs.
package infracli

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/manovaspace/orbit-cli/pkg/clierr"
	"github.com/manovaspace/orbit-cli/pkg/runner"
)

// Commands runs the orbit-infra scripts and docker compose.
type Commands struct {
	Runner runner.Runner
	Out    io.Writer
	ErrOut io.Writer
	Stdin  io.Reader
}

// New builds Commands over r, writing captured output to out/errOut.
func New(r runner.Runner, out, errOut io.Writer) *Commands {
	return &Commands{Runner: r, Out: out, ErrOut: errOut, Stdin: os.Stdin}
}

// Run executes a finite command and forwards its captured output.
func (c *Commands) Run(ctx context.Context, dir, name string, args ...string) error {
	res, err := c.Runner.Run(ctx, dir, name, args...)
	if c.Out != nil && res.Stdout != "" {
		_, _ = io.WriteString(c.Out, res.Stdout)
	}
	if c.ErrOut != nil && res.Stderr != "" {
		_, _ = io.WriteString(c.ErrOut, res.Stderr)
	}
	return err
}

// Stream attaches the process to the terminal through runner.IORunner, so
// an unbounded stream (logs -f) stays live instead of buffering.
func (c *Commands) Stream(ctx context.Context, dir, name string, args ...string) error {
	ioRunner, ok := c.Runner.(runner.IORunner)
	if !ok {
		return clierr.Tool(fmt.Sprintf("cannot stream %s: runner lacks stream support", name))
	}
	_, err := ioRunner.RunWithIO(ctx, dir, runner.IOSpec{
		Stdin:  c.Stdin,
		Stdout: c.Out,
		Stderr: c.ErrOut,
	}, name, args...)
	return err
}
