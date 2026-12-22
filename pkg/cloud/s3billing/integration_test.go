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
