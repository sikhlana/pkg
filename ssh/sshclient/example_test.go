package sshclient_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"testing"
	"time"

	"go.uber.org/fx"
	"golang.org/x/crypto/ssh"

	"go.saifmahmud.name/pkg/config/configvalue"
	"go.saifmahmud.name/pkg/ssh/sshclient"
)

// exampleT lets an example, which has no testing.T, use the test server.
type exampleT struct {
	testing.TB

	cleanups []func()
}

// Helper does nothing.
func (*exampleT) Helper() {}

// Errorf panics with what went wrong.
func (*exampleT) Errorf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }

// FailNow panics.
func (*exampleT) FailNow() { panic("failed") }

// Cleanup runs f when the example is done.
func (e *exampleT) Cleanup(f func()) { e.cleanups = append(e.cleanups, f) }

// TempDir returns a directory removed when the example is done.
func (e *exampleT) TempDir() string {
	dir, err := os.MkdirTemp("", "ssh")
	if err != nil {
		panic(err)
	}

	e.Cleanup(func() { _ = os.RemoveAll(dir) })

	return dir
}

// done runs the cleanups, last first.
func (e *exampleT) done() {
	for _, f := range slices.Backward(e.cleanups) {
		f()
	}
}

func ExampleNewProvider() {
	t := &exampleT{}
	defer t.done()

	host := startServer(t, serverOptions{})
	addr, key, knownHostsFile := host.addr, encode(t, host.user, ""), host.spec(t).Config.KnownHostsFile
	ctx, logger := context.Background(), slog.New(slog.DiscardHandler)

	connect := sshclient.NewProvider(sshclient.ProviderParams{Logger: logger})

	client, err := connect(ctx, sshclient.Spec{
		Config: sshclient.Config{
			Addrs:          []string{addr},
			User:           "deploy",
			Key:            configvalue.Literal(key),
			KnownHostsFile: knownHostsFile,
		},
		ConnectTimeout: 30 * time.Second,
	}, sshclient.WithName("build-host"))
	if err != nil {
		panic(err)
	}
	defer client.Close()

	var out bytes.Buffer

	err = client.Run(ctx, []string{"echo", "it's $HOME"}, sshclient.WithStdout(&out))
	if err != nil {
		panic(err)
	}

	fmt.Print(out.String())
	// Output: it's $HOME
}

// deployConfig is a deploy module's operator config, its host's among it.
type deployConfig struct {
	Host sshclient.Config `mapstructure:"host"`
}

// deployer deploys releases on the host.
type deployer struct {
	host    sshclient.Config
	connect sshclient.Provider
}

// deployerParams is newDeployer's input.
type deployerParams struct {
	fx.In

	Config  deployConfig
	Connect sshclient.Provider
}

// newDeployer returns a deployer that connects for each release.
func newDeployer(p deployerParams) *deployer {
	return &deployer{host: p.Config.Host, connect: p.Connect}
}

// Deploy deploys a release.
func (d *deployer) Deploy(ctx context.Context, release string) error {
	client, err := d.connect(ctx, sshclient.Spec{Config: d.host}, sshclient.WithName("deploy"))
	if err != nil {
		return err
	}
	defer client.Close()

	return client.Run(ctx, []string{"echo", release}, sshclient.WithStdout(os.Stdout))
}

func Example_fx() {
	t := &exampleT{}
	defer t.done()

	config := deployConfig{Host: startServer(t, serverOptions{}).spec(t).Config}

	app := fx.New(
		fx.NopLogger,
		sshclient.Module,
		fx.Supply(config),
		fx.Provide(newDeployer),
		fx.Invoke(func(d *deployer) error { return d.Deploy(context.Background(), "v1.2.3") }),
	)

	if err := app.Err(); err != nil {
		panic(err)
	}

	// Output: v1.2.3
}

func ExampleWithDialContext() {
	t := &exampleT{}
	defer t.done()

	database := startServer(t, serverOptions{})
	bastion := startServer(t, serverOptions{hosts: map[string]string{"db-host.internal:22": database.addr}})
	bastionConfig := bastion.spec(t).Config
	hostConfig := database.specKnowing(t, hostLine("db-host.internal:22", database.options.hostKeys[0])).Config
	hostConfig.Addrs = []string{"db-host.internal:22"}
	ctx, connect := context.Background(), sshclient.NewProvider(sshclient.ProviderParams{})

	first, err := connect(ctx, sshclient.Spec{Config: bastionConfig}, sshclient.WithName("bastion"))
	if err != nil {
		panic(err)
	}
	defer first.Close()

	host, err := connect(ctx, sshclient.Spec{Config: hostConfig}, sshclient.WithDialContext(first.DialContext))
	if err != nil {
		panic(err)
	}
	defer host.Close()

	err = host.Run(ctx, []string{"echo", "behind the bastion"}, sshclient.WithStdout(os.Stdout))
	if err != nil {
		panic(err)
	}

	// Output: behind the bastion
}

func ExampleClient_Run() {
	t := &exampleT{}
	defer t.done()

	ctx := context.Background()
	host := startServer(t, serverOptions{})

	client, err := sshclient.NewProvider(sshclient.ProviderParams{})(ctx, host.spec(t))
	if err != nil {
		panic(err)
	}
	defer client.Close()

	err = client.Run(ctx, []string{"sh", "-c", "echo no space left >&2; exit 3"})

	if exit, ok := errors.AsType[*ssh.ExitError](err); ok {
		fmt.Println(exit.ExitStatus())
	}

	fmt.Println(err)
	// Output:
	// 3
	// running sh: Process exited with status 3: no space left
}

func ExampleClient_SSH() {
	t := &exampleT{}
	defer t.done()

	host := startServer(t, serverOptions{})

	client, err := sshclient.NewProvider(sshclient.ProviderParams{})(context.Background(), host.spec(t))
	if err != nil {
		panic(err)
	}
	defer client.Close()

	session, err := client.SSH().NewSession()
	if err != nil {
		panic(err)
	}
	defer session.Close()

	// The server's shell gets this line as it is, where Run would have quoted it.
	said, err := session.Output(`greeting=hello; echo "$greeting"`)
	if err != nil {
		panic(err)
	}

	fmt.Print(string(said))
	// Output: hello
}

func Example_hostKeyFailures() {
	t := &exampleT{}
	defer t.done()

	host := startServer(t, serverOptions{})
	spec := host.specKnowing(t, hostLine(host.addr, newKey(t, ssh.KeyAlgoED25519)))
	ctx, connect := context.Background(), sshclient.NewProvider(sshclient.ProviderParams{})

	_, err := connect(ctx, spec)

	switch {
	case errors.Is(err, sshclient.ErrHostKeyChanged), errors.Is(err, sshclient.ErrHostKeyRevoked):
		fmt.Println("stop: something else may be answering")
	case errors.Is(err, sshclient.ErrHostKeyUnknown):
		fmt.Println("add the host to the known hosts file")
	case errors.Is(err, sshclient.ErrNoHostKeyAlgorithm):
		fmt.Println("list a key of a type the server has")
	}

	// Output: stop: something else may be answering
}
