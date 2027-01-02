package kube

import "testing"

func TestAVMPodHoldsItsGuestItsPageTablesAndTheVMMOverhead(t *testing.T) {
	const gi = int64(1) << 30
	if got, want := VMLimit(16*gi), 16*gi+32<<20+VMOverhead; got != want {
		t.Fatalf("VMLimit(16Gi) = %d, want %d", got, want)
	}
}
