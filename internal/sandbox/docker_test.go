package sandbox

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

// These run against a real Docker Engine when LOUNGE_TEST_DOCKER names one
// (e.g. unix:///var/run/docker.sock) and LOUNGE_TEST_IMAGE an image that has
// sh, coreutils (timeout, chown, sleep) and git, already pulled.
func dockerForTest(t *testing.T) (*Client, string) {
	ep, image := os.Getenv("LOUNGE_TEST_DOCKER"), os.Getenv("LOUNGE_TEST_IMAGE")
	if ep == "" || image == "" {
		t.Skip("set LOUNGE_TEST_DOCKER and LOUNGE_TEST_IMAGE to test against Docker")
	}
	c, err := Dial(ep, "")
	if err != nil {
		t.Fatal(err)
	}
	return c, image
}

func TestDockerSession(t *testing.T) {
	c, image := dockerForTest(t)
	ctx := context.Background()
	info, err := c.Ping(ctx)
	if err != nil || info.APIVersion == "" {
		t.Fatalf("ping: %+v %v", info, err)
	}
	if ok, err := c.HasImage(ctx, image); !ok || err != nil {
		t.Fatalf("image %s: %v %v", image, ok, err)
	}
	if ok, _ := c.HasImage(ctx, "lounge-no-such-image:never"); ok {
		t.Fatal("found a missing image")
	}
	name := "lounge-test-" + strings.ReplaceAll(time.Now().Format("150405.000"), ".", "")
	labels := map[string]string{LabelManaged: "1", LabelSession: name}
	if err := c.CreateVolume(ctx, name, image, "1000:1000", labels); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.RemoveVolume(context.Background(), name); err != nil {
			t.Errorf("c.RemoveVolume: %v", err)
		}
	})
	id, err := c.Create(ctx, Spec{Name: name, Image: image, User: "1000:1000", Volume: name, Labels: labels,
		Limits: Limits{MemoryMB: 256, CPUs: 1, Pids: 128}, Env: []string{"HOME=/tmp"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Remove(context.Background(), id); err != nil {
			t.Errorf("c.Remove: %v", err)
		}
	})
	if err := c.Start(ctx, id); err != nil {
		t.Fatal(err)
	}
	if exists, running, err := c.Running(ctx, id); !exists || !running || err != nil {
		t.Fatalf("running: %v %v %v", exists, running, err)
	}
	if m, err := c.Managed(ctx); err != nil || !m[id] {
		t.Fatalf("managed: %v %v", m, err)
	}

	run := func(cmd string, timeout time.Duration) ExecResult {
		t.Helper()
		res, err := c.Exec(ctx, id, ExecSpec{Cmd: []string{"sh", "-c", cmd}, Timeout: timeout})
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		return res
	}
	// Who and where: not root, no capabilities, in the workspace, which it owns.
	res := run(`id -u; pwd; touch made-here && ls -l made-here | cut -c1-10; grep CapEff /proc/self/status; echo err >&2; exit 3`, 30*time.Second)
	if res.ExitCode != 3 || !strings.Contains(res.Output, "1000\n/workspace\n-rw-") || !strings.Contains(res.Output, "CapEff:\t0000000000000000") || !strings.Contains(res.Output, "err") {
		t.Fatalf("identity: %+v", res)
	}
	// No network.
	if res := run(`cat /sys/class/net/*/operstate 2>/dev/null | tr '\n' ' '; ls /sys/class/net`, 10*time.Second); strings.Contains(res.Output, "eth0") {
		t.Fatalf("has a network: %q", res.Output)
	}
	// Time limit kills it.
	res = run(`echo start; sleep 30; echo never`, 2*time.Second)
	if !res.TimedOut || strings.Contains(res.Output, "never") || res.Duration > 10*time.Second {
		t.Fatalf("timeout: %+v", res)
	}
	// Long output keeps the start and end.
	res, _ = c.Exec(ctx, id, ExecSpec{Cmd: []string{"sh", "-c", "seq 1 200000"}, Limit: 4000})
	if !res.Truncated || !strings.HasPrefix(res.Output, "1\n2\n") || !strings.HasSuffix(res.Output, "200000\n") || len(res.Output) > 4200 {
		t.Fatalf("capped: %d %v %q…", len(res.Output), res.Truncated, res.Output[:20])
	}
	// Files in and out, with folders, owned by the session's user.
	if err := c.WriteFiles(ctx, id, Workspace, []File{{Path: "src/app/main.py", Data: []byte("print('hi')\n")}, {Path: "README.md", Data: []byte("# t")}}, 1000, 1000); err != nil {
		t.Fatal(err)
	}
	if res := run(`python3 src/app/main.py 2>/dev/null || cat src/app/main.py; stat -c %u src/app/main.py src/app`, 10*time.Second); !strings.Contains(res.Output, "1000\n1000") {
		t.Fatalf("written files: %q", res.Output)
	}
	data, err := c.ReadFile(ctx, id, Workspace+"/src/app/main.py")
	if err != nil || string(data) != "print('hi')\n" {
		t.Fatalf("read: %q %v", data, err)
	}
	if _, err := c.ReadFile(ctx, id, Workspace+"/nope.txt"); err == nil || !strings.Contains(err.Error(), "doesn't exist") {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := c.ReadFile(ctx, id, Workspace+"/src"); err == nil || !strings.Contains(err.Error(), "folder") {
		t.Fatalf("folder: %v", err)
	}
	// The workspace survives a stop (and archives work while stopped).
	if err := c.Stop(ctx, id); err != nil {
		t.Fatal(err)
	}
	rc, err := c.Archive(ctx, id, Workspace)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	tr := tar.NewReader(rc)
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, h.Name)
	}
	rc.Close()
	if !strings.Contains(strings.Join(names, " "), "workspace/src/app/main.py") {
		t.Fatalf("archive: %v", names)
	}
	if err := c.Start(ctx, id); err != nil {
		t.Fatalf("c.Start: %v", err)
	}
	if res := run(`cat README.md`, 10*time.Second); res.Output != "# t" {
		t.Fatalf("after restart: %q", res.Output)
	}
	_ = bytes.MinRead
	_ = io.EOF
}
