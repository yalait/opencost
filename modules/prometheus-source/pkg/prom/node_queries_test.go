package prom

import "testing"

func TestBuildNodeCPUModeTotalQuery(t *testing.T) {
	tests := []struct {
		name string
		cfg  OpenCostPrometheusConfig
		want string
	}{
		{
			name: "defaults",
			cfg: OpenCostPrometheusConfig{
				ClusterLabel: "cluster_id",
				NodeLabel:    "kubernetes_node",
				NodeUIDLabel: "uid",
			},
			want: "sum(rate(node_cpu_seconds_total{}[1h:5m])) by (kubernetes_node, uid, cluster_id, mode)",
		},
		{
			name: "custom node label without uid",
			cfg: OpenCostPrometheusConfig{
				ClusterLabel:  "prom_cluster",
				ClusterFilter: `prom_cluster="prod"`,
				NodeLabel:     "nodename",
				NodeUIDLabel:  "",
			},
			want: `sum(label_replace(rate(node_cpu_seconds_total{prom_cluster="prod"}[1h:5m]), "kubernetes_node", "$1", "nodename", "(.*)")) by (kubernetes_node, prom_cluster, mode)`,
		},
		{
			name: "custom uid label",
			cfg: OpenCostPrometheusConfig{
				ClusterLabel: "cluster_id",
				NodeLabel:    "nodename",
				NodeUIDLabel: "node_uid",
			},
			want: `sum(label_replace(rate(node_cpu_seconds_total{}[1h:5m]), "kubernetes_node", "$1", "nodename", "(.*)")) by (kubernetes_node, node_uid, cluster_id, mode)`,
		},
		{
			name: "configured cpu modes",
			cfg: OpenCostPrometheusConfig{
				ClusterLabel:  "prom_cluster",
				ClusterFilter: `prom_cluster="prod"`,
				NodeLabel:     "nodename",
				NodeCPUModes:  []string{"idle", "user", "system"},
			},
			want: `sum(label_replace(rate(node_cpu_seconds_total{prom_cluster="prod",mode="idle"}[1h:5m]), "kubernetes_node", "$1", "nodename", "(.*)")) by (kubernetes_node, prom_cluster, mode) or sum(label_replace(rate(node_cpu_seconds_total{prom_cluster="prod",mode="user"}[1h:5m]), "kubernetes_node", "$1", "nodename", "(.*)")) by (kubernetes_node, prom_cluster, mode) or sum(label_replace(rate(node_cpu_seconds_total{prom_cluster="prod",mode="system"}[1h:5m]), "kubernetes_node", "$1", "nodename", "(.*)")) by (kubernetes_node, prom_cluster, mode)`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildNodeCPUModeTotalQuery(&tt.cfg, "1h", 5); got != tt.want {
				t.Errorf("buildNodeCPUModeTotalQuery() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBuildNodeRAMPercentQuery(t *testing.T) {
	tests := []struct {
		name              string
		cfg               OpenCostPrometheusConfig
		namespaceSelector string
		want              string
	}{
		{
			name: "defaults",
			cfg: OpenCostPrometheusConfig{
				ClusterLabel:       "cluster_id",
				ContainerNameLabel: "container_name",
				NodeUIDLabel:       "uid",
			},
			namespaceSelector: `namespace="kube-system"`,
			want:              `sum(sum_over_time(container_memory_working_set_bytes{container_name!="POD",container_name!="",namespace="kube-system", }[1h:5m])) by (instance, uid, cluster_id) / avg(label_replace(sum(sum_over_time(kube_node_status_capacity_memory_bytes{}[1h:5m])) by (node, uid, cluster_id), "instance", "$1", "node", "(.*)")) by (instance, uid, cluster_id)`,
		},
		{
			name: "custom labels without uid",
			cfg: OpenCostPrometheusConfig{
				ClusterLabel:       "prom_cluster",
				ClusterFilter:      `prom_cluster="prod"`,
				ContainerNameLabel: "container",
				NodeUIDLabel:       "",
			},
			namespaceSelector: `namespace!="kube-system"`,
			want:              `sum(sum_over_time(container_memory_working_set_bytes{container!="POD",container!="",namespace!="kube-system", prom_cluster="prod"}[1h:5m])) by (instance, prom_cluster) / avg(label_replace(sum(sum_over_time(kube_node_status_capacity_memory_bytes{prom_cluster="prod"}[1h:5m])) by (node, prom_cluster), "instance", "$1", "node", "(.*)")) by (instance, prom_cluster)`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := buildNodeRAMPercentQuery(&tt.cfg, "1h", 5, tt.namespaceSelector); got != tt.want {
				t.Errorf("buildNodeRAMPercentQuery() = %q, want %q", got, tt.want)
			}
		})
	}
}
