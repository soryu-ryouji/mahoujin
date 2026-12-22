package bundle

import (
	"strings"
	"testing"
)

func TestControlBoundToClientAndChallenge(t *testing.T) {
	nonce := strings.Repeat("b", 64)
	b := Bootstrap{Profile: DefaultProfile(), Assigned: []string{strings.Repeat("a", 64)}}
	b.Proof = b.ExpectedProof("A", nonce)
	if !b.Verify("A", nonce) || b.Verify("B", nonce) || b.Verify("A", strings.Repeat("d", 64)) {
		t.Fatal("invalid bootstrap binding")
	}
	b.Profile.Port++
	if b.Verify("A", nonce) {
		t.Fatal("changed profile accepted")
	}
	c := Control{Activate: "plan"}
	c.Proof = c.ExpectedProof("A", nonce)
	if !c.Verify("A", nonce) || c.Verify("B", nonce) || c.Verify("A", strings.Repeat("d", 64)) {
		t.Fatal("invalid assignment binding")
	}
	c.Activate = "other"
	if c.Verify("A", nonce) {
		t.Fatal("changed activation accepted")
	}
	if !SameIDs([]string{"a", "b"}, []string{"b", "a"}) || SameIDs([]string{"a", "b"}, []string{"a", "a"}) {
		t.Fatal("incorrect lock equality")
	}
}

func TestReportBindsWorkerAndInventory(t *testing.T) {
	inv := Inventory{Resource: "gpu", Ready: true}
	nonce := strings.Repeat("a", 64)
	proof := ReportProof("A", "host", "http://worker:9100", nonce, &inv)
	if proof == ReportProof("A", "host", "http://worker:9101", nonce, &inv) {
		t.Fatal("report does not bind the worker route")
	}
	inv.Ready = false
	if proof == ReportProof("A", "host", "http://worker:9100", nonce, &inv) {
		t.Fatal("report does not bind the inventory")
	}
}
