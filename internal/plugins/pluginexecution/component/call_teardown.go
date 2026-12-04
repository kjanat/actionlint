package component

import (
	"context"
	"errors"
	"fmt"
)

type callResource interface {
	Close(context.Context) error
}

// finish closes dependents before providers, and its defers keep later cleanup running after a panic.
func (c *callScope) finish(ctx context.Context, result *error) {
	guest, annotations, input, output := c.guest, c.annotations, c.stdin, c.output
	c.guest, c.annotations, c.stdin, c.output = nil, nil, nil, nil
	cleanup := context.WithoutCancel(ctx)
	files := c.files
	c.files = nil
	invocations := c.invocations
	c.invocations = nil
	prepared := c.prepared
	c.prepared = nil
	environments := c.environments
	c.environments = nil
	repository := c.repository
	c.repository = nil
	guestFailed := false
	defer func() {
		if guestFailed {
			if err := c.plugin.closeEngine(cleanup); err != nil {
				*result = errors.Join(*result, fmt.Errorf("plugin %s: close runtime: %w", c.plugin.path, err))
			}
		}
	}()
	world, hostInstance := c.world, c.host
	c.world, c.host = nil, nil
	defer func() {
		if hostInstance == nil {
			return
		}
		if err := hostInstance.Close(cleanup); err != nil {
			*result = errors.Join(*result, fmt.Errorf("plugin %s: close host imports: %w", c.plugin.path, err))
		}
	}()
	if output != nil {
		defer func() {
			if err := output.flushPendingLineAndReportWriteError(); err != nil {
				*result = errors.Join(*result, c.plugin.failure(ctx, err))
			}
		}()
	}
	defer func() {
		if world == nil {
			return
		}
		// wacogo stops the goroutines that drain guest stdout and stderr when the WASI world closes.
		if err := world.Close(cleanup); err != nil {
			*result = errors.Join(*result, fmt.Errorf("plugin %s: close host imports: %w", c.plugin.path, err))
		}
	}()
	if input != nil {
		defer c.closeResource(cleanup, "stdin", input, result)
	}
	if invocations != nil {
		defer c.closeResource(cleanup, "invocation context", invocations, result)
	}
	if annotations != nil {
		defer c.closeResource(cleanup, "source annotations", annotations, result)
	}
	if files != nil {
		defer c.closeResource(cleanup, "source files", files, result)
	}
	if prepared != nil {
		defer c.closeResource(cleanup, "prepared scripts", prepared, result)
	}
	if environments != nil {
		defer c.closeResource(cleanup, "script environments", environments, result)
	}
	if repository != nil {
		defer c.closeResource(cleanup, "repository objects", repository, result)
	}
	if guest != nil {
		guestFailed = c.closeResource(cleanup, "component", guest, result)
	}
}

func (c *callScope) closeResource(ctx context.Context, name string, resource callResource, result *error) bool {
	if err := resource.Close(context.WithoutCancel(ctx)); err != nil {
		*result = errors.Join(*result, fmt.Errorf("plugin %s: close %s: %w", c.plugin.path, name, err))
		return true
	}
	return false
}

func (c *callScope) discardImports(ctx context.Context) error {
	world, hostInstance := c.world, c.host
	c.world, c.host, c.output = nil, nil, nil
	var errs []error
	if world != nil {
		errs = append(errs, world.Close(ctx))
	}
	if hostInstance != nil {
		errs = append(errs, hostInstance.Close(ctx))
	}
	return errors.Join(errs...)
}
