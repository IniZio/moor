package kube

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// fake writes a kubectl stand-in that appends its argv (and stdin) to a log
// and runs body.
func fake(t *testing.T, body string) (Kube, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "argv")
	script := "#!/bin/sh\necho \"$*\" >> " + log + "\n" + body + "\n"
	bin := filepath.Join(dir, "kubectl")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return Kube{Namespace: "moor-boxes", Kubectl: bin}, log
}

func argv(t *testing.T, log string) string {
	t.Helper()
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCreatePipesManifest(t *testing.T) {
	k, log := fake(t, "cat >> "+"$0.stdin")
	if err := k.Create(context.Background(), []byte("kind: Pod\n")); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); !strings.Contains(got, "-n moor-boxes create -f -") {
		t.Fatalf("argv %q", got)
	}
	in, _ := os.ReadFile(k.Kubectl + ".stdin")
	if string(in) != "kind: Pod\n" {
		t.Fatalf("stdin %q", in)
	}
}

// An object that exists is left as it is: a live pod whose image or spec changed would restart.
func TestCreateLeavesExistingObject(t *testing.T) {
	k, log := fake(t, "echo 'Error from server (AlreadyExists): error when creating \"STDIN\": pods \"moor-t1\" already exists' >&2; exit 1")
	if err := k.Create(context.Background(), []byte("kind: Pod\n")); err != nil {
		t.Fatalf("err %v, want an existing object to be fine", err)
	}
	if got := argv(t, log); strings.Contains(got, "apply") || strings.Contains(got, "patch") || strings.Contains(got, "replace") {
		t.Fatalf("argv %q changes the object", got)
	}
}

func TestLabelOverwrites(t *testing.T) {
	k, log := fake(t, "exit 0")
	if err := k.Label(context.Background(), "pod", "moor-t1", map[string]string{"moor.run": "3", "moor.gen": "2"}); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); !strings.Contains(got, "-n moor-boxes label --overwrite pod moor-t1 moor.gen=2 moor.run=3") {
		t.Fatalf("argv %q", got)
	}
}

func TestErrorCarriesStderr(t *testing.T) {
	k, _ := fake(t, "echo 'boom: forbidden' >&2; exit 1")
	err := k.Create(context.Background(), []byte("x"))
	if err == nil || !strings.Contains(err.Error(), "boom: forbidden") {
		t.Fatalf("err %v", err)
	}
}

func TestDeleteIgnoresNotFound(t *testing.T) {
	k, log := fake(t, "echo 'Error from server (NotFound): pods \"x\" not found' >&2; exit 1")
	if err := k.Delete(context.Background(), "pod", "x"); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); !strings.Contains(got, "delete pod x --ignore-not-found") {
		t.Fatalf("argv %q", got)
	}
	k2, _ := fake(t, "echo 'denied' >&2; exit 1")
	if err := k2.Delete(context.Background(), "pod", "x"); err == nil {
		t.Fatal("want error")
	}
}

func TestListParses(t *testing.T) {
	k, log := fake(t, `cat <<'EOF'
{"items":[
{"kind":"Pod","metadata":{"name":"moor-t1","labels":{"moor.task":"t1"}},"status":{"phase":"Running","conditions":[{"type":"Ready","status":"True"}]}},
{"kind":"Pod","metadata":{"name":"moor-t2","labels":{}},"status":{"phase":"Pending","conditions":[{"type":"Ready","status":"False"}]}},
{"kind":"PersistentVolumeClaim","metadata":{"name":"moor-t1","labels":{"moor.task":"t1"}},"status":{"phase":"Bound"}}
]}
EOF`)
	objs, err := k.List(context.Background(), "moor.product=moor")
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 3 || objs[0].Kind != "Pod" || !objs[0].Ready || objs[0].Phase != "Running" || objs[0].Labels["moor.task"] != "t1" {
		t.Fatalf("objs %+v", objs)
	}
	if objs[1].Ready || objs[2].Kind != "PersistentVolumeClaim" || objs[2].Phase != "Bound" {
		t.Fatalf("objs %+v", objs)
	}
	if got := argv(t, log); !strings.Contains(got, "get pods,pvc -l moor.product=moor -o json") {
		t.Fatalf("argv %q", got)
	}
}

func TestWaitReady(t *testing.T) {
	k, log := fake(t, "exit 0")
	if err := k.WaitReady(context.Background(), "moor-t1", 90*time.Second); err != nil {
		t.Fatal(err)
	}
	if got := argv(t, log); !strings.Contains(got, "wait --for=condition=Ready pod/moor-t1 --timeout=1m30s") {
		t.Fatalf("argv %q", got)
	}
	k2, _ := fake(t, "echo 'error: timed out waiting for the condition on pods/moor-t1' >&2; exit 1")
	err := k2.WaitReady(context.Background(), "moor-t1", time.Second)
	if err == nil || !strings.Contains(err.Error(), "timed out waiting for the condition") {
		t.Fatalf("err %v", err)
	}
}

func TestWaitReadySaysWhyThePodIsNot(t *testing.T) {
	for name, c := range map[string]struct{ status, want string }{
		"no node has room": {
			`{"phase":"Pending","conditions":[{"type":"PodScheduled","status":"False","message":"0/5 nodes are available: 5 Insufficient memory."}]}`,
			"not ready after 5m0s: no node took it. 0/5 nodes are available: 5 Insufficient memory.",
		},
		"the image does not pull": {
			`{"conditions":[{"type":"PodScheduled","status":"True"},{"type":"Ready","status":"False","message":"containers with unready status: [box]"}],"containerStatuses":[{"state":{"waiting":{"reason":"ImagePullBackOff","message":"Back-off pulling image"}}}]}`,
			"not ready after 5m0s: ImagePullBackOff: Back-off pulling image",
		},
		"the container runs and is not ready": {
			`{"conditions":[{"type":"Ready","status":"False","message":"containers with unready status: [box]"}],"containerStatuses":[{"state":{}}]}`,
			"not ready after 5m0s: containers with unready status: [box]",
		},
		"the pod says nothing": {`{"phase":"Pending"}`, "timed out waiting"},
	} {
		k, _ := fake(t, `case "$*" in *" wait "*) echo 'error: timed out waiting' >&2; exit 1;; esac; echo '{"status":`+c.status+`}'`)
		err := k.WaitReady(context.Background(), "moor-t1", 5*time.Minute)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", name, err, c.want)
		}
	}
}

func TestPortForwardParsesPort(t *testing.T) {
	k, log := fake(t, "echo 'Forwarding from 127.0.0.1:43211 -> 2375'; echo 'Forwarding from [::1]:43211 -> 2375'; exec sleep 30")
	fw, err := k.PortForward(context.Background(), "moor-t1", 2375)
	if err != nil {
		t.Fatal(err)
	}
	defer fw.Stop()
	if fw.Port != 43211 {
		t.Fatalf("port %d", fw.Port)
	}
	if got := argv(t, log); !strings.Contains(got, "port-forward pod/moor-t1 :2375") {
		t.Fatalf("argv %q", got)
	}
}

func TestPortForwardEarlyExit(t *testing.T) {
	k, _ := fake(t, "echo 'error: pod not found' >&2; exit 1")
	_, err := k.PortForward(context.Background(), "moor-t1", 2375)
	if err == nil || !strings.Contains(err.Error(), "pod not found") {
		t.Fatalf("err %v", err)
	}
}

func TestPortForwardDoneAfterExit(t *testing.T) {
	k, _ := fake(t, "echo 'Forwarding from 127.0.0.1:43211 -> 2375'; exit 1")
	fw, err := k.PortForward(context.Background(), "moor-t1", 2375)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-fw.Done:
	case <-time.After(5 * time.Second):
		t.Fatal("Done stayed open after the forward exited")
	}
}

func spec() PodSpec {
	return PodSpec{Prefix: "moor", Task: "t1", Run: "r1", Gen: "3", Box: "b1", Image: "reg/boxhost:1", Memory: "8Gi", CPU: "4"}
}

func TestBoxPodGolden(t *testing.T) {
	var pod map[string]any
	if err := json.Unmarshal(BoxPod(spec()), &pod); err != nil {
		t.Fatal(err)
	}
	meta := pod["metadata"].(map[string]any)
	if meta["name"] != "moor-t1" {
		t.Fatalf("name %v", meta["name"])
	}
	want := map[string]string{"moor.product": "moor", "moor.task": "t1", "moor.run": "r1", "moor.gen": "3", "moor.box": "b1"}
	for k, v := range want {
		if meta["labels"].(map[string]any)[k] != v {
			t.Fatalf("label %s = %v", k, meta["labels"].(map[string]any)[k])
		}
	}
	checkPodSpec(t, pod["spec"].(map[string]any))
}

func checkPodSpec(t *testing.T, sp map[string]any) {
	t.Helper()
	if sp["hostUsers"] != false || sp["automountServiceAccountToken"] != false || sp["terminationGracePeriodSeconds"] != float64(30) {
		t.Fatalf("spec %v", sp)
	}
	c := sp["containers"].([]any)[0].(map[string]any)
	if c["image"] != "reg/boxhost:1" || c["securityContext"].(map[string]any)["privileged"] != true {
		t.Fatalf("container %v", c)
	}
	lim := c["resources"].(map[string]any)["limits"].(map[string]any)
	if lim["memory"] != "8Gi" || lim["cpu"] != "4" {
		t.Fatalf("limits %v", lim)
	}
	checkReadiness(t, c)
	vm := c["volumeMounts"].([]any)[0].(map[string]any)
	if vm["mountPath"] != "/var/lib/docker" {
		t.Fatalf("mount %v", vm)
	}
	claim := sp["volumes"].([]any)[0].(map[string]any)["persistentVolumeClaim"].(map[string]any)["claimName"]
	if claim != "moor-t1" || vm["name"] != sp["volumes"].([]any)[0].(map[string]any)["name"] {
		t.Fatalf("volume %v", sp["volumes"])
	}
}

func TestBoxPodVMGolden(t *testing.T) {
	s := spec()
	s.Shape = ShapeVM
	s.Image = "reg/vmhost:1"
	s.Guest = 8 << 30
	var pod map[string]any
	if err := json.Unmarshal(BoxPod(s), &pod); err != nil {
		t.Fatal(err)
	}
	if pod["metadata"].(map[string]any)["name"] != "moor-t1" {
		t.Fatalf("metadata %v", pod["metadata"])
	}
	sp := pod["spec"].(map[string]any)
	if sp["hostUsers"] != true || sp["automountServiceAccountToken"] != false || sp["terminationGracePeriodSeconds"] != float64(300) {
		t.Fatalf("spec %v", sp)
	}
	if got := sp["securityContext"]; !reflect.DeepEqual(got, map[string]any{"supplementalGroups": []any{float64(994)}}) {
		t.Fatalf("pod securityContext %v", got)
	}
	cs := sp["containers"].([]any)
	if len(cs) != 1 {
		t.Fatalf("containers %v", cs)
	}
	c := cs[0].(map[string]any)
	if c["name"] != "vmhost" || c["image"] != "reg/vmhost:1" {
		t.Fatalf("container %v", c)
	}
	checkVMContainer(t, sp, c)
}

func checkVMContainer(t *testing.T, sp, c map[string]any) {
	t.Helper()
	wantSec := map[string]any{
		"privileged":               false,
		"allowPrivilegeEscalation": false,
		"runAsUser":                float64(0),
		"seccompProfile":           map[string]any{"type": "RuntimeDefault"},
		"capabilities":             map[string]any{"drop": []any{"ALL"}, "add": []any{"NET_ADMIN", "SYS_ADMIN", "SETFCAP"}},
	}
	if !reflect.DeepEqual(c["securityContext"], wantSec) {
		t.Fatalf("securityContext %v", c["securityContext"])
	}
	wantLim := map[string]any{"memory": "8464Mi", "cpu": "4", "devic.es/kvm": float64(1)}
	wantReq := map[string]any{"memory": "8464Mi", "cpu": "1", "devic.es/kvm": float64(1)}
	if !reflect.DeepEqual(c["resources"], map[string]any{"requests": wantReq, "limits": wantLim}) {
		t.Fatalf("resources %v", c["resources"])
	}
	if !reflect.DeepEqual(c["args"], []any{"-memory", "8192M", "-cpus", "4"}) {
		t.Fatalf("args %v", c["args"])
	}
	probe := c["readinessProbe"].(map[string]any)["exec"].(map[string]any)["command"]
	if !reflect.DeepEqual(probe, []any{"moor-vmhost", "ready"}) {
		t.Fatalf("readiness probe %v", probe)
	}
	wantMounts := []any{
		map[string]any{"name": "docker", "mountPath": "/var/lib/moor"},
		map[string]any{"name": "tun", "mountPath": "/dev/net/tun"},
		map[string]any{"name": "scratch", "mountPath": "/var/lib/moor-scratch"},
	}
	if !reflect.DeepEqual(c["volumeMounts"], wantMounts) {
		t.Fatalf("mounts %v", c["volumeMounts"])
	}
	wantVols := []any{
		map[string]any{"name": "docker", "persistentVolumeClaim": map[string]any{"claimName": "moor-t1"}},
		map[string]any{"name": "tun", "hostPath": map[string]any{"path": "/dev/net/tun", "type": "CharDevice"}},
		map[string]any{"name": "scratch", "emptyDir": map[string]any{"sizeLimit": "9216Mi"}},
	}
	if !reflect.DeepEqual(sp["volumes"], wantVols) {
		t.Fatalf("volumes %v", sp["volumes"])
	}
}

func TestBoxPodBoxhostShapeIsDefault(t *testing.T) {
	a := BoxPod(spec())
	s := spec()
	s.Shape = ShapeBoxhost
	if string(a) != string(BoxPod(s)) {
		t.Fatal("an empty shape and boxhost render differently")
	}
}

func checkReadiness(t *testing.T, c map[string]any) {
	t.Helper()
	probe := c["readinessProbe"].(map[string]any)["exec"].(map[string]any)["command"].([]any)
	if len(probe) != 2 || probe[0] != "docker" || probe[1] != "info" {
		t.Fatalf("readiness probe %v, want docker info so the runner dials a dockerd that answers", probe)
	}
}

func TestBoxPVCGolden(t *testing.T) {
	var pvc map[string]any
	if err := json.Unmarshal(BoxPVC(spec()), &pvc); err != nil {
		t.Fatal(err)
	}
	meta := pvc["metadata"].(map[string]any)
	if pvc["kind"] != "PersistentVolumeClaim" || meta["name"] != "moor-t1" || meta["labels"].(map[string]any)["moor.task"] != "t1" {
		t.Fatalf("pvc %v", pvc)
	}
}
