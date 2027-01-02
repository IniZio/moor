package kube

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

type storage struct {
	Storage string `json:"storage"`
}

type claimSpec struct {
	Resources struct {
		Requests storage `json:"requests"`
	} `json:"resources"`
}

type claimStatus struct {
	Capacity                  storage `json:"capacity"`
	AllocatedResourceStatuses storage `json:"allocatedResourceStatuses"`
}

type condition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Message string `json:"message"`
}

// resizeFailed is why the claim's resize failed, from its conditions or else from the state of its storage.
func resizeFailed(cs []condition, state string) string {
	for _, c := range cs {
		if (c.Type == "ControllerResizeError" || c.Type == "NodeResizeError") && c.Status == "True" {
			if c.Message == "" {
				return c.Type
			}
			return c.Message
		}
	}
	if state == "ControllerResizeInfeasible" || state == "NodeResizeInfeasible" {
		return state
	}
	return ""
}

var units = []struct {
	suffix string
	bytes  float64
}{
	{"Ki", 1 << 10},
	{"Mi", 1 << 20},
	{"Gi", 1 << 30},
	{"Ti", 1 << 40},
	{"Pi", 1 << 50},
	{"k", 1e3},
	{"M", 1e6},
	{"G", 1e9},
	{"T", 1e12},
	{"P", 1e15},
	{"", 1},
}

// Bytes reads a Kubernetes quantity of storage, such as 20Gi, 20G, 2e10 or 21474836480.
func Bytes(s string) (int64, error) {
	for _, u := range units {
		v, ok := strings.CutSuffix(s, u.suffix)
		if !ok {
			continue
		}
		if n, err := strconv.ParseFloat(v, 64); err == nil && n >= 0 && n*u.bytes < math.MaxInt64 {
			return int64(n * u.bytes), nil
		}
		break
	}
	return 0, fmt.Errorf("%q is not a size such as 20Gi", s)
}

// ExpandClaim asks for size bytes of storage on the claim and changes nothing else of it.
func (k Kube) ExpandClaim(ctx context.Context, name string, size int64) error {
	want := strconv.FormatInt(size, 10)
	if size%(1<<30) == 0 {
		want = strconv.FormatInt(size>>30, 10) + "Gi"
	}
	_, err := k.run(ctx, nil, "patch", "pvc", name, "--type=merge", "-p", `{"spec":{"resources":{"requests":{"storage":"`+want+`"}}}}`)
	return err
}

var refusal = regexp.MustCompile(`(?s)(?: is (?:forbidden|invalid)|denied the request): (.+)$`)

// Refusal is the cluster's reason when err is its answer to a request it will not do, and false for any other failure.
func Refusal(err error) (string, bool) {
	m := refusal.FindStringSubmatch(err.Error())
	if m == nil {
		return "", false
	}
	return m[1], true
}
