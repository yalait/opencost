package config

import (
	"encoding/json"
	"testing"
)

func TestS3BillingConfigurationsUnmarshal(t *testing.T) {
	payload := []byte(`{
		"s3billing": {
			"integrations": [{
				"provider_name": "Yandex",
				"integration_key": "yandex-billing",
				"source": {
					"type": "file",
					"file": {"path": "/tmp/billing.csv"}
				}
			}]
		}
	}`)
	configs := &Configurations{}
	if err := json.Unmarshal(payload, configs); err != nil {
		t.Fatal(err)
	}
	items := configs.ToSlice()
	if len(items) != 1 {
		t.Fatalf("expected 1 integration, got %d", len(items))
	}
	if items[0].Key() != "yandex-billing" {
		t.Fatalf("unexpected key %q", items[0].Key())
	}
	if items[0].Provider() != "Yandex" {
		t.Fatalf("unexpected provider %q", items[0].Provider())
	}
	if err := items[0].Validate(); err != nil {
		t.Fatal(err)
	}
	configType, err := ConfigTypeFromConfig(items[0])
	if err != nil {
		t.Fatal(err)
	}
	if configType != S3BillingConfigType {
		t.Fatalf("unexpected config type %q", configType)
	}
}
