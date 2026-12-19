package env

import (
	"os"
	"testing"
)

func TestPromNodeMetricLabels(t *testing.T) {
	unsetEnv := func(t *testing.T, key string) {
		t.Helper()
		oldValue, wasSet := os.LookupEnv(key)
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("failed to unset %s: %v", key, err)
		}
		t.Cleanup(func() {
			if wasSet {
				_ = os.Setenv(key, oldValue)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}

	t.Run("defaults", func(t *testing.T) {
		unsetEnv(t, PromNodeLabelEnvVar)
		unsetEnv(t, PromContainerNameLabelEnvVar)
		unsetEnv(t, PromNodeUIDLabelEnvVar)

		if got := GetPromNodeLabel(); got != "kubernetes_node" {
			t.Errorf("GetPromNodeLabel() = %q, want %q", got, "kubernetes_node")
		}
		if got := GetPromContainerNameLabel(); got != "container_name" {
			t.Errorf("GetPromContainerNameLabel() = %q, want %q", got, "container_name")
		}
		if got := GetPromNodeUIDLabel(); got != "uid" {
			t.Errorf("GetPromNodeUIDLabel() = %q, want %q", got, "uid")
		}
	})

	t.Run("overrides", func(t *testing.T) {
		t.Setenv(PromNodeLabelEnvVar, "nodename")
		t.Setenv(PromContainerNameLabelEnvVar, "container")
		t.Setenv(PromNodeUIDLabelEnvVar, "node_uid")

		if got := GetPromNodeLabel(); got != "nodename" {
			t.Errorf("GetPromNodeLabel() = %q, want %q", got, "nodename")
		}
		if got := GetPromContainerNameLabel(); got != "container" {
			t.Errorf("GetPromContainerNameLabel() = %q, want %q", got, "container")
		}
		if got := GetPromNodeUIDLabel(); got != "node_uid" {
			t.Errorf("GetPromNodeUIDLabel() = %q, want %q", got, "node_uid")
		}
	})

	t.Run("empty uid label disables correlation", func(t *testing.T) {
		t.Setenv(PromNodeUIDLabelEnvVar, "")

		if got := GetPromNodeUIDLabel(); got != "" {
			t.Errorf("GetPromNodeUIDLabel() = %q, want empty", got)
		}
	})
}

func TestIsPromMtlsAuthEnabled(t *testing.T) {
	t.Run("IsDBmTLSAuthEnabled returns false if all mTLS env vars are not set", func(t *testing.T) {
		got := IsPromMtlsAuthEnabled()
		if got == true {
			t.Errorf("IsDBmTLSAuthEnabled() = %v, want %v", got, false)
		}

		t.Setenv("PROM_MTLS_AUTH_CA_FILE", "some/client.ca")
		got = IsPromMtlsAuthEnabled()
		if got == true {
			t.Errorf("IsDBmTLSAuthEnabled() = %v, want %v", got, false)
		}

		t.Setenv("PROM_MTLS_AUTH_CRT_FILE", "some/client.crt")
		got = IsPromMtlsAuthEnabled()
		if got == true {
			t.Errorf("IsDBmTLSAuthEnabled() = %v, want %v", got, false)
		}

		t.Setenv("PROM_MTLS_AUTH_KEY_FILE", "some/client.key")
		got = IsPromMtlsAuthEnabled()
		if got == false {
			t.Errorf("IsDBmTLSAuthEnabled() = %v, want %v", got, true)
		}
	})
}
