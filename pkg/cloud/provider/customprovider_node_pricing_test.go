package provider

import "testing"

func TestCustomProviderNodePricingUsesInstanceType(t *testing.T) {
	cp := &CustomProvider{
		Pricing: map[string]*NodePrice{
			"default":         {CPU: "1.1529", RAM: "0.30744", GPU: "757.63"},
			"gpu-standard-v4": {CPU: "1.1529", RAM: "0.30744", GPU: "1016.9"},
		},
	}
	key := &customProviderKey{
		Labels:        map[string]string{"node.kubernetes.io/instance-type": "gpu-standard-v4"},
		GPUTypeName:   "nvidia.com/gpu",
		GPUCountValue: 8,
	}

	node, _, err := cp.NodePricing(key)
	if err != nil {
		t.Fatalf("NodePricing() error = %v", err)
	}
	if node.GPUCost != "1016.9" {
		t.Fatalf("NodePricing() GPUCost = %q, want %q", node.GPUCost, "1016.9")
	}
	if node.GPU != "8" {
		t.Fatalf("NodePricing() GPU count = %q, want %q", node.GPU, "8")
	}
}

func TestCustomProviderNodePricingFallsBackToDefault(t *testing.T) {
	cp := &CustomProvider{
		Pricing: map[string]*NodePrice{
			"default": {CPU: "1.1529", RAM: "0.30744", GPU: "757.63"},
		},
	}
	key := &customProviderKey{
		Labels:        map[string]string{"node.kubernetes.io/instance-type": "unknown-type"},
		GPUTypeName:   "nvidia.com/gpu",
		GPUCountValue: 1,
	}

	node, _, err := cp.NodePricing(key)
	if err != nil {
		t.Fatalf("NodePricing() error = %v", err)
	}
	if node.GPUCost != "757.63" {
		t.Fatalf("NodePricing() GPUCost = %q, want %q", node.GPUCost, "757.63")
	}
}
