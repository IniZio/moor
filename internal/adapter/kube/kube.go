// Package kube wraps the kubectl binary for one namespace. It is the only
// way the runner reaches Kubernetes: go.mod carries no client-go.
package kube

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Kube runs kubectl against one namespace.
type Kube struct {
	Namespace string
	Kubectl   string   // binary; "kubectl" when empty
	Env       []string // extra KEY=VALUE entries added to the process environment
}

// Object is one pod or PVC read back from the cluster.
type Object struct {
	Kind   string // "Pod" or "PersistentVolumeClaim"
	Name   string
	Labels map[string]string
	Phase  string
	Ready  bool   // pods only: the Ready condition is True
	Killed string // pods only: why the first container last ended, as the kubelet words it, such as OOMKilled
	NoNode string

	// Claims only: the storage asked for and the storage the volume has, in bytes, 0 when unread, and why its last resize
	// failed, or "".
	Requested, Capacity int64
	ResizeFailed        string
}

func (k Kube) bin() string {
	if k.Kubectl == "" {
		return "kubectl"
	}
	return k.Kubectl
}

func (k Kube) cmd(ctx context.Context, args ...string) *exec.Cmd {
	if k.Namespace != "" {
		args = append([]string{"-n", k.Namespace}, args...)
	}
	c := exec.CommandContext(ctx, k.bin(), args...)
	c.Env = append(os.Environ(), k.Env...)
	return c
}

// run executes kubectl and returns stdout. On failure the error carries
// kubectl's stderr verbatim.
func (k Kube) run(ctx context.Context, stdin []byte, args ...string) (string, error) {
	c := k.cmd(ctx, args...)
	if stdin != nil {
		c.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("kubectl %s: %s", strings.Join(args, " "), msg)
	}
	return out.String(), nil
}

// Create makes the object in manifest. An object of that name that exists is left as it is, never updated: a change to
// a live pod's image restarts its container.
func (k Kube) Create(ctx context.Context, manifest []byte) error {
	_, err := k.run(ctx, manifest, "create", "-f", "-")
	if err != nil && strings.Contains(err.Error(), "AlreadyExists") {
		return nil
	}
	return err
}

// Label sets labels on one object, overwriting any it has. Labels are metadata, so a pod's containers keep running.
func (k Kube) Label(ctx context.Context, kind, name string, labels map[string]string) error {
	args := []string{"label", "--overwrite", kind, name}
	for _, key := range slices.Sorted(maps.Keys(labels)) {
		args = append(args, key+"="+labels[key])
	}
	_, err := k.run(ctx, nil, args...)
	return err
}

// Delete removes one object; an object that is already gone is not an error.
func (k Kube) Delete(ctx context.Context, kind, name string) error {
	_, err := k.run(ctx, nil, "delete", kind, name, "--ignore-not-found")
	if err != nil && strings.Contains(err.Error(), "NotFound") {
		return nil
	}
	return err
}

// ended is a container state that may hold how the container terminated.
type ended struct {
	Terminated struct {
		Reason string `json:"reason"`
	} `json:"terminated"`
}

type containerStatus struct {
	State     ended `json:"state"`
	LastState ended `json:"lastState"`
}

// killedOf is why the first container last terminated, or "".
func killedOf(cs []containerStatus) string {
	if len(cs) == 0 {
		return ""
	}
	return cmp.Or(cs[0].LastState.Terminated.Reason, cs[0].State.Terminated.Reason)
}

// List returns the pods and PVCs that match the label selector.
func (k Kube) List(ctx context.Context, selector string) ([]Object, error) {
	out, err := k.run(ctx, nil, "get", "pods,pvc", "-l", selector, "-o", "json")
	if err != nil {
		return nil, err
	}
	var doc struct {
		Items []struct {
			Kind     string `json:"kind"`
			Metadata struct {
				Name   string            `json:"name"`
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
			Spec   claimSpec `json:"spec"`
			Status struct {
				claimStatus
				Phase             string            `json:"phase"`
				Conditions        []condition       `json:"conditions"`
				ContainerStatuses []containerStatus `json:"containerStatuses"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return nil, fmt.Errorf("kubectl get: parse: %w", err)
	}
	objs := make([]Object, 0, len(doc.Items))
	for _, it := range doc.Items {
		o := Object{Kind: it.Kind, Name: it.Metadata.Name, Labels: it.Metadata.Labels, Phase: it.Status.Phase}
		for _, c := range it.Status.Conditions {
			switch {
			case c.Type == "Ready" && c.Status == "True":
				o.Ready = true
			case c.Type == "PodScheduled" && c.Status == "False":
				o.NoNode = cmp.Or(c.Message, "no node takes it")
			}
		}
		o.Killed = killedOf(it.Status.ContainerStatuses)
		o.Requested, _ = Bytes(it.Spec.Resources.Requests.Storage)
		o.Capacity, _ = Bytes(it.Status.Capacity.Storage)
		o.ResizeFailed = resizeFailed(it.Status.Conditions, it.Status.AllocatedResourceStatuses.Storage)
		objs = append(objs, o)
	}
	return objs, nil
}

// Exec runs argv in the pod's container and returns its stdout.
func (k Kube) Exec(ctx context.Context, pod string, argv ...string) (string, error) {
	return k.run(ctx, nil, append([]string{"exec", pod, "--"}, argv...)...)
}

// WaitReady blocks until the pod is Ready or timeout passes, and then says why the pod is not.
func (k Kube) WaitReady(ctx context.Context, pod string, timeout time.Duration) error {
	_, err := k.run(ctx, nil, "wait", "--for=condition=Ready", "pod/"+pod, "--timeout="+timeout.String())
	if err == nil {
		return nil
	}
	if why := k.notReady(ctx, pod); why != "" {
		return fmt.Errorf("not ready after %s: %s", timeout, why)
	}
	return err
}

var forwardLine = regexp.MustCompile(`Forwarding from 127\.0\.0\.1:(\d+)`)

// Forward is a running port-forward: Port is the local port, Stop kills the
// child, and Done closes once the child has exited.
type Forward struct {
	Port int
	Stop func()
	Done <-chan struct{}
}

// PortForward forwards a free local port to the pod's remote port. If the
// child exits before it reports a port, the error carries its stderr. The
// forward is not restarted; the caller decides.
func (k Kube) PortForward(ctx context.Context, pod string, remote int) (Forward, error) {
	c := k.cmd(ctx, "port-forward", "pod/"+pod, fmt.Sprintf(":%d", remote))
	var errb bytes.Buffer
	c.Stderr = &errb
	stdout, err := c.StdoutPipe()
	if err != nil {
		return Forward{}, fmt.Errorf("kubectl port-forward: %w", err)
	}
	if err := c.Start(); err != nil {
		return Forward{}, fmt.Errorf("kubectl port-forward: %w", err)
	}
	stop := func() { _ = c.Process.Kill() }
	ports := make(chan int, 1)
	done := make(chan error, 1)
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		found := scanPort(stdout, func(p int) { ports <- p })
		werr := c.Wait()
		if !found {
			done <- exitError(errb.String(), werr)
		}
	}()
	select {
	case p := <-ports:
		return Forward{Port: p, Stop: stop, Done: exited}, nil
	case err := <-done:
		return Forward{}, err
	case <-ctx.Done():
		stop()
		return Forward{}, fmt.Errorf("kubectl port-forward: %w", ctx.Err())
	}
}

// scanPort reports the port from the first matching line, then drains the
// pipe so the child never blocks. It returns false when none appears.
func scanPort(r io.Reader, found func(int)) bool {
	sc := bufio.NewScanner(r)
	ok := false
	for sc.Scan() {
		if ok {
			continue
		}
		if m := forwardLine.FindStringSubmatch(sc.Text()); m != nil {
			port, _ := strconv.Atoi(m[1])
			found(port)
			ok = true
		}
	}
	return ok
}

func exitError(stderr string, werr error) error {
	msg := strings.TrimSpace(stderr)
	if msg == "" {
		msg = "exited before forwarding"
		if werr != nil {
			msg = werr.Error()
		}
	}
	return errors.New("kubectl port-forward: " + msg)
}
