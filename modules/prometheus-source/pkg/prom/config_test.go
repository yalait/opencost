package prom

import "testing"

func TestNewOpenCostPrometheusConfigFromEnvLabelValidation(t *testing.T) {
	t.Setenv("PROMETHEUS_SERVER_ENDPOINT", "http://localhost:9090")
	t.Setenv("PROM_NODE_UID_LABEL", "")

	t.Run("custom labels", func(t *testing.T) {
		t.Setenv("PROM_NODE_LABEL", "nodename")
		t.Setenv("PROM_CONTAINER_NAME_LABEL", "container")

		cfg, err := NewOpenCostPrometheusConfigFromEnv()
		if err != nil {
			t.Fatalf("NewOpenCostPrometheusConfigFromEnv() error = %v", err)
		}
		if cfg.NodeLabel != "nodename" {
			t.Errorf("NodeLabel = %q, want %q", cfg.NodeLabel, "nodename")
		}
		if cfg.ContainerNameLabel != "container" {
			t.Errorf("ContainerNameLabel = %q, want %q", cfg.ContainerNameLabel, "container")
		}
		if cfg.NodeUIDLabel != "" {
			t.Errorf("NodeUIDLabel = %q, want empty", cfg.NodeUIDLabel)
		}
	})

	t.Run("invalid node label", func(t *testing.T) {
		t.Setenv("PROM_NODE_LABEL", "not-a-label")
		if _, err := NewOpenCostPrometheusConfigFromEnv(); err == nil {
			t.Fatal("NewOpenCostPrometheusConfigFromEnv() error = nil, want label validation error")
		}
	})

	t.Run("invalid container label", func(t *testing.T) {
		t.Setenv("PROM_NODE_LABEL", "kubernetes_node")
		t.Setenv("PROM_CONTAINER_NAME_LABEL", "not-a-label")
		if _, err := NewOpenCostPrometheusConfigFromEnv(); err == nil {
			t.Fatal("NewOpenCostPrometheusConfigFromEnv() error = nil, want label validation error")
		}
	})

	t.Run("invalid uid label", func(t *testing.T) {
		t.Setenv("PROM_NODE_LABEL", "kubernetes_node")
		t.Setenv("PROM_CONTAINER_NAME_LABEL", "container_name")
		t.Setenv("PROM_NODE_UID_LABEL", "not-a-label")
		if _, err := NewOpenCostPrometheusConfigFromEnv(); err == nil {
			t.Fatal("NewOpenCostPrometheusConfigFromEnv() error = nil, want label validation error")
		}
	})
}
