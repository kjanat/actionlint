// Package unkernel hosts the upstream unkernel Wasm Linux kernel on wazero.
package unkernel

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sync"

	"github.com/kjanat/wazero"
	"github.com/kjanat/wazero/api"
	"github.com/kjanat/wazero/imports/wasi_snapshot_preview1"
	"github.com/kjanat/wazero/sys"
)

// envModule exports a 128 MiB memory with a fixed maximum, imported as env.memory.
var envModule = []byte{
	0, 97, 115, 109, 1, 0, 0, 0,
	5, 6, 1, 1, 0x80, 0x10, 0x80, 0x10,
	7, 10, 1, 6, 'm', 'e', 'm', 'o', 'r', 'y', 2, 0,
}

type (
	taskKey      struct{}
	kernelTask   struct{ retired bool }
	switchResult struct {
		previous uint64
		retire   bool
	}
)

type scheduler struct {
	ctx     context.Context
	cancel  context.CancelFunc
	parked  map[uint64]chan switchResult
	done    chan error
	workers sync.WaitGroup
}

func (s *scheduler) call(fn api.Function, args ...uint64) {
	task := new(kernelTask)
	s.workers.Go(func() {
		_, err := fn.Call(context.WithValue(s.ctx, taskKey{}, task), args...)
		if task.retired || s.ctx.Err() != nil {
			return
		}
		select {
		case s.done <- err:
		default:
		}
		s.cancel()
	})
}

func (s *scheduler) switchTask(ctx context.Context, module api.Module, args []uint64) {
	if s.ctx.Err() != nil {
		panic("kernel stopped")
	}
	// Each parked call retains its Wasm/Go stack. Handing off the token
	// gives the next task exclusive access to guest memory and this table.
	prev, next := args[0], args[1]
	dead := uint32(args[3]) != 0
	var parked chan switchResult
	if !dead {
		parked = make(chan switchResult, 1)
		s.parked[prev] = parked
	}
	resume := s.parked[next]
	delete(s.parked, next)
	if uint32(args[2]) != 0 {
		if resume != nil {
			resume <- switchResult{retire: true}
		}
		s.call(module.ExportedFunction("ret_from_fork"), prev, next)
	} else {
		if resume == nil {
			panic(fmt.Sprintf("kernel switched to unknown task %#x", next))
		}
		resume <- switchResult{previous: prev}
	}
	if !dead {
		select {
		case result := <-parked:
			if !result.retire {
				args[0] = result.previous
				return
			}
		case <-ctx.Done():
		}
	}
	ctx.Value(taskKey{}).(*kernelTask).retired = true
	panic("kernel task retired")
}

func runKernel(ctx context.Context, kernel []byte, bootFS func([]byte) (fs.FS, error), stdin io.Reader, stdout io.Writer, cmdline string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	runtime := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfig().WithCloseOnContextDone(true).WithCustomSections(true).WithMemoryLimitPages(2048))
	defer runtime.Close(context.Background())
	compiled, err := runtime.CompileModule(ctx, kernel)
	if err != nil {
		return fmt.Errorf("compile unkernel: %w", err)
	}
	var initrd []byte
	for _, section := range compiled.CustomSections() {
		if section.Name() == "unkernel.initrd" {
			initrd = section.Data()
			break
		}
	}
	if len(initrd) == 0 {
		return errors.New("kernel bundle is missing unkernel.initrd")
	}
	boot, err := bootFS(initrd)
	if err != nil {
		return err
	}
	if _, err = runtime.InstantiateWithConfig(ctx, envModule, wazero.NewModuleConfig().WithName("env")); err != nil {
		return err
	}
	if _, err = wasi_snapshot_preview1.Instantiate(ctx, runtime); err != nil {
		return err
	}
	s := scheduler{ctx: ctx, cancel: cancel, done: make(chan error, 1), parked: map[uint64]chan switchResult{}}
	b := runtime.NewHostModuleBuilder("unkernel")
	for _, imp := range compiled.ImportedFunctions() {
		ns, name, _ := imp.Import()
		if ns != "unkernel" {
			continue
		}
		var fn api.GoModuleFunc
		if name == "wasm_switch_to" {
			fn = s.switchTask
		} else {
			val, ok := headlessImport(name)
			if !ok {
				return fmt.Errorf("unsupported unkernel import %s", name)
			}
			fn = func(_ context.Context, _ api.Module, stack []uint64) {
				if len(imp.ResultTypes()) != 0 {
					stack[0] = val
				}
			}
		}
		b.NewFunctionBuilder().WithGoModuleFunction(fn, imp.ParamTypes(), imp.ResultTypes()).Export(name)
	}
	if _, err = b.Instantiate(ctx); err != nil {
		return err
	}
	cfg := wazero.NewModuleConfig().WithName("linux").WithStartFunctions().WithArgs("vmlinux", cmdline).
		WithFSConfig(wazero.NewFSConfig().WithFSMount(boot, "/")).WithStdin(stdin).WithStdout(stdout).WithStderr(stdout).
		WithRandSource(rand.Reader).WithSysWalltime().WithSysNanotime().WithSysNanosleep()
	mod, err := runtime.InstantiateModule(ctx, compiled, cfg)
	if err != nil {
		return fmt.Errorf("instantiate unkernel: %w", err)
	}
	start := mod.ExportedFunction("_start")
	if start == nil || mod.ExportedFunction("ret_from_fork") == nil {
		return errors.New("missing kernel entry points")
	}
	s.call(start)
	select {
	case err = <-s.done:
	case <-ctx.Done():
		select {
		case err = <-s.done:
		default:
			err = ctx.Err()
		}
	}
	cancel()
	s.workers.Wait()
	if e, ok := errors.AsType[*sys.ExitError](err); ok && e.ExitCode() == 0 {
		return nil
	}
	return err
}
