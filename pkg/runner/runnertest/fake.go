// Package runnertest provides a scripted runner.Fake for tests.
package runnertest

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/manovaspace/orbit-cli/pkg/runner"
)

// Call is one command the fake received.
type Call struct {
	Dir         string
	Name        string
	Args        []string
	Env         []string
	Stdin       string
	Interactive bool
}

type answer struct {
	prefix string
	result runner.Result
	err    error
}

// Fake records calls in order and answers them from scripted prefixes. The
// zero value is ready to use.
type Fake struct {
	mu      sync.Mutex
	calls   []Call
	answers []answer
}

var (
	_ runner.Runner      = (*Fake)(nil)
	_ runner.EnvRunner   = (*Fake)(nil)
	_ runner.Interactive = (*Fake)(nil)
	_ runner.IORunner    = (*Fake)(nil)
)

// On registers an answer for command lines that start with prefix. The first
// matching registration wins.
func (f *Fake) On(prefix string, result runner.Result, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = append(f.answers, answer{prefix: prefix, result: result, err: err})
}

// Run records the call and returns the first registered answer whose prefix
// matches the joined command line.
func (f *Fake) Run(_ context.Context, dir, name string, args ...string) (runner.Result, error) {
	return f.do(Call{Dir: dir, Name: name, Args: args})
}

// RunEnv records the call, including env, and answers it like Run. env is not
// part of the matched command line.
func (f *Fake) RunEnv(_ context.Context, dir string, env []string, name string, args ...string) (runner.Result, error) {
	return f.do(Call{Dir: dir, Name: name, Args: args, Env: env})
}

// RunWithIO records the call, including the stdin content read from the
// spec, and answers it like Run. A cancelled context fails before any answer
// matches, mirroring Exec. Scripted stdout and stderr are written to the
// spec writers when supplied, so streaming callers observe the output.
func (f *Fake) RunWithIO(ctx context.Context, dir string, spec runner.IOSpec, name string, args ...string) (runner.Result, error) {
	stdin := ""
	if spec.Stdin != nil {
		if data, err := io.ReadAll(spec.Stdin); err == nil {
			stdin = string(data)
		}
	}
	line := strings.Join(append([]string{name}, args...), " ")
	if ctx.Err() != nil {
		f.mu.Lock()
		f.calls = append(f.calls, Call{Dir: dir, Name: name, Args: append([]string(nil), args...), Env: copyEnv(spec.Env), Stdin: stdin})
		f.mu.Unlock()
		return runner.Result{ExitCode: -1}, fmt.Errorf("%s: %w", line, ctx.Err())
	}
	res, err := f.do(Call{Dir: dir, Name: name, Args: args, Env: spec.Env, Stdin: stdin})
	if spec.Stdout != nil && res.Stdout != "" {
		_, _ = io.WriteString(spec.Stdout, res.Stdout)
	}
	if spec.Stderr != nil && res.Stderr != "" {
		_, _ = io.WriteString(spec.Stderr, res.Stderr)
	}
	return res, err
}

// RunInteractive records the call with Interactive set and returns the error
// of the first matching answer. No output is produced.
func (f *Fake) RunInteractive(_ context.Context, dir string, env []string, name string, args ...string) error {
	_, err := f.do(Call{Dir: dir, Name: name, Args: args, Env: env, Interactive: true})
	return err
}

// do records c and returns the first registered answer whose prefix matches
// the joined command line.
func (f *Fake) do(c Call) (runner.Result, error) {
	line := strings.Join(append([]string{c.Name}, c.Args...), " ")
	c.Args = append([]string(nil), c.Args...)
	c.Env = copyEnv(c.Env)

	f.mu.Lock()
	f.calls = append(f.calls, c)
	var matched *answer
	for i := range f.answers {
		if strings.HasPrefix(line, f.answers[i].prefix) {
			matched = &f.answers[i]
			break
		}
	}
	f.mu.Unlock()

	if matched == nil {
		return runner.Result{}, fmt.Errorf("runnertest: unexpected command: %s", line)
	}
	return matched.result, matched.err
}

// Calls returns a copy of the recorded calls in execution order.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]Call, len(f.calls))
	for i, c := range f.calls {
		out[i] = Call{
			Dir:         c.Dir,
			Name:        c.Name,
			Args:        append([]string(nil), c.Args...),
			Env:         copyEnv(c.Env),
			Stdin:       c.Stdin,
			Interactive: c.Interactive,
		}
	}
	return out
}

func copyEnv(env []string) []string {
	if env == nil {
		return nil
	}
	return append([]string(nil), env...)
}
