package kube

import (
	"encoding/json"
	"testing"
)

func TestOnlyAVMPodIsMarkedAsTellingItsDisk(t *testing.T) {
	for shape, want := range map[string]string{ShapeVM: "told", ShapeBoxhost: "", "": ""} {
		s := spec()
		s.Shape, s.Guest = shape, 8<<30
		var pod struct {
			Metadata struct {
				Labels map[string]string `json:"labels"`
			} `json:"metadata"`
		}
		if err := json.Unmarshal(BoxPod(s), &pod); err != nil {
			t.Fatal(err)
		}
		if got := pod.Metadata.Labels["moor.disk"]; got != want {
			t.Errorf("shape %q: moor.disk %q, want %q", shape, got, want)
		}
	}
}
