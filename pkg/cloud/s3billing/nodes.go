package s3billing

import (
	"context"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/opencost/opencost/core/pkg/kubeconfig"
	"github.com/opencost/opencost/core/pkg/log"
)

// loadNodeResourceNames maps provider instance IDs to Kubernetes node names.
func loadNodeResourceNames(ctx context.Context) map[string]string {
	client, err := kubeconfig.LoadKubeClient("")
	if err != nil {
		return nil
	}

	listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	nodes, err := client.CoreV1().Nodes().List(listCtx, metav1.ListOptions{})
	if err != nil {
		log.Debugf("s3billing: unable to list Kubernetes nodes for resource names: %s", err)
		return nil
	}

	names := make(map[string]string, len(nodes.Items))
	for _, node := range nodes.Items {
		providerID := strings.TrimSpace(node.Spec.ProviderID)
		if providerID == "" {
			continue
		}
		resourceID := providerID
		if idx := strings.LastIndex(providerID, "://"); idx >= 0 {
			resourceID = providerID[idx+3:]
		}
		if resourceID == "" {
			continue
		}
		names[resourceID] = node.Name
	}
	return names
}
