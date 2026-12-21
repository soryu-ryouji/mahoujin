package bundle

import (
	"crypto/ed25519"
	"strings"
	"testing"
)

func TestAgentControlBoundToClientAndChallenge(t *testing.T) {
	key := []byte(strings.Repeat("s", 32))
	nonce := strings.Repeat("b", 64)
	b := Bootstrap{Profile: DefaultProfile(), Assigned: []string{strings.Repeat("a", 64)}}
	b.Proof = b.Sign(key, "A", nonce)
	if !b.Verify(key, "A", nonce, nil) || b.Verify(key, "B", nonce, nil) || b.Verify(key, "A", strings.Repeat("d", 64), nil) {
		t.Fatal("invalid bootstrap binding")
	}
	b.Profile.Port++
	if b.Verify(key, "A", nonce, nil) {
		t.Fatal("changed profile accepted")
	}
	c := Control{Activate: "plan"}
	c.Proof = c.Sign(key, "A", nonce)
	if !c.Verify(key, "A", nonce, nil) || c.Verify(key, "B", nonce, nil) {
		t.Fatal("invalid assignment binding")
	}
	c.Activate = "other"
	if c.Verify(key, "A", nonce, nil) {
		t.Fatal("forged activation")
	}
	if !SameIDs([]string{"a", "b"}, []string{"b", "a"}) || SameIDs([]string{"a", "b"}, []string{"a", "a"}) {
		t.Fatal("incorrect lock equality")
	}
}

func TestServerSignatureRequiredForTrustedCode(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("k", 32))
	nonce := strings.Repeat("b", 64)
	b := Bootstrap{Profile: DefaultProfile()}
	b.Proof = b.Sign(key, "agent", nonce)
	if b.Verify(key, "agent", nonce, pub) {
		t.Fatal("unsigned profile trusted")
	}
	b.Signature = SignProof(private, b.Proof)
	if !b.Verify(key, "agent", nonce, pub) {
		t.Fatal("signed profile rejected")
	}
	b.Profile.Port++
	b.Proof = b.Sign(key, "agent", nonce)
	if b.Verify(key, "agent", nonce, pub) {
		t.Fatal("shared key sufficient to change profile")
	}
	ctl := Control{Activate: "authorized"}
	ctl.Proof = ctl.Sign(key, "agent", nonce)
	ctl.Signature = SignProof(private, ctl.Proof)
	if !ctl.Verify(key, "agent", nonce, pub) {
		t.Fatal("signed control rejected")
	}
	ctl.Activate = "different"
	ctl.Proof = ctl.Sign(key, "agent", nonce)
	if ctl.Verify(key, "agent", nonce, pub) {
		t.Fatal("shared key sufficient to change activation")
	}
}
