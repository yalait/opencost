package opencost

import "testing"

func TestGetNodePoolNameCustomLabel(t *testing.T) {
	t.Setenv("NODE_POOL_LABEL", "yandex.cloud/node-group-id")
	labels := map[string]string{
		"yandex.cloud/node-group-id": "prod-general",
	}
	if got := GetNodePoolName("DEFAULT", labels); got != "prod-general" {
		t.Fatalf("GetNodePoolName() = %q, want %q", got, "prod-general")
	}
}
