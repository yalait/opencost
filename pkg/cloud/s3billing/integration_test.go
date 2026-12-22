package s3billing

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCloudCostIntegrationLoadsDailyCosts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "billing.csv")
	content := "date,service_id,service_name,sku_id,sku_name,cost,credit,currency,cloud_id,folder_id,resource_id,billing_account_id\n" +
		"2026-12-21,compute,Compute Cloud,sku-1,GPU,100,-10,RUB,cloud-1,folder-1,res-1,acc-1\n" +
		"2026-12-21,storage,Object Storage,sku-2,Disk,50,0,RUB,cloud-1,folder-1,res-2,acc-1\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := &CostConfiguration{
		Config: Config{
			CostSource:  "Cloud Billing",
			AccountName: "Cloud Billing",
			Currency:    "RUB",
			Timezone:    "UTC",
			Source: SourceConfig{
				Type: "file",
				File: &FileConfig{Path: path},
			},
			Fields: FieldMapping{
				Date:        "date",
				ServiceID:   "service_id",
				ServiceName: "service_name",
				ListCost:    "cost",
				Credit:      "credit",
				Currency:    "currency",
				AccountID:   "billing_account_id",
				CloudID:     "cloud_id",
				FolderID:    "folder_id",
				ResourceID:  "resource_id",
				SKUID:       "sku_id",
				SKUName:     "sku_name",
			},
		},
		ProviderName:   "Yandex",
		IntegrationKey: "yandex-billing",
	}
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	integration := &CloudCostIntegration{Configuration: cfg}
	rangeCosts, err := integration.GetCloudCost(start, end)
	if err != nil {
		t.Fatal(err)
	}
	if len(rangeCosts.CloudCostSets) != 1 {
		t.Fatalf("expected 1 cloud cost set, got %d", len(rangeCosts.CloudCostSets))
	}
	set := rangeCosts.CloudCostSets[0]
	if len(set.CloudCosts) != 2 {
		t.Fatalf("expected 2 cloud cost entries, got %d", len(set.CloudCosts))
	}
	totalList := 0.0
	totalNet := 0.0
	for _, cc := range set.CloudCosts {
		if cc.Properties.Provider != "Yandex" {
			t.Fatalf("unexpected provider %q", cc.Properties.Provider)
		}
		if cc.Window.Start() == nil || !cc.Window.Start().Equal(start) {
			t.Fatalf("unexpected start %v", cc.Window.Start())
		}
		if cc.Window.End() == nil || !cc.Window.End().Equal(end) {
			t.Fatalf("unexpected end %v", cc.Window.End())
		}
		totalList += cc.ListCost.Cost
		totalNet += cc.NetCost.Cost
	}
	if totalList != 150 {
		t.Fatalf("expected list cost 150, got %v", totalList)
	}
	if totalNet != 140 {
		t.Fatalf("expected net cost 140, got %v", totalNet)
	}
	if set.Integration != "yandex-billing" {
		t.Fatalf("unexpected integration %q", set.Integration)
	}
	if _, err := integration.GetCloudCost(end, start); err == nil {
		t.Fatal("expected invalid range error")
	}
}

func TestCloudCostRowUsesReadableNamesAndMappedNode(t *testing.T) {
	cfg := &Config{AccountName: "Cloud Billing"}
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	row := costRow{
		ServiceID:   "compute",
		ServiceName: "Compute Cloud",
		SKUID:       "sku-1",
		SKUName:     "vCPU",
		ListCost:    10,
		BilledCost:  8,
		AccountID:   "acc-1",
		AccountName: "Example Billing",
		CloudID:     "cloud-1",
		CloudName:   "example-cloud",
		FolderID:    "folder-1",
		FolderName:  "production",
		ResourceID:  "vm-1",
	}
	cc := cloudCostFromRow("Yandex", cfg, row, start, end, map[string]string{"vm-1": "node-1"})
	if cc.Properties.AccountName != "Example Billing" {
		t.Fatalf("expected readable account name, got %q", cc.Properties.AccountName)
	}
	if cc.Properties.InvoiceEntityName != "Example Billing" {
		t.Fatalf("expected readable invoice entity name, got %q", cc.Properties.InvoiceEntityName)
	}
	wantLabels := map[string]string{
		"cloud_name":    "example-cloud",
		"folder_name":   "production",
		"resource_id":   "vm-1",
		"resource_name": "node-1",
	}
	for key, want := range wantLabels {
		if got := cc.Properties.Labels[key]; got != want {
			t.Fatalf("label %q: expected %q, got %q", key, want, got)
		}
	}
	if cc.Properties.ProviderID != "sku-1" {
		t.Fatalf("expected default provider ID to stay sku-1, got %q", cc.Properties.ProviderID)
	}
}

func TestCloudCostRowUsesResourceNameAsProviderIDWhenConfigured(t *testing.T) {
	cfg := &Config{AccountName: "Cloud Billing", ResourceNameAsProviderID: true}
	start := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC)
	end := start.Add(24 * time.Hour)
	row := costRow{
		ServiceID:   "compute",
		ServiceName: "Compute Cloud",
		SKUID:       "sku-1",
		ResourceID:  "vm-1",
	}
	cc := cloudCostFromRow("Yandex", cfg, row, start, end, map[string]string{"vm-1": "node-1"})
	if cc.Properties.ProviderID != "node-1" {
		t.Fatalf("expected provider ID node-1, got %q", cc.Properties.ProviderID)
	}
	if cc.Properties.Labels["resource_name"] != "node-1" {
		t.Fatalf("expected resource_name label node-1, got %q", cc.Properties.Labels["resource_name"])
	}

	unmapped := cloudCostFromRow("Yandex", cfg, row, start, end, map[string]string{})
	if unmapped.Properties.ProviderID != "sku-1" {
		t.Fatalf("expected unmapped resource to keep sku-1, got %q", unmapped.Properties.ProviderID)
	}
}

func TestCostConfigurationValidateDoesNotMutateConfig(t *testing.T) {
	t.Setenv("S3_ACCESS_KEY", "env-access")
	t.Setenv("S3_SECRET_KEY", "env-secret")
	build := func() *CostConfiguration {
		return &CostConfiguration{
			Config: Config{
				Source: SourceConfig{
					Type: "s3",
					S3: &S3Config{
						Bucket:        "reports",
						Prefix:        "daily/",
						ObjectPattern: "{date}.csv",
					},
				},
			},
			ProviderName:   "Yandex",
			IntegrationKey: "yandex-billing",
		}
	}
	cfg := build()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	if cfg.Source.S3.AccessKey != "" || cfg.Source.S3.SecretKey != "" {
		t.Fatal("Validate mutated the source configuration with env credentials")
	}
	normalized, err := cfg.normalizedCopy()
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Source.S3.AccessKey != "env-access" || normalized.Source.S3.SecretKey != "env-secret" {
		t.Fatal("normalized copy did not load env credentials")
	}
	if !cfg.Equals(build()) {
		t.Fatal("Equals returned false for identical raw configs after Validate")
	}
}
