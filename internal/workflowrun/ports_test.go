package workflowrun

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"actionlint.kjanat.dev/v2/internal/integrations/acquisitionhttp"
	"actionlint.kjanat.dev/v2/internal/sandbox/unkernel"
)

func TestPublishedPorts(t *testing.T) {
	t.Parallel()
	kernel := os.Getenv("ACTIONLINT_TEST_KERNEL")
	if kernel == "" {
		kernel = "../../libraries/browser-lsp/node_modules/unkernel/dist/unkernel.wasm"
		if _, err := os.Stat(kernel); os.IsNotExist(err) {
			t.Skip("install the browser workspace dependencies or set ACTIONLINT_TEST_KERNEL")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	image, err := unkernel.Bundle(ctx, kernel, "", true, acquisitionhttp.Connections{})
	if err != nil {
		t.Fatal(err)
	}
	vm, err := unkernel.Open(ctx, image, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer vm.Close()
	r := run{
		ctx:     ctx,
		network: map[string]networkEndpoint{"service-db": {address: "127.0.0.1"}},
		invoke: func(ctx context.Context, c Command) (Result, error) {
			res, err := vm.Exec(ctx, unkernel.Step{Directory: c.Directory, Script: c.Script})
			return Result{Stdout: res.Stdout, Stderr: res.Stderr, Code: res.Code}, err
		},
	}
	serve := `ip link set lo up
mkdir -p ` + engine + `
cat >/tmp/respond <<'SH'
#!/bin/sh
cr=$(printf '\r')
while IFS= read -r line && [ "$line" != "$cr" ]; do :; done
printf 'HTTP/1.0 200 OK\r\nContent-Length: 5\r\nConnection: close\r\n\r\n%s\n' "${0##*-}"
SH
for port in 5432 6379; do
	responder=/tmp/respond-$port
	cp /tmp/respond "$responder"
	chmod +x "$responder"
	nc -lk -s 127.0.0.1 -p "$port" -e "$responder" </dev/null >/dev/null 2>&1 &
done`
	if err := r.system(serve); err != nil {
		t.Fatal(err)
	}
	vars := variables{}
	for _, tc := range []struct {
		declaration, guestPort string
		fixed                  int
	}{
		{"5432/tcp", "5432", 0},
		{"16379:6379/tcp", "6379", 16379},
	} {
		if err := r.publishPort("service-db", tc.declaration, vars); err != nil {
			t.Fatal(err)
		}
		value, err := vars.expression("job.services.db.ports[" + tc.guestPort + "]")
		if err != nil {
			t.Fatal(err)
		}
		port, ok := value.(float64)
		if !ok || port < 1 || port > 65535 || (tc.fixed != 0 && port != float64(tc.fixed)) {
			t.Fatalf("port %s published %+v", tc.declaration, vars)
		}
		got, err := r.guestText(fmt.Sprintf("wget -T 3 -qO- http://127.0.0.1:%d/payload", int(port)))
		if err != nil || got != tc.guestPort+"\n" {
			t.Fatalf("read through %s returned %q, error %v", tc.declaration, got, err)
		}
	}
	for _, declaration := range []string{"16379:5433/tcp", "5432:5433/tcp"} {
		if err := r.publishPort("service-db", declaration, vars); err == nil {
			t.Fatalf("accepted unavailable host port %s", declaration)
		}
		if value, err := vars.expression("job.services.db.ports[5433]"); err != nil || value != nil {
			t.Fatal("advertised an unbound port")
		}
	}
}
