package syspkg

import "testing"

func TestIsUnsupportedOnOS(t *testing.T) {
	if !IsUnsupportedOnOS("brew", "firewalld") || !IsUnsupportedOnOS("brew", "ufw") {
		t.Fatalf("expected firewalld/ufw unsupported on brew")
	}
	if IsUnsupportedOnOS("apt", "firewalld") {
		t.Fatalf("firewalld should be supported on apt")
	}
	if IsUnsupportedOnOS("brew", "jq") {
		t.Fatalf("jq should be supported on brew")
	}
}
