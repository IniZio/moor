package kube

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestListReadsAClaimsSizes(t *testing.T) {
	k, _ := fake(t, `cat <<'EOF'
{"items":[
{"kind":"PersistentVolumeClaim","metadata":{"name":"a"},"spec":{"resources":{"requests":{"storage":"40Gi"}}},"status":{"phase":"Bound","capacity":{"storage":"20Gi"},"conditions":[{"type":"Resizing","status":"True","message":"busy"}],"allocatedResourceStatuses":{"storage":"ControllerResizeInProgress"}}},
{"kind":"PersistentVolumeClaim","metadata":{"name":"b"},"status":{"conditions":[{"type":"ControllerResizeError","status":"True","message":"no room on any node"}]}},
{"kind":"PersistentVolumeClaim","metadata":{"name":"c"},"status":{"allocatedResourceStatuses":{"storage":"NodeResizeInfeasible"}}},
{"kind":"PersistentVolumeClaim","metadata":{"name":"d"},"status":{"conditions":[{"type":"NodeResizeError","status":"False","message":"old"}]}},
{"kind":"Pod","metadata":{"name":"a"},"spec":{"resources":{"requests":{"memory":"1Gi"}}},"status":{"phase":"Running"}}
]}
EOF`)
	objs, err := k.List(context.Background(), "x")
	if err != nil {
		t.Fatal(err)
	}
	if a := objs[0]; a.Requested != 40<<30 || a.Capacity != 20<<30 || a.ResizeFailed != "" || a.Phase != "Bound" {
		t.Errorf("a growing claim %+v", a)
	}
	for i, want := range map[int]string{1: "no room on any node", 2: "NodeResizeInfeasible", 3: "", 4: ""} {
		if got := objs[i].ResizeFailed; got != want {
			t.Errorf("%s %s failed with %q, want %q", objs[i].Kind, objs[i].Name, got, want)
		}
	}
}

func TestBytes(t *testing.T) {
	for s, want := range map[string]int64{"20Gi": 20 << 30, "512Mi": 512 << 20, "1.5Ti": 3 << 39, "20G": 20e9, "2e10": 2e10, "21474836480": 20 << 30} {
		if got, err := Bytes(s); err != nil || got != want {
			t.Errorf("%s is %d, %v, want %d", s, got, err, want)
		}
	}
	for _, s := range []string{"", "Gi", "lots", "-1Gi", "20GiB", "NaN", "9999999Pi"} {
		if got, err := Bytes(s); err == nil {
			t.Errorf("%q read as %d", s, got)
		}
	}
}

func TestExpandClaimPatchesOnlyTheRequest(t *testing.T) {
	k, log := fake(t, "exit 0")
	if err := k.ExpandClaim(context.Background(), "moor-t1", 40<<30); err != nil {
		t.Fatal(err)
	}
	want := `-n moor-boxes patch pvc moor-t1 --type=merge -p {"spec":{"resources":{"requests":{"storage":"40Gi"}}}}`
	if got := strings.TrimSpace(argv(t, log)); got != want {
		t.Fatalf("argv\n%s\nwant\n%s", got, want)
	}
}

func TestRefusal(t *testing.T) {
	for msg, want := range map[string]string{
		`kubectl patch: Error from server (Forbidden): persistentvolumeclaims "a" is forbidden: exceeded quota: disk`: "exceeded quota: disk",
		`kubectl patch: The PersistentVolumeClaim "a" is invalid: spec: Forbidden: no`:                                "spec: Forbidden: no",
		`kubectl patch: Error from server: admission webhook "w" denied the request: too big`:                         "too big",
		`kubectl patch: Unable to connect to the server: dial tcp: i/o timeout`:                                       "",
	} {
		if got, ok := Refusal(errors.New(msg)); got != want || ok != (want != "") {
			t.Errorf("%s\nrefused %v with %q, want %q", msg, ok, got, want)
		}
	}
}
