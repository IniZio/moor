package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// waiting is why a container has not started, as the kubelet words it, such as ImagePullBackOff.
type waiting struct {
	Waiting struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
	} `json:"waiting"`
}

// podStatus is what a pod's status tells of why it is not Ready.
type podStatus struct {
	Conditions []condition `json:"conditions"`
	Init       []started   `json:"initContainerStatuses"`
	Containers []started   `json:"containerStatuses"`
}

type started struct {
	State waiting `json:"state"`
}

// notReady is why the pod is not Ready, read from its own status, or "" when it says nothing.
func (k Kube) notReady(ctx context.Context, pod string) string {
	out, err := k.run(ctx, nil, "get", "pod", pod, "-o", "json")
	if err != nil {
		return err.Error()
	}
	var doc struct {
		Status podStatus `json:"status"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return fmt.Sprintf("its status could not be read: %v", err)
	}
	return doc.Status.why()
}

func (s podStatus) why() string {
	if m, no := s.lacks("PodScheduled"); no {
		return strings.TrimSpace("no node took it. " + m)
	}
	for _, c := range slices.Concat(s.Init, s.Containers) {
		if w := c.State.Waiting; w.Reason != "" {
			return strings.TrimSuffix(w.Reason+": "+w.Message, ": ")
		}
	}
	m, _ := s.lacks("Ready")
	return m
}

// lacks tells whether the condition of type t is not met, and what the cluster says of it.
func (s podStatus) lacks(t string) (string, bool) {
	i := slices.IndexFunc(s.Conditions, func(c condition) bool { return c.Type == t && c.Status != "True" })
	if i < 0 {
		return "", false
	}
	return s.Conditions[i].Message, true
}
